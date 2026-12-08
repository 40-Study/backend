package service

import (
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// Một lệnh đóng đang chạy (chưa commit) giữ khoá hàng câu hỏi: phiếu phải chờ rồi thấy câu đã đóng, không ghi lọt.
func TestLivePoll_VoteWaitsForInFlightCloseAndIsRejected(t *testing.T) {
	f := newLivePollFixture(t)
	poll := f.choice()
	repo := repository.NewLivePollRepository(f.db)

	tx := f.db.Begin()
	if err := tx.Model(&model.LivePoll{}).Where("id = ?", poll.ID).
		Updates(map[string]any{"status": model.LivePollStatusClosed, "closed_at": time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	type outcome struct {
		applied bool
		err     error
	}
	done := make(chan outcome, 1)
	go func() {
		applied, err := repo.UpsertVote(f.ctx, poll.ID, f.student, 1)
		done <- outcome{applied, err}
	}()
	select {
	case o := <-done:
		t.Fatalf("phiếu không được xong khi lệnh đóng chưa commit: %+v", o)
	case <-time.After(400 * time.Millisecond):
	}
	if err := tx.Commit().Error; err != nil {
		t.Fatal(err)
	}
	select {
	case o := <-done:
		if o.err != nil || o.applied {
			t.Fatalf("phiếu sau khi đóng: applied=%v err=%v, muốn không ghi", o.applied, o.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("phiếu vẫn kẹt sau khi lệnh đóng đã commit")
	}
	var n int64
	f.db.Model(&model.LivePollVote{}).Where("poll_id = ?", poll.ID).Count(&n)
	if n != 0 {
		t.Fatalf("không được có phiếu nào sau khi đóng, có %d", n)
	}
}

// Bình chọn và đóng chạy đồng thời: số phiếu REST sau cùng phải bằng số phiếu trong gói đóng, không phiếu nào lọt sau đó.
func TestLivePoll_ConcurrentVotesAndCloseNeverLeaveVotesAfterClose(t *testing.T) {
	f := newLivePollFixture(t)
	poll := f.choice()
	users := []uuid.UUID{f.student}
	for i := 0; i < 11; i++ {
		users = append(users, f.student2())
	}
	var wg sync.WaitGroup
	for _, uid := range users {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = f.polls.Vote(f.ctx, uid, f.live.ID, poll.ID, vote(1))
		}()
	}
	if _, err := f.polls.Close(f.ctx, f.host, f.live.ID, poll.ID); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	var closed livePollPacket
	for deadline := time.Now().Add(5 * time.Second); closed.Type != LivePollEventClosed && time.Now().Before(deadline); {
		closed = decodePollPacket(t, f.lk.nextPacket(t))
	}
	if closed.Type != LivePollEventClosed {
		t.Fatal("không thấy poll_closed")
	}
	var final int64
	f.db.Model(&model.LivePollVote{}).Where("poll_id = ?", poll.ID).Count(&final)
	if int64(closed.Poll.Results.VoterCount) != final {
		t.Fatalf("gói đóng báo %d phiếu nhưng DB có %d: phiếu lọt vào sau lúc đóng", closed.Poll.Results.VoterCount, final)
	}
}

func TestLivePoll_CreateCapHoldsUnderConcurrentCreates(t *testing.T) {
	f := newLivePollFixture(t)
	repo := repository.NewLivePollRepository(f.db)
	const limit, attempts = 3, 10
	var wg sync.WaitGroup
	results := make(chan error, attempts)
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- repo.CreateWithinLimit(f.ctx, &model.LivePoll{LivestreamSessionID: f.live.ID, CreatedBy: f.host,
				Question: "Q", Options: []string{"a", "b"}, Kind: model.LivePollKindChoice, Status: model.LivePollStatusOpen}, limit)
		}()
	}
	wg.Wait()
	close(results)
	ok, full := 0, 0
	for err := range results {
		switch err {
		case nil:
			ok++
		case repository.ErrLivePollLimit:
			full++
		default:
			t.Fatal(err)
		}
	}
	var n int64
	f.db.Model(&model.LivePoll{}).Where("livestream_session_id = ?", f.live.ID).Count(&n)
	if ok != limit || full != attempts-limit || n != limit {
		t.Fatalf("tạo được %d, bị chặn %d, trong DB %d; muốn %d / %d / %d", ok, full, n, limit, attempts-limit, limit)
	}
}

func TestLivePoll_CreateRejectsBeyondCapThroughService(t *testing.T) {
	f := newLivePollFixture(t)
	rows := make([]model.LivePoll, maxLivePollsPerSession)
	for i := range rows {
		rows[i] = model.LivePoll{LivestreamSessionID: f.live.ID, CreatedBy: f.host, Question: "Q", Options: []string{"a", "b"},
			Kind: model.LivePollKindChoice, Status: model.LivePollStatusClosed}
	}
	if err := f.db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	_, err := f.polls.Create(f.ctx, f.host, f.live.ID, dto.CreateLivePollDTO{Question: "Q", Options: []string{"a", "b"}})
	wantPollError(t, err, "POLL_LIMIT_REACHED")
}

// Số học viên chốt lúc đóng: gồm người đã rời, không gồm người vào sau, và số người đã trả lời không vượt quá nó.
func TestLivePoll_EligibleCountIsSnapshotAtCloseAndNeverBelowAnswered(t *testing.T) {
	f := newLivePollFixture(t)
	poll := f.choice()
	s2 := f.student2()
	for _, uid := range []uuid.UUID{f.student, s2} {
		if _, err := f.polls.Vote(f.ctx, uid, f.live.ID, poll.ID, vote(1)); err != nil {
			t.Fatal(err)
		}
	}
	// s2 rời phòng: vẫn là học viên đã vào phòng nên vẫn nằm trong mẫu số.
	if err := f.db.Model(&model.Participant{}).Where("user_id = ?", s2).Update("is_active", false).Error; err != nil {
		t.Fatal(err)
	}
	live, err := f.polls.Results(f.ctx, f.host, f.live.ID, poll.ID)
	if err != nil || live.Results.EligibleCount != 2 || live.Results.VoterCount != 2 {
		t.Fatalf("khi còn mở: %v %+v", err, live)
	}
	if _, err := f.polls.Close(f.ctx, f.host, f.live.ID, poll.ID); err != nil {
		t.Fatal(err)
	}
	f.student2() // vào sau khi đóng: không đổi số đã chốt
	for _, uid := range []uuid.UUID{f.host, f.student} {
		got, err := f.polls.Results(f.ctx, uid, f.live.ID, poll.ID)
		if err != nil || got.Results.EligibleCount != 2 || got.Results.VoterCount != 2 {
			t.Fatalf("sau khi đóng: %v %+v", err, got.Results)
		}
	}
	// Người đã bầu rồi bị kick: mẫu số không được nhỏ hơn số người đã trả lời.
	third := f.create(f.host, dto.CreateLivePollDTO{Question: "Q3", Options: []string{"a", "b"}})
	if _, err := f.polls.Vote(f.ctx, f.student, f.live.ID, third.ID, vote(0)); err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&model.Participant{}).Where("user_id = ?", f.student).Updates(map[string]any{"is_kicked": true}).Error; err != nil {
		t.Fatal(err)
	}
	got, err := f.polls.Results(f.ctx, f.host, f.live.ID, third.ID)
	if err != nil || got.Results.EligibleCount < got.Results.VoterCount {
		t.Fatalf("đã trả lời vượt eligible: %v %+v", err, got.Results)
	}
}

func TestLivePoll_EndingTheSessionClosesOpenPollsAndTellsTheRoom(t *testing.T) {
	f := newLivePollFixture(t)
	open := f.choice()
	alreadyClosed := f.choice()
	if _, err := f.polls.Close(f.ctx, f.host, f.live.ID, alreadyClosed.ID); err != nil {
		t.Fatal(err)
	}
	f.polls.throttle = newLivePollThrottle(time.Hour)
	for i := 0; i < 2; i++ {
		if _, err := f.polls.Vote(f.ctx, f.student, f.live.ID, open.ID, vote(i)); err != nil {
			t.Fatal(err)
		}
	}
	for { // bỏ các gói trước đó, tới hết gói poll_updated của lần phát ngay
		if decodePollPacket(t, f.lk.nextPacket(t)).Type == LivePollEventUpdated {
			break
		}
	}

	if _, err := f.svc.End(f.ctx, f.host, false, f.live.ID); err != nil {
		t.Fatal(err)
	}
	var sawClosed bool
	for len(f.lk.sent) > 0 {
		p := <-f.lk.sent
		if p.Topic != LivePollTopic {
			continue
		}
		if pkt := decodePollPacket(t, p); pkt.Type == LivePollEventClosed {
			sawClosed = pkt.Poll.ID == open.ID && pkt.Poll.Results != nil && pkt.Poll.Results.VoterCount == 1 && len(p.Identities) == 0
		} else {
			t.Fatalf("chỉ được có poll_closed của câu mở, nhận %s của %s", pkt.Type, pkt.Poll.ID)
		}
	}
	if !sawClosed {
		t.Fatal("kết thúc phiên phải phát poll_closed cho cả phòng với số liệu cuối")
	}
	var polls []model.LivePoll
	f.db.Where("livestream_session_id = ?", f.live.ID).Find(&polls)
	for _, p := range polls {
		if p.Status != model.LivePollStatusClosed || p.ClosedAt == nil || p.EligibleCount == nil || *p.EligibleCount != 1 {
			t.Fatalf("câu %s sau khi kết thúc phiên: %+v", p.ID, p)
		}
	}
	if len(f.polls.throttle.state) != 0 {
		t.Fatal("kết thúc phiên phải dọn trạng thái gộp gói")
	}
}

// Câu hỏi của phiên khác không thao tác được qua id phiên này, mọi đường đều trả 404.
func TestLivePoll_PollOfAnotherSessionIsNotFoundOnEveryByIDRoute(t *testing.T) {
	f := newLivePollFixture(t)
	poll := f.choice()
	other := f.session(model.LivestreamStatusLive, 0, 100, false)
	mustCreate(t, f.db, &model.Participant{SessionID: other.ID, UserID: f.host, Role: model.ParticipantRoleTeacher, IsActive: true})
	mustCreate(t, f.db, &model.Participant{SessionID: other.ID, UserID: f.student, Role: model.ParticipantRoleStudent, IsActive: true})

	calls := map[string]func() error{
		"đóng":                  func() error { _, err := f.polls.Close(f.ctx, f.host, other.ID, poll.ID); return err },
		"công bố":               func() error { _, err := f.polls.Reveal(f.ctx, f.host, other.ID, poll.ID); return err },
		"đáp án":                func() error { _, err := f.polls.SetCorrect(f.ctx, f.host, other.ID, poll.ID, ptrInt(0)); return err },
		"kết quả của người dạy": func() error { _, err := f.polls.Results(f.ctx, f.host, other.ID, poll.ID); return err },
		"kết quả của học viên":  func() error { _, err := f.polls.Results(f.ctx, f.student, other.ID, poll.ID); return err },
	}
	for name, call := range calls {
		wantPollError(t, call(), "ERR_NOT_FOUND")
		_ = name
	}
	var got model.LivePoll
	f.db.First(&got, "id = ?", poll.ID)
	if got.Status != model.LivePollStatusOpen || got.Revealed || got.CorrectOption != nil {
		t.Fatalf("câu hỏi bị đổi qua phiên khác: %+v", got)
	}
}

func TestLivePoll_KickedStudentCannotListOrReadResults(t *testing.T) {
	f := newLivePollFixture(t)
	poll := f.choice()
	if _, err := f.polls.Reveal(f.ctx, f.host, f.live.ID, poll.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&model.Participant{}).Where("user_id = ?", f.student).Update("is_kicked", true).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := f.polls.List(f.ctx, f.student, f.live.ID); !denied(err) {
		t.Fatalf("danh sách của học viên bị kick: err = %v", err)
	}
	if _, err := f.polls.Results(f.ctx, f.student, f.live.ID, poll.ID); !denied(err) {
		t.Fatalf("kết quả của học viên bị kick: err = %v", err)
	}
}

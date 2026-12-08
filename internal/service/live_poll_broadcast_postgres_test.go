package service

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func decodePollPacket(t *testing.T, p dto.SendDataDTO) livePollPacket {
	t.Helper()
	if p.Topic != LivePollTopic {
		t.Fatalf("topic = %q, muốn %q", p.Topic, LivePollTopic)
	}
	var pkt livePollPacket
	if err := json.Unmarshal([]byte(p.Data), &pkt); err != nil {
		t.Fatal(err)
	}
	return pkt
}

func TestLivePoll_BroadcastKeepsResultsAwayFromStudentsUntilRevealed(t *testing.T) {
	f := newLivePollFixture(t)
	poll := f.choice()

	opened := f.lk.nextPacket(t)
	pkt := decodePollPacket(t, opened)
	if pkt.Type != LivePollEventOpened || pkt.Poll.ID != poll.ID || pkt.Poll.Results != nil || len(opened.Identities) != 0 {
		t.Fatalf("poll_opened phải tới cả phòng và chưa có số liệu: %+v identities=%v", pkt, opened.Identities)
	}

	if _, err := f.polls.Vote(f.ctx, f.student, f.live.ID, poll.ID, vote(1)); err != nil {
		t.Fatal(err)
	}
	updated := f.lk.nextPacket(t)
	pkt = decodePollPacket(t, updated)
	if pkt.Type != LivePollEventUpdated || pkt.Poll.Results == nil || pkt.Poll.Results.Counts[1] != 1 || pkt.Poll.Results.VoterCount != 1 {
		t.Fatalf("poll_updated: %+v", pkt)
	}
	if len(pkt.Poll.Results.Voters) != 0 || pkt.Poll.MyOption != nil {
		t.Fatalf("gói phát không được mang phiếu từng người: %+v", pkt.Poll)
	}
	// Chưa công bố: chỉ tới host và giáo viên trong phòng, không tới học viên.
	if !slices.Contains(updated.Identities, f.host.String()) || !slices.Contains(updated.Identities, f.teacher.String()) ||
		slices.Contains(updated.Identities, f.student.String()) || len(updated.Identities) != 2 {
		t.Fatalf("người nhận số liệu chưa công bố = %v", updated.Identities)
	}

	if _, err := f.polls.Reveal(f.ctx, f.host, f.live.ID, poll.ID); err != nil {
		t.Fatal(err)
	}
	revealed := f.lk.nextPacket(t)
	pkt = decodePollPacket(t, revealed)
	if pkt.Type != LivePollEventUpdated || !pkt.Poll.Revealed || pkt.Poll.Results == nil || len(revealed.Identities) != 0 {
		t.Fatalf("sau khi công bố gói phải tới cả phòng: %+v identities=%v", pkt, revealed.Identities)
	}

	if _, err := f.polls.Close(f.ctx, f.host, f.live.ID, poll.ID); err != nil {
		t.Fatal(err)
	}
	closed := f.lk.nextPacket(t)
	if pkt = decodePollPacket(t, closed); pkt.Type != LivePollEventClosed || pkt.Poll.Status != model.LivePollStatusClosed || len(closed.Identities) != 0 {
		t.Fatalf("poll_closed: %+v", pkt)
	}
	// Đóng lần hai không phát lại.
	if _, err := f.polls.Close(f.ctx, f.host, f.live.ID, poll.ID); err != nil {
		t.Fatal(err)
	}
	f.lk.noPacket(t)
}

func TestLivePoll_VoteBurstIsThrottledToFewUpdates(t *testing.T) {
	f := newLivePollFixture(t)
	f.polls.throttle = newLivePollThrottle(300 * time.Millisecond)
	poll := f.choice()
	f.lk.nextPacket(t) // poll_opened

	const voters = 60
	var packets []livePollPacket
	drain := func() {
		for {
			select {
			case p := <-f.lk.sent:
				packets = append(packets, decodePollPacket(t, p))
				continue
			default:
			}
			return
		}
	}
	for i := 0; i < voters; i++ {
		uid := f.student
		if i > 0 {
			uid = f.student2()
		}
		if _, err := f.polls.Vote(f.ctx, uid, f.live.ID, poll.ID, vote(i%3)); err != nil {
			t.Fatal(err)
		}
		drain()
	}
	// Lần phát cuối khoảng mang số liệu mới nhất: chờ tới khi thấy đủ phiếu thay vì ngủ một khoảng cố định.
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		drain()
		if len(packets) > 0 && packets[len(packets)-1].Poll.Results.VoterCount == voters {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(packets) == 0 || packets[len(packets)-1].Poll.Results.VoterCount != voters {
		t.Fatalf("gói cuối phải mang số liệu mới nhất (%d phiếu), nhận %d gói", voters, len(packets))
	}
	if len(packets) >= voters {
		t.Fatalf("%d lượt bình chọn phát %d gói poll_updated, muốn ít hơn số phiếu", voters, len(packets))
	}
}

func TestLivePollThrottle_CoalescesBurstIntoLeadingAndOneTrailing(t *testing.T) {
	th := newLivePollThrottle(150 * time.Millisecond)
	id := uuid.New()
	fired := make(chan struct{}, 100)
	for i := 0; i < 100; i++ {
		th.trigger(id, func() { fired <- struct{}{} })
	}
	for i := 0; i < 2; i++ { // một lần ngay + một lần cuối khoảng
		select {
		case <-fired:
		case <-time.After(5 * time.Second):
			t.Fatalf("mới thấy %d lần phát, muốn 2", i)
		}
	}
	select {
	case <-fired:
		t.Fatal("100 lần gọi liên tiếp chỉ được phát đúng hai lần")
	case <-time.After(400 * time.Millisecond):
	}
}

func TestLivePollThrottle_ForgetCancelsPendingTrailingFire(t *testing.T) {
	th := newLivePollThrottle(time.Hour)
	id := uuid.New()
	fired := make(chan struct{}, 10)
	th.trigger(id, func() { fired <- struct{}{} })
	th.trigger(id, func() { fired <- struct{}{} }) // vào hàng chờ cuối khoảng
	<-fired                                        // lần phát ngay
	th.forget(id)
	select {
	case <-fired:
		t.Fatal("lần phát chờ phải bị huỷ khi câu hỏi đã đóng")
	case <-time.After(300 * time.Millisecond):
	}
	if len(th.state) != 0 {
		t.Fatalf("trạng thái gộp gói còn sót: %d", len(th.state))
	}
}

func TestLivePoll_CloseCancelsPendingTrailingUpdate(t *testing.T) {
	f := newLivePollFixture(t)
	f.polls.throttle = newLivePollThrottle(time.Hour)
	poll := f.choice()
	f.lk.nextPacket(t) // poll_opened
	s2 := f.student2()
	for _, uid := range []uuid.UUID{f.student, s2} {
		if _, err := f.polls.Vote(f.ctx, uid, f.live.ID, poll.ID, vote(1)); err != nil {
			t.Fatal(err)
		}
	}
	if pkt := decodePollPacket(t, f.lk.nextPacket(t)); pkt.Type != LivePollEventUpdated { // lần phát ngay của phiếu đầu
		t.Fatalf("gói đầu = %s", pkt.Type)
	}
	if _, err := f.polls.Close(f.ctx, f.host, f.live.ID, poll.ID); err != nil {
		t.Fatal(err)
	}
	closed := decodePollPacket(t, f.lk.nextPacket(t))
	if closed.Type != LivePollEventClosed || closed.Poll.Results.VoterCount != 2 {
		t.Fatalf("gói đóng phải mang số liệu cuối: %+v", closed)
	}
	f.lk.noPacket(t) // lần phát chờ của phiếu thứ hai đã bị huỷ
	if len(f.polls.throttle.state) != 0 {
		t.Fatal("đóng câu hỏi phải dọn trạng thái gộp gói")
	}
}

// slowReadRepo làm chậm đọc câu hỏi để chứng minh mốc thời gian của gói được lấy trước khi đọc.
type slowReadRepo struct {
	repository.LivePollRepositoryInterface
	delay time.Duration
}

func (r slowReadRepo) GetByID(ctx context.Context, id uuid.UUID) (*model.LivePoll, error) {
	time.Sleep(r.delay)
	return r.LivePollRepositoryInterface.GetByID(ctx, id)
}

func TestLivePoll_PacketTimestampIsTakenBeforeReadingState(t *testing.T) {
	f := newLivePollFixture(t)
	poll := f.choice()
	f.lk.nextPacket(t)
	f.polls.repo = slowReadRepo{LivePollRepositoryInterface: f.polls.repo, delay: 250 * time.Millisecond}

	start := time.Now()
	f.polls.publish(poll.ID, LivePollEventUpdated)
	pkt := decodePollPacket(t, f.lk.nextPacket(t))
	if pkt.Timestamp > start.Add(100*time.Millisecond).UnixMilli() {
		t.Fatalf("mốc gói %d phải gần lúc bắt đầu phát (%d), không phải sau khi đọc DB", pkt.Timestamp, start.UnixMilli())
	}
}

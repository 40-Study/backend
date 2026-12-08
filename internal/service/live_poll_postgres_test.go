package service

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func TestLivePoll_OnlySessionManagersCreateAndModerate(t *testing.T) {
	f := newLivePollFixture(t)
	req := dto.CreateLivePollDTO{Question: "Q?", Options: []string{"a", "b"}}

	otherClass := model.Class{Name: "Lớp khác " + uuid.NewString()[:6]}
	mustCreate(t, f.db, &otherClass)
	otherTeacher := f.user("Thầy lớp khác")
	mustCreate(t, f.db, &model.TeacherClass{TeacherID: otherTeacher, ClassID: otherClass.ID})
	outsider := f.user("Người ngoài")
	outsiders := map[string]uuid.UUID{"học viên": f.student, "giáo viên lớp khác": otherTeacher, "người ngoài": outsider}

	for name, uid := range outsiders {
		if _, err := f.polls.Create(f.ctx, uid, f.live.ID, req); !denied(err) {
			t.Fatalf("%s tạo câu hỏi: err = %v, muốn bị từ chối", name, err)
		}
	}

	poll := f.create(f.teacher, req) // giáo viên lớp (không phải host) tạo được
	actions := map[string]func(uid uuid.UUID) error{
		"đóng":    func(uid uuid.UUID) error { _, err := f.polls.Close(f.ctx, uid, f.live.ID, poll.ID); return err },
		"công bố": func(uid uuid.UUID) error { _, err := f.polls.Reveal(f.ctx, uid, f.live.ID, poll.ID); return err },
		"đáp án": func(uid uuid.UUID) error {
			i := 0
			_, err := f.polls.SetCorrect(f.ctx, uid, f.live.ID, poll.ID, &i)
			return err
		},
	}
	for action, call := range actions {
		for name, uid := range outsiders {
			if err := call(uid); !denied(err) {
				t.Fatalf("%s bởi %s: err = %v, muốn bị từ chối", action, name, err)
			}
		}
	}
	if got, err := f.polls.Close(f.ctx, f.host, f.live.ID, poll.ID); err != nil || got.Status != model.LivePollStatusClosed {
		t.Fatalf("host đóng: %v %+v", err, got)
	}
}

func TestLivePoll_VoteAuthorizationAndRules(t *testing.T) {
	f := newLivePollFixture(t)
	poll := f.choice()
	outsider := f.user("Người ngoài")

	if _, err := f.polls.Vote(f.ctx, outsider, f.live.ID, poll.ID, vote(0)); !denied(err) {
		t.Fatalf("người ngoài bình chọn: err = %v", err)
	}
	for name, uid := range map[string]uuid.UUID{"host": f.host, "giáo viên lớp": f.teacher} {
		_, err := f.polls.Vote(f.ctx, uid, f.live.ID, poll.ID, vote(0))
		wantPollError(t, err, "POLL_MANAGER_CANNOT_VOTE")
		_ = name
	}

	// Chỉ số lựa chọn ngoài giới hạn hoặc thiếu.
	for _, req := range []dto.VoteLivePollDTO{vote(-1), vote(3), vote(99), {}} {
		_, err := f.polls.Vote(f.ctx, f.student, f.live.ID, poll.ID, req)
		wantPollError(t, err, "POLL_INVALID_OPTION")
	}

	// Học viên bị kick không bình chọn được.
	kicked := f.student2()
	if err := f.db.Model(&model.Participant{}).Where("user_id = ?", kicked).Update("is_kicked", true).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := f.polls.Vote(f.ctx, kicked, f.live.ID, poll.ID, vote(0)); !denied(err) {
		t.Fatalf("học viên bị kick: err = %v", err)
	}

	// Câu hỏi của phiên khác không mở được bằng id phiên này.
	other := f.session(model.LivestreamStatusLive, 0, 100, false)
	_, err := f.polls.Vote(f.ctx, f.student, other.ID, poll.ID, vote(0))
	wantPollError(t, err, "ERR_NOT_FOUND")

	// Buổi đã kết thúc: không bình chọn, không tạo mới.
	ended := f.session(model.LivestreamStatusEnded, -time.Hour, 100, false)
	if _, err := f.polls.Create(f.ctx, f.host, ended.ID, dto.CreateLivePollDTO{Question: "Q", Options: []string{"a", "b"}}); err == nil {
		t.Fatal("tạo câu hỏi ở buổi đã kết thúc phải bị chặn")
	}
}

func TestLivePoll_OneVotePerUserChangeableUntilClosed(t *testing.T) {
	f := newLivePollFixture(t)
	poll := f.choice()
	s2 := f.student2()

	for _, step := range []struct {
		user uuid.UUID
		opt  int
	}{{f.student, 0}, {s2, 1}, {f.student, 2}, {f.student, 1}} {
		if _, err := f.polls.Vote(f.ctx, step.user, f.live.ID, poll.ID, vote(step.opt)); err != nil {
			t.Fatalf("bình chọn: %v", err)
		}
	}
	res, err := f.polls.Results(f.ctx, f.host, f.live.ID, poll.ID)
	if err != nil {
		t.Fatal(err)
	}
	r := res.Results
	if r.VoterCount != 2 || r.Counts[0] != 0 || r.Counts[1] != 2 || r.Counts[2] != 0 || r.EligibleCount != 2 {
		t.Fatalf("kết quả = %+v, muốn 2 người cùng chọn lựa chọn 1 (mỗi người một phiếu)", r)
	}
	var rows int64
	f.db.Model(&model.LivePollVote{}).Where("poll_id = ?", poll.ID).Count(&rows)
	if rows != 2 {
		t.Fatalf("số dòng phiếu = %d, muốn 2", rows)
	}

	if _, err := f.polls.Close(f.ctx, f.teacher, f.live.ID, poll.ID); err != nil {
		t.Fatal(err)
	}
	_, err = f.polls.Vote(f.ctx, f.student, f.live.ID, poll.ID, vote(0))
	wantPollError(t, err, "POLL_CLOSED")
	if res, _ = f.polls.Results(f.ctx, f.host, f.live.ID, poll.ID); res.Results.Counts[1] != 2 {
		t.Fatalf("phiếu sau khi đóng phải giữ nguyên: %+v", res.Results)
	}
	// Đóng lần nữa vẫn thành công (idempotent).
	if _, err := f.polls.Close(f.ctx, f.host, f.live.ID, poll.ID); err != nil {
		t.Fatalf("đóng lần hai: %v", err)
	}
}

func TestLivePoll_StudentsNeverSeePerUserVotesAndSeeCountsOnlyAfterRevealOrClose(t *testing.T) {
	f := newLivePollFixture(t)
	poll := f.choice()
	if _, err := f.polls.Vote(f.ctx, f.student, f.live.ID, poll.ID, vote(1)); err != nil {
		t.Fatal(err)
	}

	list, err := f.polls.List(f.ctx, f.student, f.live.ID)
	if err != nil || len(list) != 1 {
		t.Fatalf("danh sách của học viên: %v %+v", err, list)
	}
	if list[0].Results != nil || list[0].ResultsVisible || list[0].MyOption == nil || *list[0].MyOption != 1 {
		t.Fatalf("trước khi công bố học viên chỉ thấy lựa chọn của mình: %+v", list[0])
	}
	_, err = f.polls.Results(f.ctx, f.student, f.live.ID, poll.ID)
	wantPollError(t, err, "POLL_RESULTS_HIDDEN")

	// Người quản trị thấy số liệu và ai chọn gì.
	mgr, err := f.polls.Results(f.ctx, f.teacher, f.live.ID, poll.ID)
	if err != nil || len(mgr.Results.Voters) != 1 || mgr.Results.Voters[0].UserID != f.student ||
		mgr.Results.Voters[0].UserName != f.studentFullName || mgr.Results.Voters[0].OptionIndex != 1 {
		t.Fatalf("kết quả của giáo viên: %v %+v", err, mgr)
	}

	// Sau khi công bố: có số liệu gộp, vẫn không có danh sách người bầu.
	if _, err := f.polls.Reveal(f.ctx, f.host, f.live.ID, poll.ID); err != nil {
		t.Fatal(err)
	}
	got, err := f.polls.Results(f.ctx, f.student, f.live.ID, poll.ID)
	if err != nil || got.Results == nil || got.Results.Counts[1] != 1 || len(got.Results.Voters) != 0 {
		t.Fatalf("học viên sau công bố: %v %+v", err, got)
	}
	if got.Results.CorrectOption != nil {
		t.Fatal("chưa đánh dấu đáp án thì không có correct_option")
	}
	i := 1
	if _, err := f.polls.SetCorrect(f.ctx, f.host, f.live.ID, poll.ID, &i); err != nil {
		t.Fatal(err)
	}
	list, _ = f.polls.List(f.ctx, f.student, f.live.ID)
	if list[0].Results == nil || list[0].Results.CorrectOption == nil || *list[0].Results.CorrectOption != 1 || len(list[0].Results.Voters) != 0 {
		t.Fatalf("danh sách sau khi đánh dấu đáp án: %+v", list[0])
	}
}

func TestLivePoll_CloseRevealsToStudentsAndCorrectOptionRules(t *testing.T) {
	f := newLivePollFixture(t)
	poll := f.create(f.host, dto.CreateLivePollDTO{Question: "Q", Options: []string{"a", "b"}, CorrectOption: ptrInt(0)})
	list, _ := f.polls.List(f.ctx, f.student, f.live.ID)
	if list[0].Results != nil {
		t.Fatalf("đáp án đúng không được lộ khi chưa công bố: %+v", list[0])
	}
	if _, err := f.polls.Close(f.ctx, f.host, f.live.ID, poll.ID); err != nil {
		t.Fatal(err)
	}
	list, _ = f.polls.List(f.ctx, f.student, f.live.ID)
	if list[0].Results == nil || list[0].Results.CorrectOption == nil || *list[0].Results.CorrectOption != 0 {
		t.Fatalf("sau khi đóng học viên thấy kết quả + đáp án: %+v", list[0])
	}
	_, err := f.polls.SetCorrect(f.ctx, f.host, f.live.ID, poll.ID, ptrInt(5))
	wantPollError(t, err, "POLL_INVALID_OPTION")
	if got, err := f.polls.SetCorrect(f.ctx, f.host, f.live.ID, poll.ID, nil); err != nil || got.Results.CorrectOption != nil {
		t.Fatalf("bỏ đánh dấu đáp án: %v %+v", err, got)
	}
	u := f.create(f.host, dto.CreateLivePollDTO{Kind: model.LivePollKindUnderstanding})
	if len(u.Options) != 3 || u.Options[0] != "Hiểu rồi" {
		t.Fatalf("bộ lựa chọn kiểm tra mức hiểu: %+v", u.Options)
	}
	_, err = f.polls.SetCorrect(f.ctx, f.host, f.live.ID, u.ID, ptrInt(0))
	wantPollError(t, err, "POLL_INVALID")
}

func ptrInt(i int) *int { return &i }

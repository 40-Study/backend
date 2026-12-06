package service

// #13 lọc danh sách bài tập theo status (total SAU lọc) và #14 chi tiết bài tập không lộ đáp án. SQL THẬT.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestParentChild_AssignmentsStatusFilter_TotalAfterFilter(t *testing.T) {
	w := newParentChildWorld(t)
	w.link(true, true)
	ctx := context.Background()
	dash := NewParentDashboardService(repository.NewParentStudentRepository(w.db), repository.NewUserRepository(w.db),
		repository.NewEnrollmentRepository(w.db), nil, nil, repository.NewSubmissionRepository(w.db), nil)

	past, future := time.Now().Add(-48*time.Hour), time.Now().Add(48*time.Hour)
	c := w.class("Lớp", "active", nil)
	w.assignment(c, "overdue-1", &past, true)
	w.assignment(c, "overdue-2", &past, true)
	w.assignment(c, "not-started", &future, true)
	done := w.assignment(c, "done", &past, true)
	wrong := w.assignment(c, "wrong", &future, true)
	w.assignment(c, "draft-overdue", &past, false)
	w.submit(done, model.VerdictAccepted, time.Now())
	w.submit(wrong, model.VerdictWrongAnswer, time.Now())

	cases := map[string]int64{"": 5, "overdue": 2, "not_started": 1, "completed": 1, "in_progress": 1}
	for status, wantTotal := range cases {
		got, err := dash.GetChildAssignments(ctx, w.parent.ID, w.child.ID, status, 1, 1)
		if err != nil {
			t.Fatalf("status=%q: %v", status, err)
		}
		if got.Total != wantTotal {
			t.Errorf("status=%q: total=%d, muốn %d (tổng SAU lọc)", status, got.Total, wantTotal)
		}
		if got.Stats.TotalAssignments != 5 {
			t.Errorf("status=%q: stats phải là của toàn bộ (5), nhận %d", status, got.Stats.TotalAssignments)
		}
		for _, a := range got.Assignments {
			if status != "" && a.Status != status {
				t.Errorf("status=%q: dòng %s có trạng thái %q", status, a.Title, a.Status)
			}
		}
	}
	// Trang 2 của bộ lọc overdue (cỡ 1) vẫn là bài quá hạn còn lại.
	p2, err := dash.GetChildAssignments(ctx, w.parent.ID, w.child.ID, "overdue", 2, 1)
	if err != nil || len(p2.Assignments) != 1 || p2.Assignments[0].Status != "overdue" {
		t.Fatalf("trang 2 overdue: %+v %v", p2, err)
	}

	_, err = dash.GetChildAssignments(ctx, w.parent.ID, w.child.ID, "graded", 1, 20)
	wantKnown(t, err, 400, "ERR_INVALID_STATUS")
}

func TestParentChild_AssignmentDetail_NoAnswerLeak(t *testing.T) {
	w := newParentChildWorld(t)
	w.link(true, true)
	ctx := context.Background()
	c := w.class("Lớp Go", "active", nil)
	due := time.Now().Add(-time.Hour)
	a := w.assignment(c, "Tổng hai số", &due, true)
	w.must(w.db.Create(&model.TestCase{AssignmentID: a.ID, Input: "HIDDEN_INPUT_SECRET", ExpectedOutput: "HIDDEN_OUTPUT_SECRET", IsHidden: true}).Error)
	w.must(w.db.Create(&model.TestCase{AssignmentID: a.ID, Input: "PUBLIC_INPUT", ExpectedOutput: "PUBLIC_OUTPUT"}).Error)
	w.submit(a, model.VerdictWrongAnswer, time.Now().Add(-3*time.Hour))
	w.submit(a, model.VerdictAccepted, time.Now().Add(-2*time.Hour))
	w.grade(c, &a, 9, 10, time.Now().Add(-90*time.Minute))

	got, err := w.svc.GetChildAssignment(ctx, w.parent.ID, w.child.ID, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ClassID != c.ID.String() || got.ClassName != c.Name || got.TeacherName != w.teacher.UserName || got.Status != "completed" {
		t.Errorf("thông tin bài: %+v", got)
	}
	if got.Attachments == nil || len(got.Attachments) != 0 {
		t.Errorf("attachments phải là mảng rỗng, nhận %#v", got.Attachments)
	}
	sub := got.Submission
	if sub == nil || sub.Status != "accepted" || sub.Score == nil || *sub.Score != 9 || *sub.MaxScore != 10 ||
		sub.Feedback == nil || sub.GradedAt == nil {
		t.Fatalf("bài nộp mới nhất + điểm: %+v", sub)
	}
	raw, _ := json.Marshal(got)
	for _, leak := range []string{"SECRET", "PUBLIC_INPUT", "PUBLIC_OUTPUT", "test_case", "expected_output", "starter_code", "\"code\""} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("JSON chi tiết bài lộ %q: %s", leak, raw)
		}
	}

	// Phạm vi: bản nháp, bài lớp con không học, id ngẫu nhiên -> 404 như nhau.
	draft := w.assignment(c, "Nháp", nil, false)
	foreign := w.assignment(w.class("Khác", "", nil), "Lớp khác", nil, true)
	for name, id := range map[string]uuid.UUID{"bản nháp": draft.ID, "lớp khác": foreign.ID, "id ngẫu nhiên": uuid.New()} {
		_, err := w.svc.GetChildAssignment(ctx, w.parent.ID, w.child.ID, id)
		if err == nil {
			t.Errorf("%s: muốn 404, nhận nil", name)
			continue
		}
		wantKnown(t, err, 404, "ERR_NOT_FOUND")
	}

	// Chưa liên kết -> 403 như các route phụ huynh cũ.
	stranger := w.user("s", "PARENT")
	_, err = w.svc.GetChildAssignment(ctx, stranger.ID, w.child.ID, a.ID)
	wantKnown(t, err, 403, childNotLinkedCode)
}

// Chưa nộp: submission null; tắt quyền xem điểm: bài nộp không kèm điểm.
func TestParentChild_AssignmentDetail_UnsubmittedAndGradeFlag(t *testing.T) {
	w := newParentChildWorld(t)
	w.link(false, true)
	ctx := context.Background()
	c := w.class("Lớp", "active", nil)
	open := w.assignment(c, "Chưa nộp", nil, true)
	got, err := w.svc.GetChildAssignment(ctx, w.parent.ID, w.child.ID, open.ID)
	if err != nil || got.Submission != nil || got.Status != "not_started" {
		t.Fatalf("bài chưa nộp: %+v %v", got, err)
	}
	graded := w.assignment(c, "Đã chấm", nil, true)
	w.submit(graded, model.VerdictAccepted, time.Now())
	w.grade(c, &graded, 5, 10, time.Now())
	got, err = w.svc.GetChildAssignment(ctx, w.parent.ID, w.child.ID, graded.ID)
	if err != nil || got.Submission == nil || got.Submission.Score != nil || got.Submission.Feedback != nil {
		t.Fatalf("tắt quyền xem điểm vẫn lộ điểm: %+v %v", got.Submission, err)
	}
}

// Bài hẹn giờ (đã công bố, start_time ở tương lai): phụ huynh thấy bài trong chi tiết nhưng chưa có đề; tới giờ thì có.
func TestParentChild_AssignmentDetail_ScheduledHidesDescriptionUntilStart(t *testing.T) {
	w := newParentChildWorld(t)
	w.link(false, true)
	ctx := context.Background()
	c := w.class("Lớp", "active", nil)
	for _, tc := range []struct {
		name   string
		start  time.Time
		hidden bool
	}{{"chưa tới giờ", parentChildNow.Add(2 * time.Hour), true}, {"đã tới giờ", parentChildNow.Add(-time.Hour), false}} {
		a := w.assignment(c, "Hẹn giờ "+tc.name, nil, true)
		if err := w.db.Model(&a).Updates(map[string]interface{}{"start_time": tc.start, "description": "Đề bí mật"}).Error; err != nil {
			t.Fatal(err)
		}
		got, err := w.svc.GetChildAssignment(ctx, w.parent.ID, w.child.ID, a.ID)
		if err != nil || got == nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if (got.Description == "") != tc.hidden || got.Title == "" {
			t.Fatalf("%s: description=%q, muốn ẩn=%v", tc.name, got.Description, tc.hidden)
		}
	}
}


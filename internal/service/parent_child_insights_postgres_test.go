package service

// #10 insight theo kỳ và #7 gợi ý khoá học. SQL THẬT, "bây giờ" cố định (parentChildNow = 25/11/2026 10:00 giờ VN).

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"study.com/v1/internal/model"
)

func ictAt(month time.Month, day, hour int) time.Time {
	return time.Date(2026, month, day, hour, 0, 0, 0, sessionDayZone)
}

func TestParentChild_InsightsWeek(t *testing.T) {
	w := newParentChildWorld(t)
	w.link(true, true)
	ctx := context.Background()
	c := w.class("Lớp", "active", nil)

	// Kỳ này = [19/11, 26/11), kỳ trước = [12/11, 19/11).
	w.grade(c, nil, 6, 10, ictAt(11, 20, 9))
	w.grade(c, nil, 8, 10, ictAt(11, 24, 9))
	w.grade(c, nil, 9, 10, ictAt(11, 15, 9)) // kỳ trước: 90
	a := w.assignment(c, "A", nil, true)
	b := w.assignment(c, "B", nil, true)
	w.submit(a, model.VerdictWrongAnswer, ictAt(11, 21, 8))
	w.submit(a, model.VerdictAccepted, ictAt(11, 21, 9)) // nộp lại cùng bài: chỉ tính 1
	w.submit(b, model.VerdictAccepted, ictAt(11, 24, 8))
	overdueDue, futureDue := ictAt(11, 22, 23), ictAt(11, 28, 23)
	w.assignment(c, "C quá hạn", &overdueDue, true)
	w.assignment(c, "D chưa tới hạn", &futureDue, true)
	e := w.assignment(c, "E đã nộp", &overdueDue, true)
	w.submit(e, model.VerdictAccepted, ictAt(11, 10, 8)) // nộp trước kỳ: không quá hạn, không tính vào submitted kỳ này
	w.session(c, 1, ictDay(11, 20), model.AttendancePresent)
	w.session(c, 2, ictDay(11, 23), model.AttendanceAbsent)
	w.session(c, 3, ictDay(11, 24), model.AttendanceLate)
	w.session(c, 4, ictDay(11, 14), model.AttendancePresent) // kỳ trước: 100%

	got, err := w.svc.GetChildInsights(ctx, w.parent.ID, w.child.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Period != "week" || !got.Range.From.Equal(ictDay(11, 19)) || !got.Range.To.Equal(ictDay(11, 26)) || !got.PreviousRange.From.Equal(ictDay(11, 12)) {
		t.Errorf("khung thời gian: %+v / %+v", got.Range, got.PreviousRange)
	}
	m := got.Metrics
	if m.AverageScore.Value == nil || *m.AverageScore.Value != 70 || *m.AverageScore.Previous != 90 || m.AverageScore.Trend != "down" {
		t.Errorf("average_score: %+v", m.AverageScore)
	}
	if m.SubmittedCount.Value != 2 || m.OverdueCount.Value != 1 {
		t.Errorf("submitted=%d overdue=%d, muốn 2 và 1", m.SubmittedCount.Value, m.OverdueCount.Value)
	}
	if m.AttendanceRate.Value == nil || *m.AttendanceRate.Value != 66.7 || *m.AttendanceRate.Previous != 100 || m.AttendanceRate.Trend != "down" {
		t.Errorf("attendance_rate: %+v", m.AttendanceRate)
	}
	for _, f := range []string{m.AverageScore.Formula, m.SubmittedCount.Formula, m.OverdueCount.Formula, m.AttendanceRate.Formula} {
		if f == "" {
			t.Error("thiếu formula")
		}
	}
	if len(got.Series) != 7 || !got.Series[0].BucketStart.Equal(ictDay(11, 19)) {
		t.Fatalf("series theo ngày: %+v", got.Series)
	}
	if got.Series[2].SubmittedCount != 1 || got.Series[1].AverageScore == nil || *got.Series[1].AverageScore != 60 {
		t.Errorf("series 20-21/11: %+v %+v", got.Series[1], got.Series[2])
	}
	joined := strings.Join(got.Notes, " | ")
	for _, want := range []string{"giảm", "quá hạn", "chuyên cần"} {
		if !strings.Contains(joined, want) {
			t.Errorf("notes thiếu %q: %v", want, got.Notes)
		}
	}

	month, err := w.svc.GetChildInsights(ctx, w.parent.ID, w.child.ID, "month")
	if err != nil || len(month.Series) != 4 || !month.Range.From.Equal(ictDay(10, 29)) {
		t.Fatalf("period=month: %+v %v", month, err)
	}
	_, err = w.svc.GetChildInsights(ctx, w.parent.ID, w.child.ID, "year")
	wantKnown(t, err, 400, "ERR_INVALID_PERIOD")
	stranger := w.user("s", "PARENT")
	_, err = w.svc.GetChildInsights(ctx, stranger.ID, w.child.ID, "week")
	wantKnown(t, err, 403, childNotLinkedCode)
}

// Tắt quyền điểm/điểm danh: giá trị null (không phải 0) và không có ghi chú về điểm/chuyên cần.
func TestParentChild_Insights_RespectsFlags(t *testing.T) {
	w := newParentChildWorld(t)
	w.link(false, false)
	c := w.class("Lớp", "active", nil)
	w.grade(c, nil, 1, 10, ictAt(11, 20, 9))
	w.session(c, 1, ictDay(11, 20), model.AttendanceAbsent)
	got, err := w.svc.GetChildInsights(context.Background(), w.parent.ID, w.child.ID, "week")
	if err != nil {
		t.Fatal(err)
	}
	if got.Metrics.AverageScore.Value != nil || got.Metrics.AttendanceRate.Value != nil || got.Series[1].AverageScore != nil {
		t.Errorf("lộ dữ liệu bị tắt quyền: %+v", got.Metrics)
	}
}

func TestParentChild_RecommendedCourses(t *testing.T) {
	w := newParentChildWorld(t)
	w.link(true, true)
	ctx := context.Background()
	catA, catB := model.Category{Name: "Lập trình", Slug: "lt-" + w.child.UserName}, model.Category{Name: "Toán", Slug: "toan-" + w.child.UserName}
	w.must(w.db.Create(&catA).Error)
	w.must(w.db.Create(&catB).Error)
	course := func(slug string, cat model.Category, status string, students int) model.Course {
		c := model.Course{InstructorID: w.teacher.ID, CategoryID: &cat.ID, Title: slug, Slug: slug + "-" + w.child.UserName,
			Price: decimal.Zero, Status: status, TotalStudents: students}
		w.must(w.db.Create(&c).Error)
		return c
	}
	enrolled := course("e1", catA, "published", 999)
	w.must(w.db.Create(&model.Enrollment{UserID: w.child.ID, CourseID: enrolled.ID}).Error)
	a1, a2 := course("a1", catA, "published", 5), course("a2", catA, "published", 50)
	course("a3-draft", catA, "draft", 500)
	deleted := course("a4-deleted", catA, "published", 400)
	w.must(w.db.Delete(&deleted).Error)
	b1, b2 := course("b1", catB, "published", 100), course("b2", catB, "published", 1)

	got, err := w.svc.GetRecommendedCourses(ctx, w.parent.ID, w.child.ID, 3)
	if err != nil {
		t.Fatal(err)
	}
	wantIDs := []string{a2.ID.String(), a1.ID.String(), b1.ID.String()}
	if len(got.Items) != 3 {
		t.Fatalf("muốn 3 khoá, nhận %d", len(got.Items))
	}
	for i, it := range got.Items {
		if it.ID.String() != wantIDs[i] {
			t.Errorf("vị trí %d: %s (%s), muốn %s", i, it.Title, it.ID, wantIDs[i])
		}
		if it.Reason == "" || it.Status != "published" {
			t.Errorf("khoá %s thiếu reason hoặc không published: %+v", it.Title, it)
		}
	}
	if !strings.Contains(got.Items[0].Reason, "Lập trình") || !strings.Contains(got.Items[2].Reason, "học viên") {
		t.Errorf("reason: %q / %q", got.Items[0].Reason, got.Items[2].Reason)
	}

	all, err := w.svc.GetRecommendedCourses(ctx, w.parent.ID, w.child.ID, 0) // mặc định 10
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Items) != 4 || all.Items[3].ID != b2.ID {
		t.Errorf("mặc định: muốn a2,a1,b1,b2 (bỏ khoá đã ghi danh/nháp/đã xoá), nhận %d khoá", len(all.Items))
	}
	if capped, err := w.svc.GetRecommendedCourses(ctx, w.parent.ID, w.child.ID, 100); err != nil || len(capped.Items) > 20 {
		t.Errorf("limit 100 phải cắt về <= 20: %v", err)
	}
	stranger := w.user("s", "PARENT")
	_, err = w.svc.GetRecommendedCourses(ctx, stranger.ID, w.child.ID, 3)
	wantKnown(t, err, 403, childNotLinkedCode)
}

package service

// Thống kê tổng quan của giảng viên — Postgres thật, schema tạm cô lập. Mỗi test dựng một giảng viên có dữ liệu và một
// giảng viên khác có dữ liệu "mồi" ở mọi nhóm; kết quả phải chỉ gồm dữ liệu của người đầu.

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type overviewWorld struct {
	t       *testing.T
	db      *gorm.DB
	teacher uuid.UUID
	other   uuid.UUID
}

func (w *overviewWorld) create(v interface{}) {
	w.t.Helper()
	if err := w.db.Create(v).Error; err != nil {
		w.t.Fatalf("tạo %T: %v", v, err)
	}
}

func (w *overviewWorld) user(tag string) uuid.UUID {
	w.t.Helper()
	s := uuid.NewString()
	u := model.User{Email: "qa-overview-" + tag + "-" + s + "@40study.test", PasswordHash: "x", UserName: "QA-ov-" + tag + "-" + s[:8]}
	w.create(&u)
	return u.ID
}

func (w *overviewWorld) course(owner uuid.UUID, title string) model.Course {
	w.t.Helper()
	c := model.Course{InstructorID: owner, Title: title, Slug: "qa-ov-" + uuid.NewString(), Price: decimal.NewFromInt(1000000), Status: model.CourseStatusPublished}
	w.create(&c)
	return c
}

func (w *overviewWorld) class(course uuid.UUID, name string) model.Class {
	w.t.Helper()
	c := model.Class{Name: name, CourseID: &course, Status: "active"}
	w.create(&c)
	return c
}

func (w *overviewWorld) joinClass(student, class uuid.UUID, at time.Time, status string) {
	w.t.Helper()
	w.create(&model.StudentClass{StudentID: student, ClassID: class, EnrolledAt: at, Status: status})
}

func (w *overviewWorld) session(class uuid.UUID, n int, day string, status model.ClassSessionStatus) model.ClassSession {
	w.t.Helper()
	d, _ := time.Parse("2006-01-02", day)
	s := model.ClassSession{ClassID: class, SessionNumber: n, Date: d, StartTime: "08:00", EndTime: "09:30", Status: status}
	w.create(&s)
	return s
}

func (w *overviewWorld) attend(session, student uuid.UUID, status model.AttendanceStatus) {
	w.t.Helper()
	w.create(&model.SessionAttendance{SessionID: session, StudentID: student, Status: status})
}

func (w *overviewWorld) assignment(class uuid.UUID, title string, published bool) model.Assignment {
	w.t.Helper()
	a := model.Assignment{Title: title, ClassID: &class, Difficulty: "easy", Language: []string{"python"}, IsPublished: published}
	w.create(&a)
	return a
}

func (w *overviewWorld) submit(assignment, student uuid.UUID, late bool, at time.Time) {
	w.t.Helper()
	s := model.Submission{AssignmentID: assignment, UserID: student, Language: "python", Code: "print(1)", IsLate: late}
	s.CreatedAt = at
	w.create(&s)
}

func (w *overviewWorld) attempt(quiz, student uuid.UUID, pct int64, passed bool, mode string, completedAt *time.Time) {
	w.t.Helper()
	p := decimal.NewFromInt(pct)
	a := model.QuizAttempt{UserID: student, QuizID: quiz, Mode: mode, Percentage: &p, IsPassed: &passed}
	a.CompletedAt = completedAt
	w.create(&a)
}

func (w *overviewWorld) order(course uuid.UUID, status string, total, fee int64, paidAt time.Time) {
	w.t.Helper()
	buyer := w.user("buyer")
	o := model.Order{UserID: buyer, BuyerID: buyer, BeneficiaryUserID: buyer, OrderNumber: "QA-OV-" + uuid.NewString()[:12], Subtotal: decimal.NewFromInt(total),
		TotalAmount: decimal.NewFromInt(total), Status: status, PlatformFeeAmount: decimal.NewFromInt(fee), PaidAt: &paidAt}
	w.create(&o)
	w.create(&model.OrderItem{OrderID: o.ID, CourseID: course, Price: decimal.NewFromInt(total), FinalPrice: decimal.NewFromInt(total)})
}

func (w *overviewWorld) lessonProgress(course model.Course, title string, rows []model.LessonProgress) {
	w.t.Helper()
	sec := model.Section{CourseID: course.ID, Title: "S", DisplayOrder: 1}
	w.create(&sec)
	l := model.Lesson{SectionID: sec.ID, Title: title, DisplayOrder: 1}
	w.create(&l)
	for _, r := range rows {
		var e model.Enrollment
		if err := w.db.Where(model.Enrollment{UserID: r.UserID, CourseID: course.ID}).FirstOrCreate(&e).Error; err != nil {
			w.t.Fatalf("ghi danh: %v", err)
		}
		r.LessonID, r.EnrollmentID = l.ID, e.ID
		w.create(&r)
	}
}

func overviewDay(day string) time.Time {
	t, _ := time.ParseInLocation("2006-01-02 15:04", day+" 12:00", teacherOverviewLoc)
	return t
}

func newOverviewWorld(t *testing.T) (*overviewWorld, *TeacherAnalyticsOverviewService) {
	t.Helper()
	db := isolatedAPISchema(t)
	svc := NewTeacherAnalyticsOverviewService(repository.NewTeacherAnalyticsOverviewRepository(db))
	svc.now = func() time.Time { return overviewDay("2026-12-05") }
	w := &overviewWorld{t: t, db: db}
	w.teacher, w.other = w.user("teacher"), w.user("other")
	return w, svc
}

func TestTeacherOverviewEmptyTeacherHasZeroedSeriesAndNoRates(t *testing.T) {
	w, svc := newOverviewWorld(t)
	got, err := svc.Overview(context.Background(), w.teacher, 6)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.EnrollmentTrend) != 6 || got.EnrollmentTrend[0].Month != "2026-07" || got.EnrollmentTrend[5].Month != "2026-12" {
		t.Fatalf("trend phải đủ 6 tháng 2026-07..2026-12: %+v", got.EnrollmentTrend)
	}
	if len(got.RevenueByMonth) != 6 || len(got.QuizScores.Buckets) != 5 {
		t.Fatalf("revenue %d tháng, quiz %d khoảng", len(got.RevenueByMonth), len(got.QuizScores.Buckets))
	}
	s := got.Summary
	if s.AttendanceRate != nil || s.SubmissionRate != nil || s.OnTimeRate != nil || s.QuizAveragePercent != nil || s.TotalStudents != 0 || s.RevenueNet != 0 {
		t.Fatalf("chưa có dữ liệu thì tỉ lệ phải null, không 0%% giả: %+v", s)
	}
	if got.AttendanceByClass == nil || got.AssignmentSubmitted == nil || got.TopLessons == nil {
		t.Fatal("danh sách rỗng phải là [] chứ không phải null")
	}
}

func TestTeacherOverviewCountsOnlyOwnData(t *testing.T) {
	w, svc := newOverviewWorld(t)
	mine, theirs := w.course(w.teacher, "Khoá của tôi"), w.course(w.other, "Khoá người khác")
	k, k3 := w.class(mine.ID, "Lớp K"), w.class(theirs.ID, "Lớp người khác")
	s0, s1, s2, s3, s4 := w.user("s0"), w.user("s1"), w.user("s2"), w.user("s3"), w.user("s4")

	// Học viên: s0 trước khoảng; s1 + s2 tháng 9 (s1 còn ghi danh khoá sớm hơn, vẫn tháng 9); s3 tháng 12; s4 đã nghỉ.
	w.joinClass(s0, k.ID, overviewDay("2026-05-01"), "active")
	w.joinClass(s1, k.ID, overviewDay("2026-09-15"), "active")
	w.joinClass(s2, k.ID, overviewDay("2026-09-20"), "active")
	w.joinClass(s3, k.ID, overviewDay("2026-12-01"), "active")
	w.joinClass(s4, k.ID, overviewDay("2026-10-01"), "dropped")
	w.joinClass(w.user("stranger"), k3.ID, overviewDay("2026-10-01"), "active")
	w.create(&model.Enrollment{UserID: s1, CourseID: mine.ID, EnrolledAt: overviewDay("2026-09-01")})

	// Điểm danh: 2 buổi hoàn thành trong khoảng, 1 buổi trước khoảng, và 1 lớp của người khác.
	a, b := w.session(k.ID, 1, "2026-11-10", model.SessionCompleted), w.session(k.ID, 2, "2026-11-17", model.SessionCompleted)
	old := w.session(k.ID, 0, "2026-06-01", model.SessionCompleted)
	foreign := w.session(k3.ID, 1, "2026-11-10", model.SessionCompleted)
	w.attend(a.ID, s1, "present")
	w.attend(a.ID, s2, "late")
	w.attend(a.ID, s3, "absent")
	w.attend(b.ID, s1, "excused")
	w.attend(b.ID, s2, "present")
	w.attend(b.ID, s3, "present")
	w.attend(old.ID, s1, "absent")
	w.attend(foreign.ID, s1, "absent")

	// Bài tập: a1 có 2 học viên nộp (s1 đúng hạn rồi nộp lại trễ, s2 trễ), bản nháp không tính, lớp khác không tính.
	a1, draft, other := w.assignment(k.ID, "Bài 1", true), w.assignment(k.ID, "Nháp", false), w.assignment(k3.ID, "Của người khác", true)
	w.submit(a1.ID, s1, false, overviewDay("2026-11-01"))
	w.submit(a1.ID, s1, true, overviewDay("2026-11-05"))
	w.submit(a1.ID, s2, true, overviewDay("2026-11-03"))
	w.submit(a1.ID, s4, false, overviewDay("2026-11-02")) // đã nghỉ lớp: không tính
	oldAsg := w.assignment(k.ID, "Bài cũ trước khoảng", true)
	w.db.Model(&model.Assignment{}).Where("id = ?", oldAsg.ID).Update("created_at", overviewDay("2026-05-01"))
	w.submit(oldAsg.ID, s1, true, overviewDay("2026-05-02")) // bài tạo trước khoảng: không tính
	w.submit(draft.ID, s1, false, overviewDay("2026-11-01"))
	w.submit(other.ID, s1, true, overviewDay("2026-11-01"))

	// Quiz: chỉ lượt chính thức đã nộp trong khoảng (90, 100); luyện tập, thi đấu, chưa nộp, trước khoảng và quiz của người khác bị loại.
	q := model.Quiz{Title: "Quiz của tôi", CourseID: &mine.ID, CreatedBy: &w.teacher}
	qo := model.Quiz{Title: "Quiz khác", CourseID: &theirs.ID, CreatedBy: &w.other}
	w.create(&q)
	w.create(&qo)
	inRange, before := overviewDay("2026-11-10"), overviewDay("2026-05-01")
	w.attempt(q.ID, s1, 90, true, "official", &inRange)
	w.attempt(q.ID, s2, 10, false, "practice", &inRange)
	w.attempt(q.ID, s3, 100, true, "official", &inRange)
	w.attempt(q.ID, s3, 50, false, "contest", &inRange)
	w.attempt(q.ID, s3, 70, true, "official", nil)
	w.attempt(q.ID, s1, 30, false, "official", &before)
	w.attempt(qo.ID, s1, 20, false, "official", &inRange)

	// Doanh thu: đơn hoàn tất tháng 10 (phí 10%), đơn hoàn tiền không tính, đơn của khoá người khác không tính.
	w.order(mine.ID, "completed", 1000000, 100000, overviewDay("2026-10-10"))
	w.order(mine.ID, "refunded", 500000, 50000, overviewDay("2026-11-10"))
	w.order(theirs.ID, "completed", 700000, 70000, overviewDay("2026-10-10"))

	// Bài học: 2 người xem bài của mình (3 lượt xem đã hoàn tất 100%, 0 lượt = tính 1, đang xem 40%), người khác có bài riêng.
	w.lessonProgress(mine, "Bài giảng 1", []model.LessonProgress{
		{UserID: s1, Status: "completed", ViewsCount: 3, WatchedPct: decimal.NewFromInt(100)},
		{UserID: s2, Status: "in_progress", ViewsCount: 0, WatchedPct: decimal.NewFromInt(40)},
		{UserID: s3, Status: "completed", ViewsCount: 7, WatchedPct: decimal.NewFromInt(100), LastAccessedAt: overviewDay("2026-05-01")}, // trước khoảng
	})
	w.lessonProgress(theirs, "Bài giảng người khác", []model.LessonProgress{{UserID: s1, Status: "completed", ViewsCount: 9, WatchedPct: decimal.NewFromInt(100)}})

	got, err := svc.Overview(context.Background(), w.teacher, 6)
	if err != nil {
		t.Fatal(err)
	}

	wantNew, wantCum := []int64{0, 0, 2, 0, 0, 1}, []int64{1, 1, 3, 3, 3, 4}
	for i, m := range got.EnrollmentTrend {
		if m.NewStudents != wantNew[i] || m.Cumulative != wantCum[i] {
			t.Errorf("tháng %s: mới %d luỹ kế %d, muốn %d/%d", m.Month, m.NewStudents, m.Cumulative, wantNew[i], wantCum[i])
		}
	}
	if got.Summary.TotalStudents != 4 || got.Summary.ClassCount != 1 {
		t.Errorf("tổng học viên %d (muốn 4, không tính người nghỉ), lớp %d (muốn 1)", got.Summary.TotalStudents, got.Summary.ClassCount)
	}

	if len(got.AttendanceByClass) != 1 {
		t.Fatalf("điểm danh chỉ của 1 lớp mình: %+v", got.AttendanceByClass)
	}
	ac := got.AttendanceByClass[0]
	if ac.ClassName != "Lớp K" || ac.Present != 3 || ac.Late != 1 || ac.Absent != 1 || ac.Excused != 1 || ac.Rate == nil || *ac.Rate != 0.8 {
		t.Errorf("điểm danh lớp: %+v (rate %v)", ac, ac.Rate)
	}
	if got.Summary.AttendanceRate == nil || *got.Summary.AttendanceRate != 0.8 || got.Summary.SessionsCompleted != 2 {
		t.Errorf("tổng điểm danh %v, buổi hoàn thành %d (muốn 0.8 và 2: buổi cũ và lớp khác bị loại)", got.Summary.AttendanceRate, got.Summary.SessionsCompleted)
	}

	if len(got.AssignmentSubmitted) != 1 {
		t.Fatalf("chỉ bài đã xuất bản của lớp mình: %+v", got.AssignmentSubmitted)
	}
	as := got.AssignmentSubmitted[0]
	if as.Students != 4 || as.Submitted != 2 || as.OnTime != 1 || as.Late != 1 || as.Missing != 2 {
		t.Errorf("bài tập: %+v (lần nộp đầu của s1 đúng hạn, s2 trễ)", as)
	}
	if got.Summary.SubmissionRate == nil || *got.Summary.SubmissionRate != 0.5 || got.Summary.OnTimeRate == nil || *got.Summary.OnTimeRate != 0.5 {
		t.Errorf("tỉ lệ nộp %v / đúng hạn %v, muốn 0.5/0.5", got.Summary.SubmissionRate, got.Summary.OnTimeRate)
	}

	qs := got.QuizScores
	wantBands := []int64{0, 0, 0, 0, 2}
	for i, band := range qs.Buckets {
		if band.Count != wantBands[i] {
			t.Errorf("khoảng %s: %d, muốn %d", band.Label, band.Count, wantBands[i])
		}
	}
	if qs.Attempts != 2 || qs.AveragePercent == nil || *qs.AveragePercent != 95 || qs.PassRate == nil || *qs.PassRate != 1 {
		t.Errorf("quiz: %+v avg %v pass %v", qs, qs.AveragePercent, qs.PassRate)
	}

	oct := got.RevenueByMonth[3]
	if oct.Month != "2026-10" || oct.Gross != 1000000 || oct.PlatformFee != 100000 || oct.Net != 900000 || oct.Orders != 1 || got.Summary.RevenueNet != 900000 {
		t.Errorf("doanh thu tháng 10: %+v, tổng net %v (muốn 900000, đơn hoàn tiền và khoá người khác bị loại)", oct, got.Summary.RevenueNet)
	}
	if got.RevenueByMonth[4].Net != 0 {
		t.Errorf("đơn hoàn tiền tháng 11 không được tính: %+v", got.RevenueByMonth[4])
	}

	if len(got.TopLessons) != 1 {
		t.Fatalf("chỉ bài học của khoá mình: %+v", got.TopLessons)
	}
	tl := got.TopLessons[0]
	if tl.Title != "Bài giảng 1" || tl.Viewers != 2 || tl.Views != 4 || tl.Completed != 1 || tl.AvgWatchedPct != 70 {
		t.Errorf("bài học: %+v", tl)
	}
}

func TestTeacherOverviewAssignedTeacherSeesClassOfAnotherOwnersCourse(t *testing.T) {
	w, svc := newOverviewWorld(t)
	k := w.class(w.course(w.other, "Khoá người khác").ID, "Lớp được gán")
	w.create(&model.TeacherClass{TeacherID: w.teacher, ClassID: k.ID, Role: "assistant"})
	w.joinClass(w.user("s"), k.ID, overviewDay("2026-12-02"), "active")
	got, err := svc.Overview(context.Background(), w.teacher, 6)
	if err != nil {
		t.Fatal(err)
	}
	if got.Summary.ClassCount != 1 || got.Summary.TotalStudents != 1 {
		t.Fatalf("giảng viên được gán vào lớp phải thấy lớp đó: %+v", got.Summary)
	}
}

func TestClampTeacherOverviewMonths(t *testing.T) {
	for in, want := range map[int]int{-3: 6, 0: 6, 1: 1, 12: 12, 13: 12, 99: 12} {
		if got := ClampTeacherOverviewMonths(in); got != want {
			t.Errorf("months %d -> %d, muốn %d", in, got, want)
		}
	}
}

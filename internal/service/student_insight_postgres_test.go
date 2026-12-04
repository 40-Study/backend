package service

// Quản lý học viên của giảng viên, Postgres thật qua schema tạm: từng tín hiệu cảnh báo, ngưỡng 3 cấp, tự đóng, bỏ qua
// (không tạo lại cùng lần xuất hiện), job buổi vừa kết thúc, nhắc học kiểu Duolingo (nhịp, 1/ngày, phụ huynh một lần),
// phân quyền (404 ngoài phạm vi, không IDOR), danh sách kèm chỉ số/lọc/sắp xếp, hồ sơ học tập, chuỗi ngày học.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
	"gorm.io/datatypes"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type insightFx struct {
	*parentLinkFixture
	svc     *StudentInsightService
	teacher model.User
	other   model.User
	class   model.Class
	now     time.Time
}

// insightNow: 20:00 giờ VN ngày 04/12/2026 (trong khung gửi nhắc học).
var insightNow = time.Date(2026, 12, 4, 20, 0, 0, 0, vnZone)

func newInsightFx(t *testing.T) *insightFx {
	t.Helper()
	pf := newParentLinkFixture(t)
	f := &insightFx{parentLinkFixture: pf, now: insightNow}
	f.svc = NewStudentInsightService(pf.db, repository.NewClassRepository(pf.db), repository.NewCourseRepository(pf.db), nil, nil)
	f.svc.now = func() time.Time { return f.now }
	f.teacher = pf.user("t", "TEACHER")
	f.other = pf.user("o", "TEACHER")
	f.class = f.mkClass(f.teacher)
	return f
}

func (f *insightFx) mkClass(teacher model.User) model.Class {
	f.t.Helper()
	c := model.Class{Name: "Lớp " + uuid.NewString()[:6], Status: "active", CreatedBy: &teacher.ID}
	f.must(f.db.Create(&c).Error)
	f.must(f.db.Create(&model.TeacherClass{TeacherID: teacher.ID, ClassID: c.ID, Role: "primary"}).Error)
	return c
}

func (f *insightFx) must(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatal(err)
	}
}

// student tạo học viên đã vào lớp từ 60 ngày trước (không bị coi là mới vào lớp).
func (f *insightFx) student(c model.Class) model.User {
	f.t.Helper()
	u := f.user("s", "STUDENT")
	f.enroll(u, c, f.now.AddDate(0, 0, -60))
	return u
}

func (f *insightFx) enroll(u model.User, c model.Class, at time.Time) {
	f.t.Helper()
	f.must(f.db.Create(&model.StudentClass{StudentID: u.ID, ClassID: c.ID, Status: "active", EnrolledAt: at}).Error)
}

func (f *insightFx) linkParent(student model.User) model.User {
	f.t.Helper()
	p := f.user("p", "PARENT")
	f.must(f.db.Create(&model.ParentStudentRelation{ParentUserID: p.ID, StudentUserID: student.ID, Status: model.ParentStudentStatusActive,
		CanViewProgress: true}).Error)
	return p
}

// session tạo buổi học `daysAgo` ngày trước (08:00-09:30).
func (f *insightFx) session(c model.Class, daysAgo, number int) model.ClassSession {
	f.t.Helper()
	d := f.now.AddDate(0, 0, -daysAgo)
	s := model.ClassSession{ClassID: c.ID, SessionNumber: number, Date: time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC),
		StartTime: "08:00", EndTime: "09:30", Status: model.SessionCompleted}
	f.must(f.db.Create(&s).Error)
	return s
}

func (f *insightFx) attend(s model.ClassSession, u model.User, status model.AttendanceStatus) {
	f.t.Helper()
	f.must(f.db.Create(&model.SessionAttendance{SessionID: s.ID, StudentID: u.ID, Status: status}).Error)
}

func (f *insightFx) assignment(c model.Class, title string, deadline *time.Time) model.Assignment {
	f.t.Helper()
	a := model.Assignment{Title: title, Description: "d", Language: pq.StringArray{"python"}, IsPublished: true, ClassID: &c.ID,
		Type: "homework", EndTime: deadline}
	f.must(f.db.Create(&a).Error)
	return a
}

func (f *insightFx) submit(a model.Assignment, u model.User, score int, at time.Time) {
	f.t.Helper()
	sb := model.Submission{AssignmentID: a.ID, UserID: u.ID, Language: "python", Code: "print(1)", Verdict: model.VerdictAccepted, Score: score}
	sb.CreatedAt = at
	f.must(f.db.Create(&sb).Error)
}

// studyOn ghi một hoạt động học (nộp bài luyện tập không hạn) vào ngày cách hôm nay daysAgo ngày.
func (f *insightFx) studyOn(u model.User, daysAgo int) {
	f.t.Helper()
	var practice model.Assignment
	if err := f.db.Where("title = ? AND class_id = ?", "practice", f.class.ID).Take(&practice).Error; err != nil {
		practice = f.assignment(f.class, "practice", nil)
	}
	sb := model.Submission{AssignmentID: practice.ID, UserID: u.ID, Language: "python", Code: "x", Verdict: model.VerdictPending}
	sb.CreatedAt = f.now.AddDate(0, 0, -daysAgo).Add(-time.Hour)
	f.must(f.db.Create(&sb).Error)
}

func (f *insightFx) recompute() dto.StudentAlertRecomputeDTO {
	f.t.Helper()
	out, err := f.svc.RecomputeClassAlerts(context.Background(), f.teacher.ID, f.class.ID)
	f.must(err)
	return *out
}

func (f *insightFx) alerts(u model.User, signal string) []model.StudentAlert {
	f.t.Helper()
	var rows []model.StudentAlert
	f.must(f.db.Where("student_id = ? AND signal = ?", u.ID, signal).Order("created_at, id").Find(&rows).Error)
	return rows
}

func (f *insightFx) openAlert(u model.User, signal string) *model.StudentAlert {
	for _, a := range f.alerts(u, signal) {
		if a.Status == model.StudentAlertOpen {
			a := a
			return &a
		}
	}
	return nil
}

func TestStudentInsight_AbsentStreakOpenResolveReopen(t *testing.T) {
	f := newInsightFx(t)
	st := f.student(f.class)
	s1, s2, s3 := f.session(f.class, 10, 1), f.session(f.class, 7, 2), f.session(f.class, 3, 3)
	f.attend(s1, st, model.AttendancePresent)
	f.attend(s2, st, model.AttendanceAbsent)
	f.attend(s3, st, model.AttendanceAbsent)

	f.recompute()
	a := f.openAlert(st, model.StudentAlertSignalAbsentStreak)
	if a == nil || a.Reason == "" || a.OccurrenceKey != "absent:"+s2.Date.Format("2006-01-02")+":"+s2.ID.String() {
		t.Fatalf("vắng 2 buổi liên tiếp phải mở cảnh báo: %+v", a)
	}
	// Chạy lại không tạo thêm.
	f.recompute()
	if n := len(f.alerts(st, model.StudentAlertSignalAbsentStreak)); n != 1 {
		t.Fatalf("chạy lại tạo trùng: %d", n)
	}
	// 1 buổi có mặt: chưa tự đóng.
	s4 := f.session(f.class, 2, 4)
	f.attend(s4, st, model.AttendancePresent)
	f.recompute()
	if f.openAlert(st, model.StudentAlertSignalAbsentStreak) == nil {
		t.Fatal("1 buổi có mặt chưa đủ tự đóng")
	}
	// 2 buổi có mặt liên tiếp: tự đóng.
	s5 := f.session(f.class, 1, 5)
	f.attend(s5, st, model.AttendanceLate)
	f.recompute()
	rows := f.alerts(st, model.StudentAlertSignalAbsentStreak)
	if len(rows) != 1 || rows[0].Status != model.StudentAlertAutoResolved || rows[0].ResolutionReason == nil || *rows[0].ResolutionReason != alertResolutionRecovered {
		t.Fatalf("có mặt 2 buổi liên tiếp phải tự đóng: %+v", rows)
	}
	// Vắng tiếp 2 buổi: lần xuất hiện MỚI -> cảnh báo mới.
	f.attend(f.session(f.class, 0, 6), st, model.AttendanceAbsent)
	f.now = f.now.Add(time.Hour)
	f.attend(f.sessionAt(f.class, 7), st, model.AttendanceAbsent)
	f.recompute()
	if n := len(f.alerts(st, model.StudentAlertSignalAbsentStreak)); n != 2 || f.openAlert(st, model.StudentAlertSignalAbsentStreak) == nil {
		t.Fatalf("chuỗi vắng mới phải mở cảnh báo mới, có %d dòng", n)
	}
}

// sessionAt: buổi cùng ngày hôm nay nhưng muộn hơn (giờ bắt đầu 18:00).
func (f *insightFx) sessionAt(c model.Class, number int) model.ClassSession {
	f.t.Helper()
	d := f.now
	s := model.ClassSession{ClassID: c.ID, SessionNumber: number, Date: time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC),
		StartTime: "18:00", EndTime: "19:00", Status: model.SessionCompleted}
	f.must(f.db.Create(&s).Error)
	return s
}

func TestStudentInsight_DismissNotRecreatedForSameOccurrence(t *testing.T) {
	f := newInsightFx(t)
	st := f.student(f.class)
	f.attend(f.session(f.class, 5, 1), st, model.AttendanceAbsent)
	f.attend(f.session(f.class, 3, 2), st, model.AttendanceAbsent)
	f.recompute()
	a := f.openAlert(st, model.StudentAlertSignalAbsentStreak)
	if a == nil {
		t.Fatal("thiếu cảnh báo")
	}
	ctx := context.Background()
	// Giảng viên khác (không quản lý lớp) không bỏ qua được: 404.
	_, err := f.svc.DismissAlert(ctx, f.other.ID, a.ID, nil)
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	note := "  Đã gọi phụ huynh  "
	out, err := f.svc.DismissAlert(ctx, f.teacher.ID, a.ID, &note)
	if err != nil || out.Status != model.StudentAlertDismissed || out.DismissNote == nil || *out.DismissNote != "Đã gọi phụ huynh" || out.DismissedBy == nil {
		t.Fatalf("bỏ qua: %+v %v", out, err)
	}
	_, err = f.svc.DismissAlert(ctx, f.teacher.ID, a.ID, nil)
	wantKnown(t, err, 409, "STUDENT_ALERT_NOT_OPEN")
	// Cùng chuỗi vắng (thêm 1 buổi vắng nữa) -> không tạo lại.
	f.attend(f.session(f.class, 1, 3), st, model.AttendanceAbsent)
	f.recompute()
	if rows := f.alerts(st, model.StudentAlertSignalAbsentStreak); len(rows) != 1 || rows[0].Status != model.StudentAlertDismissed {
		t.Fatalf("cảnh báo đã bỏ qua bị tạo lại cho cùng lần xuất hiện: %+v", rows)
	}
	// Bỏ qua không cần ghi chú.
	f.attend(f.session(f.class, 30, 9), st, model.AttendancePresent)
	other := f.student(f.class)
	f.recompute()
	np := f.openAlert(other, model.StudentAlertSignalNoParent)
	if np == nil {
		t.Fatal("học viên chưa có phụ huynh phải có cảnh báo no_parent")
	}
	if _, err := f.svc.DismissAlert(ctx, f.teacher.ID, np.ID, nil); err != nil {
		t.Fatal(err)
	}
	// Tín hiệu theo đợt: còn bỏ qua chưa đạt lại thì ngày sau cũng không mở lại.
	f.now = f.now.AddDate(0, 0, 1)
	f.recompute()
	if f.openAlert(other, model.StudentAlertSignalNoParent) != nil {
		t.Fatal("no_parent đã bỏ qua không được mở lại khi chưa liên kết phụ huynh")
	}
	// Liên kết phụ huynh (đạt lại) rồi gỡ: đợt mới -> mở cảnh báo mới.
	f.linkParent(other)
	f.recompute()
	f.must(f.db.Model(&model.ParentStudentRelation{}).Where("student_user_id = ?", other.ID).Update("status", "revoked").Error)
	f.now = f.now.AddDate(0, 0, 1)
	f.recompute()
	if f.openAlert(other, model.StudentAlertSignalNoParent) == nil {
		t.Fatal("đợt không phụ huynh mới phải mở cảnh báo mới")
	}
}

func TestStudentInsight_MissedAssignmentsAndScoreDrop(t *testing.T) {
	f := newInsightFx(t)
	st := f.student(f.class)
	f.linkParent(st)
	day := func(n int) *time.Time { t := f.now.AddDate(0, 0, -n); return &t }
	// 6 bài đã chấm: 3 bài trước TB 80, 3 bài gần nhất TB 60 -> giảm 25%.
	for i, sc := range []int{80, 80, 80, 60, 60, 60} {
		a := f.assignment(f.class, "Bài "+string(rune('A'+i)), day(30-i))
		f.submit(a, st, sc, f.now.AddDate(0, 0, -31+i))
	}
	// 2 bài gần nhất hết hạn không nộp.
	m1 := f.assignment(f.class, "Bỏ lỡ 1", day(5))
	f.assignment(f.class, "Bỏ lỡ 2", day(2))
	// Bài hết hạn trước khi vào lớp không tính: học viên vào lớp 3 ngày trước chỉ có "Bỏ lỡ 2" (hạn 2 ngày trước).
	late := f.user("late", "STUDENT")
	f.enroll(late, f.class, f.now.AddDate(0, 0, -3))
	f.linkParent(late)
	f.recompute()
	if a := f.openAlert(late, model.StudentAlertSignalMissedAssignments); a != nil {
		t.Fatalf("bài hết hạn trước ngày vào lớp không được tính: %+v", a)
	}
	f.assignment(f.class, "Bỏ lỡ 3", day(1))
	f.recompute()
	if a := f.openAlert(late, model.StudentAlertSignalMissedAssignments); a == nil || !strings.Contains(a.Reason, "Không nộp 2 bài") {
		t.Fatalf("2 bài hết hạn sau ngày vào lớp không nộp phải cảnh báo: %+v", a)
	}
	missed := f.openAlert(st, model.StudentAlertSignalMissedAssignments)
	if missed == nil || missed.OccurrenceKey != "missed:"+m1.ID.String() {
		t.Fatalf("không nộp 2 bài liên tiếp: %+v", missed)
	}
	drop := f.openAlert(st, model.StudentAlertSignalScoreDrop)
	if drop == nil {
		t.Fatal("điểm giảm 25% phải cảnh báo")
	}
	// Nộp muộn các bài bỏ lỡ với điểm cao -> nộp các bài gần nhất liên tiếp (tự đóng) + TB 3 bài gần nhất = 95 >= 80.
	var latest []model.Assignment
	f.must(f.db.Where("title IN ?", []string{"Bỏ lỡ 1", "Bỏ lỡ 2", "Bỏ lỡ 3"}).Find(&latest).Error)
	for _, a := range latest {
		f.submit(a, st, 95, f.now)
	}
	f.recompute()
	if f.openAlert(st, model.StudentAlertSignalMissedAssignments) != nil || f.openAlert(st, model.StudentAlertSignalScoreDrop) != nil {
		t.Fatal("nộp lại 2 bài + điểm về mức trước phải tự đóng cả hai")
	}
}

func TestStudentInsight_InactiveAIAndThresholdPrecedence(t *testing.T) {
	f := newInsightFx(t)
	ctx := context.Background()
	st := f.student(f.class)
	f.linkParent(st)
	f.studyOn(st, 8)
	ev := model.SessionEvaluation{StudentID: st.ID, SourceType: "live", SourceSessionID: uuid.New(), ClassID: &f.class.ID, SessionTitle: "Buổi 3",
		SessionStartedAt: f.now.Add(-48 * time.Hour), SessionEndedAt: f.now.Add(-47 * time.Hour), OverallScore: 40,
		PerformanceBand: model.PerformanceBandNeedsAttention, RiskLevel: "high", MetricsJSON: datatypes.JSON("{}"),
		TimelineJSON: datatypes.JSON("[]"), AIAnalysisJSON: datatypes.JSON("{}")}
	f.must(f.db.Create(&ev).Error)
	f.recompute()
	in := f.openAlert(st, model.StudentAlertSignalInactive)
	if in == nil || f.openAlert(st, model.StudentAlertSignalAINeedsAttention) == nil {
		t.Fatalf("nghỉ 8 ngày + AI needs_attention phải cảnh báo: %+v", in)
	}
	// Mức học viên: 2 tín hiệu mở -> high.
	list, err := f.svc.ListAlerts(ctx, f.teacher.ID, StudentAlertFilter{})
	if err != nil || list.Total != 2 || list.Items[0].StudentAlertLevel != "high" || list.ByLevel["high"] != 2 || len(list.Items[0].Parents) != 1 {
		t.Fatalf("danh sách cần chú ý: %+v %v", list, err)
	}
	// Ngưỡng: giảng viên đặt 10 ngày (cấp giảng viên). Nghỉ 8 ngày đúng theo ngưỡng cũ (7) nhưng không đạt ngưỡng mới, chưa
	// học lại -> đóng với threshold_changed (không chặn lần sau).
	ten := 10
	if _, err := f.svc.PutTeacherThresholds(ctx, f.teacher.ID, dto.AlertThresholdValuesDTO{InactiveDays: &ten}); err != nil {
		t.Fatal(err)
	}
	// Cấp lớp tắt AI; cấp học viên bật lại -> học viên vẫn có cảnh báo AI.
	off, on := false, true
	cls, err := f.svc.PutClassThresholds(ctx, f.teacher.ID, f.class.ID, dto.AlertThresholdValuesDTO{AINeedsAttentionEnabled: &off})
	if err != nil || cls.Effective.AINeedsAttentionEnabled || cls.Sources["ai_needs_attention_enabled"] != "class" || cls.Effective.InactiveDays != 10 ||
		cls.Sources["inactive_days"] != "teacher" || cls.Inherited.InactiveDays != 10 {
		t.Fatalf("cấp lớp: %+v %v", cls, err)
	}
	stu, err := f.svc.PutStudentThresholds(ctx, f.teacher.ID, f.class.ID, st.ID, dto.AlertThresholdValuesDTO{AINeedsAttentionEnabled: &on})
	if err != nil || !stu.Effective.AINeedsAttentionEnabled || stu.Sources["ai_needs_attention_enabled"] != "student" {
		t.Fatalf("cấp học viên: %+v %v", stu, err)
	}
	f.recompute()
	if f.openAlert(st, model.StudentAlertSignalAINeedsAttention) == nil {
		t.Fatal("cấp học viên thắng cấp lớp")
	}
	inRows := f.alerts(st, model.StudentAlertSignalInactive)
	if len(inRows) != 1 || inRows[0].Status != model.StudentAlertAutoResolved || *inRows[0].ResolutionReason != alertResolutionThreshold {
		t.Fatalf("đổi ngưỡng phải đóng với threshold_changed: %+v", inRows)
	}
	// Xoá ghi đè học viên -> lớp tắt AI -> cảnh báo AI đóng với signal_disabled.
	if _, err := f.svc.DeleteStudentThresholds(ctx, f.teacher.ID, f.class.ID, st.ID); err != nil {
		t.Fatal(err)
	}
	f.recompute()
	rows := f.alerts(st, model.StudentAlertSignalAINeedsAttention)
	if len(rows) != 1 || rows[0].Status != model.StudentAlertAutoResolved || *rows[0].ResolutionReason != alertResolutionDisabled {
		t.Fatalf("tắt tín hiệu phải đóng cảnh báo: %+v", rows)
	}
	// Bật lại ở cấp lớp -> cùng bản đánh giá (cùng occurrence) mở lại cảnh báo: chỉ cảnh báo ĐÃ BỎ QUA mới chặn.
	if _, err := f.svc.PutClassThresholds(ctx, f.teacher.ID, f.class.ID, dto.AlertThresholdValuesDTO{AINeedsAttentionEnabled: &on}); err != nil {
		t.Fatal(err)
	}
	f.recompute()
	if a := f.openAlert(st, model.StudentAlertSignalAINeedsAttention); a == nil || a.OccurrenceKey != "ai:"+ev.ID.String() {
		t.Fatalf("tắt rồi bật lại tín hiệu phải mở lại cảnh báo: %+v", f.alerts(st, model.StudentAlertSignalAINeedsAttention))
	}
	// Nghỉ tiếp tới 10 ngày (đạt ngưỡng mới) -> cùng đợt nghỉ mở lại cảnh báo (threshold_changed không chặn).
	f.now = f.now.AddDate(0, 0, 2)
	f.recompute()
	if a := f.openAlert(st, model.StudentAlertSignalInactive); a == nil || a.OccurrenceKey != inRows[0].OccurrenceKey[:len("inactive:2006-01-02")] {
		t.Fatalf("đạt ngưỡng mới phải mở lại cảnh báo không học: %+v", f.alerts(st, model.StudentAlertSignalInactive))
	}
	// Học lại hôm qua + hôm nay (chuỗi 2) -> cảnh báo không học tự đóng.
	f.studyOn(st, 1)
	f.studyOn(st, 0)
	f.recompute()
	if f.openAlert(st, model.StudentAlertSignalInactive) != nil {
		t.Fatal("học lại 2 ngày phải đóng cảnh báo không học")
	}
	// Validate + quyền.
	bad := 0
	_, err = f.svc.PutClassThresholds(ctx, f.teacher.ID, f.class.ID, dto.AlertThresholdValuesDTO{MissedConsecutive: &bad})
	wantKnown(t, err, 400, InvalidAlertThresholdCode)
	_, err = f.svc.GetClassThresholds(ctx, f.other.ID, f.class.ID)
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	_, err = f.svc.PutStudentThresholds(ctx, f.teacher.ID, f.class.ID, f.other.ID, dto.AlertThresholdValuesDTO{})
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	_, err = f.svc.GetStudentThresholds(ctx, st.ID, f.class.ID, st.ID)
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	// Không quản lý lớp: PUT/DELETE cấp lớp và cấp học viên đều 404.
	_, err = f.svc.PutClassThresholds(ctx, f.other.ID, f.class.ID, dto.AlertThresholdValuesDTO{InactiveDays: &ten})
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	_, err = f.svc.DeleteClassThresholds(ctx, f.other.ID, f.class.ID)
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	_, err = f.svc.PutStudentThresholds(ctx, f.other.ID, f.class.ID, st.ID, dto.AlertThresholdValuesDTO{InactiveDays: &ten})
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	_, err = f.svc.DeleteStudentThresholds(ctx, f.other.ID, f.class.ID, st.ID)
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	if c, _ := f.svc.GetClassThresholds(ctx, f.teacher.ID, f.class.ID); c.Effective.InactiveDays != 10 || !c.Effective.AINeedsAttentionEnabled {
		t.Fatalf("người ngoài không được đổi ngưỡng lớp: %+v", c.Effective)
	}
	// Ngưỡng cấp giảng viên cần năng lực giảng viên: không vai TEACHER, không quản lý lớp nào -> 403.
	nobody := f.user("nb")
	_, err = f.svc.PutTeacherThresholds(ctx, nobody.ID, dto.AlertThresholdValuesDTO{InactiveDays: &ten})
	wantKnown(t, err, 403, "NOT_TEACHER")
	f.must(f.db.Model(&model.Class{}).Where("id = ?", f.class.ID).Update("status", "archived").Error)
	_, err = f.svc.PutClassThresholds(ctx, f.teacher.ID, f.class.ID, dto.AlertThresholdValuesDTO{})
	wantKnown(t, err, 409, "CLASS_ARCHIVED")
	// Ngưỡng của giảng viên khác không ảnh hưởng lớp (chỉ giảng viên chính).
	three := 3
	if _, err := f.svc.PutTeacherThresholds(ctx, f.other.ID, dto.AlertThresholdValuesDTO{AbsentConsecutive: &three}); err != nil {
		t.Fatal(err)
	}
	mine, _ := f.svc.GetTeacherThresholds(ctx, f.teacher.ID)
	if mine.Effective.AbsentConsecutive != 2 || mine.Effective.InactiveDays != 10 {
		t.Fatalf("ngưỡng giảng viên: %+v", mine.Effective)
	}
}

func TestStudentInsight_LeftClassClosesAlertsAndHidden(t *testing.T) {
	f := newInsightFx(t)
	st := f.student(f.class)
	f.recompute()
	if f.openAlert(st, model.StudentAlertSignalNoParent) == nil {
		t.Fatal("thiếu cảnh báo no_parent")
	}
	f.must(f.db.Model(&model.StudentClass{}).Where("student_id = ?", st.ID).Update("status", "dropped").Error)
	f.recompute()
	rows := f.alerts(st, model.StudentAlertSignalNoParent)
	if len(rows) != 1 || rows[0].Status != model.StudentAlertAutoResolved || *rows[0].ResolutionReason != alertResolutionLeft {
		t.Fatalf("rời lớp phải đóng cảnh báo: %+v", rows)
	}
	// Vào lại lớp cùng ngày (cùng occurrence no_parent:<hôm nay>) -> cảnh báo mới được mở.
	f.must(f.db.Model(&model.StudentClass{}).Where("student_id = ?", st.ID).Update("status", "active").Error)
	f.recompute()
	if n := len(f.alerts(st, model.StudentAlertSignalNoParent)); n != 2 || f.openAlert(st, model.StudentAlertSignalNoParent) == nil {
		t.Fatalf("rời rồi vào lại lớp phải mở lại cảnh báo, có %d dòng", n)
	}
}

func TestStudentInsight_RecentSessionJobAndDailySweep(t *testing.T) {
	f := newInsightFx(t)
	st := f.student(f.class)
	f.linkParent(st)
	f.attend(f.session(f.class, 5, 1), st, model.AttendanceAbsent)
	// Buổi hôm nay 18:00-19:00 vừa kết thúc lúc 19:00; job chạy 19:10.
	f.now = time.Date(2026, 12, 4, 19, 10, 0, 0, vnZone)
	f.attend(f.sessionAt(f.class, 2), st, model.AttendanceAbsent)
	other := f.mkClass(f.other) // lớp không có buổi gần đây
	st2 := f.student(other)
	res, err := f.svc.RunRecentSessionAlerts(context.Background(), f.now)
	if err != nil || res.Classes < 1 || f.openAlert(st, model.StudentAlertSignalAbsentStreak) == nil {
		t.Fatalf("job buổi vừa kết thúc: %+v %v", res, err)
	}
	if f.openAlert(st2, model.StudentAlertSignalNoParent) != nil {
		t.Fatal("lớp không có buổi gần đây không được tính ở job này")
	}
	// Quét hằng ngày tính mọi lớp active; lớp lưu trữ bỏ qua.
	arch := f.mkClass(f.teacher)
	f.must(f.db.Model(&model.Class{}).Where("id = ?", arch.ID).Update("status", "archived").Error)
	st3 := f.student(arch)
	daily, err := f.svc.RunAlertSweep(context.Background(), f.now)
	if err != nil || daily.Errors != 0 || f.openAlert(st2, model.StudentAlertSignalNoParent) == nil || f.openAlert(st3, model.StudentAlertSignalNoParent) != nil {
		t.Fatalf("quét hằng ngày: %+v %v", daily, err)
	}
}

type insightWindowLocker struct{ held map[string]bool }

func (l *insightWindowLocker) TryLock(_ context.Context, key string, _ time.Duration) (func(), bool, error) {
	if l.held[key] {
		return nil, false, nil
	}
	l.held[key] = true
	return func() { delete(l.held, key) }, true, nil
}

func TestStudentInsight_DailySweepLockReleasedOnFailure(t *testing.T) {
	f := newInsightFx(t)
	st := f.student(f.class)
	locker := &insightWindowLocker{held: map[string]bool{}}
	f.svc.SetSweepLocker(locker)
	// Lượt bị huỷ giữa chừng: trả lỗi, nhả khoá chạy, KHÔNG đặt dấu đã xong -> retry chạy được ngay.
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.svc.RunAlertSweep(cancelled, f.now); err == nil {
		t.Fatal("lượt bị huỷ phải trả lỗi để asynq retry")
	}
	if len(locker.held) != 0 {
		t.Fatalf("lượt lỗi phải nhả mọi khoá: %v", locker.held)
	}
	r, err := f.svc.RunAlertSweep(context.Background(), f.now)
	if err != nil || r.Skipped || f.openAlert(st, model.StudentAlertSignalNoParent) == nil {
		t.Fatalf("retry phải chạy: %+v %v", r, err)
	}
	// Đã xong trong ngày: task trùng (instance khác) bỏ qua; khoá chạy đã nhả, chỉ còn dấu đã xong.
	if r, err := f.svc.RunAlertSweep(context.Background(), f.now.Add(time.Hour)); err != nil || !r.Skipped {
		t.Fatalf("đã quét xong hôm nay phải bỏ qua: %+v %v", r, err)
	}
	if len(locker.held) != 1 || !locker.held["lock:student-alert-sweep:done:"+learningDayOf(f.now)] {
		t.Fatalf("chỉ giữ dấu đã xong: %v", locker.held)
	}
}

func TestStudentInsight_DismissAndRecomputeGuards(t *testing.T) {
	f := newInsightFx(t)
	ctx := context.Background()
	st, gone := f.student(f.class), f.student(f.class)
	f.recompute()
	a, g := f.openAlert(st, model.StudentAlertSignalNoParent), f.openAlert(gone, model.StudentAlertSignalNoParent)
	if a == nil || g == nil {
		t.Fatal("thiếu cảnh báo no_parent")
	}
	// Học viên đã rời lớp (job chưa kịp đóng): bỏ qua -> 404 như danh sách không hiện.
	f.must(f.db.Model(&model.StudentClass{}).Where("student_id = ?", gone.ID).Update("status", "dropped").Error)
	_, err := f.svc.DismissAlert(ctx, f.teacher.ID, g.ID, nil)
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	_, err = f.svc.DismissAlert(ctx, f.teacher.ID, uuid.New(), nil)
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	// Lớp lưu trữ: bỏ qua và tính lại đều 409 CLASS_ARCHIVED (người ngoài vẫn 404).
	f.must(f.db.Model(&model.Class{}).Where("id = ?", f.class.ID).Update("status", "archived").Error)
	_, err = f.svc.DismissAlert(ctx, f.teacher.ID, a.ID, nil)
	wantKnown(t, err, 409, "CLASS_ARCHIVED")
	_, err = f.svc.DismissAlert(ctx, f.other.ID, a.ID, nil)
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	_, err = f.svc.RecomputeClassAlerts(ctx, f.teacher.ID, f.class.ID)
	wantKnown(t, err, 409, "CLASS_ARCHIVED")
	f.must(f.db.Model(&model.Class{}).Where("id = ?", f.class.ID).Update("status", "active").Error)
	// Tính lại tay: mỗi lớp 1 lần/phút.
	f.svc.SetSweepLocker(&insightWindowLocker{held: map[string]bool{}})
	if _, err := f.svc.RecomputeClassAlerts(ctx, f.teacher.ID, f.class.ID); err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.RecomputeClassAlerts(ctx, f.teacher.ID, f.class.ID)
	wantKnown(t, err, 429, "ERR_RATE_LIMITED")
	_, err = f.svc.RecomputeClassAlerts(ctx, f.other.ID, f.class.ID)
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	// Lượt quét không đổi gì thì không ghi lại cảnh báo (updated_at giữ nguyên).
	var before, after model.StudentAlert
	f.must(f.db.Take(&before, "id = ?", a.ID).Error)
	f.svc.SetSweepLocker(nil)
	out := f.recompute()
	f.must(f.db.Take(&after, "id = ?", a.ID).Error)
	if out.Updated != 0 || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatalf("không đổi gì thì không UPDATE: %+v %v %v", out, before.UpdatedAt, after.UpdatedAt)
	}
}

// Lớp của đối tác hết hạn phí sàn: người quản lý nhận 403, người ngoài vẫn 404 (không dò được lớp bị khoá).
func TestStudentInsight_AuthzBeforePlatformFeeLock(t *testing.T) {
	f := newInsightFx(t)
	st := f.student(f.class)
	ctx := WithPartnerGate(context.Background(), lockedClassGate{class: f.class.ID})
	_, err := f.svc.GetClassThresholds(ctx, f.other.ID, f.class.ID)
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	_, err = f.svc.GetClassThresholds(ctx, f.teacher.ID, f.class.ID)
	wantKnown(t, err, 403, "PLATFORM_FEE_EXPIRED")
	if l, err := f.svc.ListStudents(ctx, f.teacher.ID, StudentInsightFilter{}); err != nil || l.Total != 0 {
		t.Fatalf("lớp bị khoá không hiện trong danh sách: %+v %v", l, err)
	}
	_ = st
}

func (f *insightFx) notices(userID uuid.UUID, typ string) []model.Notification {
	f.t.Helper()
	var rows []model.Notification
	f.must(f.db.Where("user_id = ? AND notification_type = ?", userID, typ).Order("created_at").Find(&rows).Error)
	return rows
}

func TestStudentInsight_InactivityReminderCadence(t *testing.T) {
	f := newInsightFx(t)
	ctx := context.Background()
	st := f.student(f.class)
	parent := f.linkParent(st)
	muted := f.student(f.class)
	f.must(f.db.Create(&model.NotificationSettings{UserID: muted.ID, PushStreakReminders: false}).Error)
	f.must(f.db.Model(&model.NotificationSettings{}).Where("user_id = ?", muted.ID).Update("push_streak_reminders", false).Error)
	base := time.Date(2026, 12, 4, 20, 0, 0, 0, vnZone)
	// Học viên vào lớp 7 ngày trước, chưa học lần nào: phụ huynh nhận câu "kể từ khi vào lớp".
	fresh := f.user("fr", "STUDENT")
	f.enroll(fresh, f.class, base.AddDate(0, 0, -7))
	freshParent := f.linkParent(fresh)
	// Học 3 ngày liền tới 03/12.
	for i := 1; i <= 3; i++ {
		f.studyOn(st, i)
		f.studyOn(muted, i)
	}
	run := func(at time.Time) InactivityReminderResult {
		f.now = at
		res, err := f.svc.RunInactivityReminders(ctx, at)
		f.must(err)
		return res
	}
	// Trước 18:00 không gửi.
	if r := run(time.Date(2026, 12, 4, 10, 0, 0, 0, vnZone)); !r.Skipped || len(f.notices(st.ID, "streak")) != 0 {
		t.Fatalf("ngoài khung giờ: %+v", r)
	}
	// Ngày 1 (04/12): nhắc nhẹ "chuỗi 3 ngày sắp mất".
	run(base)
	got := f.notices(st.ID, "streak")
	if len(got) != 1 || got[0].Title != "Chuỗi 3 ngày học sắp mất!" {
		t.Fatalf("ngày 1: %+v", got)
	}
	// Chạy lại cùng ngày (giờ sau): không thêm (1/ngày).
	run(base.Add(2 * time.Hour))
	if n := len(f.notices(st.ID, "streak")); n != 1 {
		t.Fatalf("tối đa 1 nhắc/ngày, có %d", n)
	}
	// Ngày 2, 3 (mạnh), ..., 7: báo phụ huynh một lần.
	var kinds []string
	for d := 1; d <= 7; d++ {
		run(base.AddDate(0, 0, d))
	}
	var ledger []model.LearningInactivityNotice
	f.must(f.db.Where("student_id = ? AND recipient_id = ?", st.ID, st.ID).Order("sent_at").Find(&ledger).Error)
	for _, l := range ledger {
		kinds = append(kinds, l.Kind)
	}
	want := []string{"student_gentle", "student_gentle", "student_strong", "student_strong", "student_strong", "student_strong", "student_strong", "student_strong"}
	if len(kinds) != len(want) {
		t.Fatalf("nhịp nhắc: %v", kinds)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("nhịp nhắc: %v", kinds)
		}
	}
	pn := f.notices(parent.ID, model.NotificationTypeChildInactive)
	if len(pn) != 1 || pn[0].ReferenceID == nil || *pn[0].ReferenceID != st.ID {
		t.Fatalf("phụ huynh nhận đúng 1 thông báo ngày 7: %+v", pn)
	}
	// Ngày 8, 9: không báo phụ huynh lần nữa (cùng đợt nghỉ).
	run(base.AddDate(0, 0, 8))
	run(base.AddDate(0, 0, 9))
	if n := len(f.notices(parent.ID, model.NotificationTypeChildInactive)); n != 1 {
		t.Fatalf("phụ huynh chỉ một lần mỗi đợt, có %d", n)
	}
	// Tắt push_streak_reminders: vẫn lưu thông báo (hộp thư), chỉ không đẩy realtime (quy ước notification_push_preferences).
	if n := len(f.notices(muted.ID, "streak")); n == 0 {
		t.Fatal("học viên tắt nhắc chuỗi vẫn phải có bản ghi thông báo")
	}
	fn := f.notices(freshParent.ID, model.NotificationTypeChildInactive)
	if len(fn) != 1 || !strings.Contains(fn[0].Content, "chưa có hoạt động học kể từ khi vào lớp ngày") {
		t.Fatalf("phụ huynh của học viên chưa học lần nào: %+v", fn)
	}
	// Khoá phân tán: instance thứ hai cùng khung giờ bỏ qua.
	f.svc.SetSweepLocker(&insightWindowLocker{held: map[string]bool{}})
	at := base.AddDate(0, 0, 10)
	if r := run(at); r.Skipped {
		t.Fatal("instance đầu phải chạy")
	}
	if r := run(at); !r.Skipped {
		t.Fatal("instance thứ hai cùng khung giờ phải bỏ qua")
	}
}

func TestStudentInsight_ListMetricsFiltersSortAuthz(t *testing.T) {
	f := newInsightFx(t)
	ctx := context.Background()
	good, weak := f.student(f.class), f.student(f.class)
	f.linkParent(good)
	// good: có mặt 2/2, nộp 2/2 điểm 90; weak: có mặt 1/3 (1 có phép), nộp 1/2 điểm 50.
	s1, s2, s3 := f.session(f.class, 9, 1), f.session(f.class, 6, 2), f.session(f.class, 3, 3)
	f.attend(s1, good, model.AttendancePresent)
	f.attend(s2, good, model.AttendanceLate)
	f.attend(s1, weak, model.AttendancePresent)
	f.attend(s2, weak, model.AttendanceAbsent)
	f.attend(s3, weak, model.AttendanceExcused)
	d1, d2 := f.now.AddDate(0, 0, -8), f.now.AddDate(0, 0, -4)
	a1, a2 := f.assignment(f.class, "B1", &d1), f.assignment(f.class, "B2", &d2)
	f.submit(a1, good, 90, d1.Add(-time.Hour))
	f.submit(a2, good, 90, d2.Add(-time.Hour))
	f.submit(a1, weak, 50, d1.Add(-time.Hour))
	f.recompute()

	list, err := f.svc.ListStudents(ctx, f.teacher.ID, StudentInsightFilter{Sort: "attendance_rate", Order: "desc"})
	if err != nil || list.Total != 2 {
		t.Fatalf("%+v %v", list, err)
	}
	top, bottom := list.Items[0], list.Items[1]
	if top.Student.ID != good.ID || *top.Metrics.AttendanceRate != 100 || *top.Metrics.SubmissionRate != 100 || *top.Metrics.AvgScore != 90 || !top.HasParent {
		t.Fatalf("good: %+v", top)
	}
	if *bottom.Metrics.AttendanceRate != 50 || bottom.Metrics.Excused != 1 || *bottom.Metrics.SubmissionRate != 50 || *bottom.Metrics.AvgScore != 50 ||
		bottom.AlertLevel == "none" || bottom.OpenAlerts == 0 {
		t.Fatalf("weak: %+v", bottom)
	}
	// Lọc theo mức: weak có no_parent + inactive (học lần cuối 8 ngày trước) -> 2 tín hiệu -> high; good không có cảnh báo.
	high, _ := f.svc.ListStudents(ctx, f.teacher.ID, StudentInsightFilter{AlertLevel: "high"})
	med, _ := f.svc.ListStudents(ctx, f.teacher.ID, StudentInsightFilter{AlertLevel: "medium"})
	none, _ := f.svc.ListStudents(ctx, f.teacher.ID, StudentInsightFilter{AlertLevel: "none"})
	if high.Total != 1 || high.Items[0].Student.ID != weak.ID || high.Items[0].AlertLevel != "high" || med.Total != 0 ||
		none.Total != 1 || none.Items[0].Student.ID != good.ID {
		t.Fatalf("lọc mức: %+v / %+v / %+v", high, med, none)
	}
	bySignal, _ := f.svc.ListStudents(ctx, f.teacher.ID, StudentInsightFilter{Signal: model.StudentAlertSignalNoParent})
	if bySignal.Total != 1 {
		t.Fatalf("lọc tín hiệu: %+v", bySignal)
	}
	// Tìm theo tên không dấu (user_name).
	q, err := f.svc.ListStudents(ctx, f.teacher.ID, StudentInsightFilter{Query: weak.UserName})
	if err != nil || q.Total != 1 || q.Items[0].Student.ID != weak.ID {
		t.Fatalf("tìm tên: %+v %v", q, err)
	}
	// Sắp xếp theo ngày học gần nhất dùng đúng giá trị hiển thị: good học gần nhất 4 ngày trước, weak 8 ngày trước.
	byLast, err := f.svc.ListStudents(ctx, f.teacher.ID, StudentInsightFilter{Sort: "last_active", Order: "desc"})
	if err != nil || byLast.Items[0].Student.ID != good.ID || *byLast.Items[0].InactiveDays != 4 || *byLast.Items[1].InactiveDays != 8 {
		t.Fatalf("sắp theo last_active: %+v %v", byLast, err)
	}
	asc, _ := f.svc.ListStudents(ctx, f.teacher.ID, StudentInsightFilter{Sort: "last_active", Order: "asc"})
	if asc.Items[0].Student.ID != weak.ID {
		t.Fatalf("last_active asc: %+v", asc)
	}
	// Trang vượt quá cuối vẫn trả tổng đúng.
	beyond, err := f.svc.ListStudents(ctx, f.teacher.ID, StudentInsightFilter{PageSize: 1, Page: 5})
	if err != nil || beyond.Total != 2 || len(beyond.Items) != 0 {
		t.Fatalf("trang vượt quá cuối: %+v %v", beyond, err)
	}
	// Sai tham số.
	_, err = f.svc.ListStudents(ctx, f.teacher.ID, StudentInsightFilter{Sort: "password"})
	wantKnown(t, err, 400, InvalidInsightFilterCode)
	// Lọc khoá học không khớp -> rỗng; phân trang.
	page, _ := f.svc.ListStudents(ctx, f.teacher.ID, StudentInsightFilter{Sort: "name", PageSize: 1, Page: 2})
	if page.Total != 2 || len(page.Items) != 1 {
		t.Fatalf("phân trang: %+v", page)
	}
	cid := uuid.New()
	empty, _ := f.svc.ListStudents(ctx, f.teacher.ID, StudentInsightFilter{CourseID: &cid})
	if empty.Total != 0 {
		t.Fatal("lọc khoá học")
	}
	// Giảng viên khác: không thấy ai; lọc lớp người khác -> 404.
	o, err := f.svc.ListStudents(ctx, f.other.ID, StudentInsightFilter{})
	if err != nil || o.Total != 0 {
		t.Fatalf("giảng viên khác: %+v %v", o, err)
	}
	_, err = f.svc.ListStudents(ctx, f.other.ID, StudentInsightFilter{ClassID: &f.class.ID})
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	_, err = f.svc.ListAlerts(ctx, f.other.ID, StudentAlertFilter{ClassID: &f.class.ID})
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	// Học viên gọi API giảng viên: không thấy ai.
	if s, err := f.svc.ListStudents(ctx, weak.ID, StudentInsightFilter{}); err != nil || s.Total != 0 {
		t.Fatalf("học viên: %+v %v", s, err)
	}
}

func TestStudentInsight_ProfileTabsAndIDOR(t *testing.T) {
	f := newInsightFx(t)
	ctx := context.Background()
	st := f.student(f.class)
	f.linkParent(st)
	s1 := f.session(f.class, 3, 1)
	f.attend(s1, st, model.AttendanceAbsent)
	f.must(f.db.Create(&model.AbsenceRequest{StudentUserID: st.ID, SessionID: s1.ID, Reason: "ốm", RequesterRole: model.AbsenceRequesterStudent,
		RequesterUserID: &st.ID, Status: model.AbsenceRequestRejected}).Error)
	d := f.now.AddDate(0, 0, -2)
	a := f.assignment(f.class, "B1", &d)
	f.submit(a, st, 70, d.Add(-time.Hour))
	future := f.now.AddDate(0, 0, 3)
	f.assignment(f.class, "B2", &future)
	f.must(f.db.Create(&model.Grade{StudentID: st.ID, ClassID: f.class.ID, GradeType: model.GradeMidterm, Title: "Giữa kỳ",
		Score: decimalOf(8), MaxScore: decimalOf(10), Weight: decimalOf(0.3), GradedBy: f.teacher.ID}).Error)
	course := f.courseWithEnrollment(f.teacher, st)
	f.must(f.db.Model(&model.Class{}).Where("id = ?", f.class.ID).Update("course_id", course.ID).Error)
	f.studyOn(st, 0)
	f.studyOn(st, 1)

	ov, err := f.svc.GetStudentProfile(ctx, f.teacher.ID, st.ID, nil)
	if err != nil || len(ov.Classes) != 1 || !ov.HasParent || ov.Streak.CurrentStreak != 3 || !ov.Streak.ActiveToday {
		t.Fatalf("tổng quan: %+v %v", ov, err)
	}
	as, err := f.svc.GetStudentAssignments(ctx, f.teacher.ID, st.ID, nil, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	status := map[string]string{}
	for _, it := range as.Items {
		status[it.Title] = it.Status
	}
	if status["B1"] != "submitted" || status["B2"] != "pending" {
		t.Fatalf("tab bài tập: %+v", status)
	}
	att, err := f.svc.GetStudentAttendance(ctx, f.teacher.ID, st.ID, nil, 1, 20)
	if err != nil || att.Total != 1 || att.Items[0].Attendance != "absent" || len(att.Items[0].AbsenceRequests) != 1 || att.Summary.Absent != 1 {
		t.Fatalf("tab điểm danh: %+v %v", att, err)
	}
	gr, err := f.svc.GetStudentGrades(ctx, f.teacher.ID, st.ID, &f.class.ID)
	if err != nil || len(gr.Classes) != 1 || len(gr.Classes[0].Grades) != 1 || gr.Classes[0].Grades[0].Score != 8 {
		t.Fatalf("tab điểm: %+v %v", gr, err)
	}
	pr, err := f.svc.GetStudentProgress(ctx, f.teacher.ID, st.ID, nil)
	if err != nil || len(pr.Courses) != 1 || pr.Courses[0].CourseID != course.ID {
		t.Fatalf("tab tiến độ: %+v %v", pr, err)
	}
	evs, err := f.svc.GetStudentEvaluations(ctx, f.teacher.ID, st.ID, nil, 1, 20)
	if err != nil || evs.Total != 0 {
		t.Fatalf("tab AI: %+v %v", evs, err)
	}
	// IDOR: giảng viên khác, học viên không thuộc lớp, class_id lớp khác.
	_, err = f.svc.GetStudentProfile(ctx, f.other.ID, st.ID, nil)
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	stranger := f.user("x", "STUDENT")
	_, err = f.svc.GetStudentGrades(ctx, f.teacher.ID, stranger.ID, nil)
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	otherClass := f.mkClass(f.other)
	f.enroll(st, otherClass, f.now)
	_, err = f.svc.GetStudentAttendance(ctx, f.teacher.ID, st.ID, &otherClass.ID, 1, 20)
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	// Giảng viên khác chỉ thấy lớp của mình (không lộ dữ liệu lớp f.class).
	mine, err := f.svc.GetStudentProfile(ctx, f.other.ID, st.ID, nil)
	if err != nil || len(mine.Classes) != 1 || mine.Classes[0].Class.ID != otherClass.ID {
		t.Fatalf("chỉ lớp trong phạm vi: %+v %v", mine, err)
	}
}

type fakeOrgAuthz struct{ orgAdmin map[uuid.UUID]uuid.UUID }

func (a fakeOrgAuthz) IsSystemAdmin(context.Context, uuid.UUID) (bool, error) { return false, nil }
func (a fakeOrgAuthz) HasAnyOrgRolePermission(_ context.Context, userID, orgID uuid.UUID, _ ...string) (bool, error) {
	return a.orgAdmin[userID] == orgID, nil
}

func TestStudentInsight_OrgManagerSeesOrgClasses(t *testing.T) {
	f := newInsightFx(t)
	owner := f.user("own") // không có vai TEACHER: năng lực giảng viên đến từ việc quản lý lớp của tổ chức
	org := model.Organization{Name: "Org " + uuid.NewString()[:8]}
	f.must(f.db.Create(&org).Error)
	role := model.Role{Name: "OWNER_" + uuid.NewString()[:4], OrganizationID: &org.ID}
	f.must(f.db.Create(&role).Error)
	f.must(f.db.Create(&model.UserOrganizationRole{UserID: owner.ID, OrganizationID: org.ID, RoleID: role.ID, Status: model.UserOrgRoleStatusActive}).Error)
	f.must(f.db.Model(&model.Class{}).Where("id = ?", f.class.ID).Update("organization_id", org.ID).Error)
	st := f.student(f.class)
	f.svc.authz = fakeOrgAuthz{orgAdmin: map[uuid.UUID]uuid.UUID{owner.ID: org.ID}}
	list, err := f.svc.ListStudents(context.Background(), owner.ID, StudentInsightFilter{})
	if err != nil || list.Total != 1 || list.Items[0].Student.ID != st.ID {
		t.Fatalf("chủ tổ chức thấy học viên lớp của tổ chức: %+v %v", list, err)
	}
	if _, err := f.svc.GetStudentProfile(context.Background(), owner.ID, st.ID, nil); err != nil {
		t.Fatal(err)
	}
	// Chủ tổ chức ghi ngưỡng (giảng viên/lớp/học viên), tính lại và bỏ qua cảnh báo.
	ctx := context.Background()
	five := 5
	if _, err := f.svc.PutTeacherThresholds(ctx, owner.ID, dto.AlertThresholdValuesDTO{InactiveDays: &five}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.PutClassThresholds(ctx, owner.ID, f.class.ID, dto.AlertThresholdValuesDTO{InactiveDays: &five}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.PutStudentThresholds(ctx, owner.ID, f.class.ID, st.ID, dto.AlertThresholdValuesDTO{InactiveDays: &five}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.RecomputeClassAlerts(ctx, owner.ID, f.class.ID); err != nil {
		t.Fatal(err)
	}
	a := f.openAlert(st, model.StudentAlertSignalNoParent)
	if a == nil {
		t.Fatal("thiếu cảnh báo no_parent")
	}
	if out, err := f.svc.DismissAlert(ctx, owner.ID, a.ID, nil); err != nil || out.Status != model.StudentAlertDismissed || *out.DismissedBy != owner.ID {
		t.Fatalf("chủ tổ chức bỏ qua cảnh báo: %+v %v", out, err)
	}
}

func TestStudentInsight_MyLearningStreak(t *testing.T) {
	f := newInsightFx(t)
	st := f.student(f.class)
	f.studyOn(st, 1)
	f.studyOn(st, 2)
	f.attend(f.session(f.class, 3, 1), st, model.AttendancePresent)
	out, err := f.svc.GetMyLearningStreak(context.Background(), st.ID)
	if err != nil || out.CurrentStreak != 3 || out.ActiveToday || !out.AtRisk || out.ReminderStage != reminderStageGentle ||
		out.InactiveDays == nil || *out.InactiveDays != 1 || len(out.Last7Days) != 7 || out.Last7Days[6].Active || !out.Last7Days[5].Active {
		t.Fatalf("chuỗi ngày học: %+v %v", out, err)
	}
	fresh := f.user("n", "STUDENT")
	empty, err := f.svc.GetMyLearningStreak(context.Background(), fresh.ID)
	if err != nil || empty.CurrentStreak != 0 || empty.LastActiveDate != nil || empty.ReminderStage != reminderStageNone {
		t.Fatalf("chưa học: %+v %v", empty, err)
	}
}

func decimalOf(v float64) decimal.Decimal { return decimal.NewFromFloat(v) }

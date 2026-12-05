package service

// ORG-2.3 (Postgres thật): cảnh báo sớm của tổ chức và ngưỡng cấp org. Danh sách / bỏ qua cảnh báo chỉ trong lớp của tổ chức; ngưỡng
// cấp org là mặc định của mọi lớp của tổ chức (đè ngưỡng mặc định riêng của giảng viên chính, thấp hơn lớp, học viên) và làm job quét
// mở / đóng cảnh báo theo ngưỡng đó; quyền ghi chỉ ORG_STUDENT_ALERTS_MANAGE; lớp khoá phí sàn chỉ đọc. Tính lại toàn tổ chức xếp task
// nền khi có hàng đợi (202 queued), không có thì chạy đồng bộ.
// Bỏ cấp org khỏi classThresholdLayers thì ca "ngưỡng org đổi kết quả quét" ĐỎ; bỏ phạm vi tổ chức ở ensureManagesClass thì ca bỏ qua
// cảnh báo lớp B / lớp cá nhân ĐỎ.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

type orgAlertFx struct {
	*orgStudentEnv
	classA, classB, personal model.Class
	stuA, stuB               model.User
}

func newOrgAlertFx(t *testing.T) *orgAlertFx {
	t.Helper()
	f := &orgAlertFx{orgStudentEnv: newOrgStudentEnv(t)}
	f.classA, f.classB, f.personal = f.mkClass(&f.orgA, "active"), f.mkClass(&f.orgB, "active"), f.mkClass(nil, "active")
	f.stuA, f.stuB = f.student("Hv Lớp A"), f.student("Hv Lớp B")
	f.enroll(f.stuA, f.classA, 60)
	f.enroll(f.stuB, f.classB, 60)
	f.enroll(f.stuB, f.personal, 60)
	return f
}

func (f *orgAlertFx) openAlerts(classID uuid.UUID) []model.StudentAlert {
	f.t.Helper()
	var rows []model.StudentAlert
	if err := f.db.Where("class_id = ? AND status = ?", classID, model.StudentAlertOpen).Find(&rows).Error; err != nil {
		f.t.Fatal(err)
	}
	return rows
}

// absences ghi n buổi điểm danh vắng gần đây của học viên ở lớp.
func (f *orgAlertFx) absences(c model.Class, u model.User, n int) {
	f.t.Helper()
	for i := 1; i <= n; i++ {
		d := f.now.AddDate(0, 0, -i)
		s := model.ClassSession{ClassID: c.ID, SessionNumber: i, Date: time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC),
			StartTime: "08:00", EndTime: "09:30", Status: model.SessionCompleted}
		mustCreate(f.t, f.db, &s)
		mustCreate(f.t, f.db, &model.SessionAttendance{SessionID: s.ID, StudentID: u.ID, Status: model.AttendanceAbsent})
	}
}

func hasSignal(rows []model.StudentAlert, signal string) bool {
	for _, a := range rows {
		if a.Signal == signal {
			return true
		}
	}
	return false
}

func TestOrgStudentAlerts_Postgres(t *testing.T) {
	f := newOrgAlertFx(t)
	ctx := context.Background()
	scoped := WithInsightOrgScope(ctx, f.orgA.ID)
	f.alert(f.stuA, f.classA, model.StudentAlertSignalInactive)
	f.alert(f.stuB, f.classB, model.StudentAlertSignalInactive)
	f.alert(f.stuB, f.personal, model.StudentAlertSignalInactive)

	t.Run("danh sách chỉ cảnh báo của lớp tổ chức", func(t *testing.T) {
		for _, who := range orgStudentAllowed {
			out, err := f.insight.ListAlerts(scoped, f.actors[who].ID, StudentAlertFilter{})
			if err != nil || out.Total != 1 || out.Items[0].Student.ID != f.stuA.ID || out.ByLevel["medium"] != 1 {
				t.Fatalf("%s: muốn đúng cảnh báo của Hv Lớp A: %v %+v", who, err, out)
			}
		}
		// Người không có quyền tổ chức / chủ tổ chức B: danh sách rỗng (không có lớp nào trong phạm vi).
		for _, who := range []string{"accountant", "org-teacher", "org-student", "outsider", "owner-b"} {
			if out, err := f.insight.ListAlerts(scoped, f.actors[who].ID, StudentAlertFilter{}); err != nil || out.Total != 0 {
				t.Errorf("%s: muốn rỗng, được %v %+v", who, err, out)
			}
		}
		// Lọc theo lớp ngoài tổ chức: 404.
		for _, c := range []model.Class{f.classB, f.personal} {
			if _, err := f.insight.ListAlerts(scoped, f.actors["owner"].ID, StudentAlertFilter{ClassID: &c.ID}); !errors.Is(err, errInsightClassNotFound) {
				t.Errorf("lọc lớp %s ngoài tổ chức: muốn 404, được %v", c.Name, err)
			}
		}
	})

	t.Run("bỏ qua cảnh báo: chỉ ORG_STUDENT_ALERTS_MANAGE, chỉ lớp của tổ chức", func(t *testing.T) {
		var alertA, alertB, alertP model.StudentAlert
		f.db.Where("class_id = ?", f.classA.ID).Take(&alertA)
		f.db.Where("class_id = ?", f.classB.ID).Take(&alertB)
		f.db.Where("class_id = ?", f.personal.ID).Take(&alertP)
		// Chủ A: cảnh báo của lớp B và lớp cá nhân là 404.
		for _, a := range []model.StudentAlert{alertB, alertP} {
			if _, err := f.insight.DismissAlert(scoped, f.actors["owner"].ID, a.ID, nil); !errors.Is(err, errInsightAlertNotFound) {
				t.Errorf("bỏ qua cảnh báo ngoài tổ chức: muốn 404, được %v", err)
			}
		}
		// Vai chỉ xem học viên: không bỏ qua được.
		viewer := f.user("viewer")
		f.grantOrgRole(viewer, f.orgA, f.role(f.orgA, "CHI_XEM_HV2", "ORG_STUDENTS_VIEW"))
		if _, err := f.insight.DismissAlert(scoped, viewer.ID, alertA.ID, nil); !errors.Is(err, errInsightAlertNotFound) {
			t.Errorf("vai chỉ xem bỏ qua cảnh báo: muốn bị từ chối (404), được %v", err)
		}
		// Lớp khoá phí sàn: chủ tổ chức đọc được nhưng bỏ qua bị 403 PLATFORM_FEE_EXPIRED.
		locked := WithPartnerGate(scoped, lockedClassGate{class: f.classA.ID})
		if _, err := f.insight.DismissAlert(locked, f.actors["owner"].ID, alertA.ID, nil); !errors.Is(err, ErrPartnerFeeExpiredManage) {
			t.Errorf("lớp khoá phí sàn: muốn PLATFORM_FEE_EXPIRED, được %v", err)
		}
		if out, err := f.insight.ListAlerts(locked, f.actors["owner"].ID, StudentAlertFilter{}); err != nil || out.Total != 1 {
			t.Errorf("lớp khoá phí sàn vẫn đọc được: %v %+v", err, out)
		}
		// Giáo vụ (có ALERTS_MANAGE) bỏ qua được.
		if out, err := f.insight.DismissAlert(scoped, f.actors["academic"].ID, alertA.ID, nil); err != nil || out.Status != model.StudentAlertDismissed {
			t.Errorf("giáo vụ bỏ qua cảnh báo: %v %+v", err, out)
		}
	})

	t.Run("ngưỡng cấp org: quyền đọc / ghi", func(t *testing.T) {
		for _, who := range orgStudentAllowed {
			out, err := f.insight.GetTeacherThresholds(scoped, f.actors[who].ID)
			if err != nil || out.Scope != model.AlertThresholdScopeOrg || out.OrganizationID == nil || *out.OrganizationID != f.orgA.ID {
				t.Fatalf("%s đọc ngưỡng org: %v %+v", who, err, out)
			}
		}
		for _, who := range []string{"accountant", "org-teacher", "org-student", "outsider", "owner-b"} {
			if _, err := f.insight.GetTeacherThresholds(scoped, f.actors[who].ID); !errors.Is(err, ErrOrgStudentForbidden) {
				t.Errorf("%s đọc ngưỡng org: muốn từ chối, được %v", who, err)
			}
			if _, err := f.insight.PutTeacherThresholds(scoped, f.actors[who].ID, dto.AlertThresholdValuesDTO{AbsentConsecutive: intPtr(3)}); !errors.Is(err, errOrgAlertForbidden) {
				t.Errorf("%s ghi ngưỡng org: muốn từ chối, được %v", who, err)
			}
		}
		viewer := f.user("viewer2")
		f.grantOrgRole(viewer, f.orgA, f.role(f.orgA, "CHI_XEM_HV3", "ORG_STUDENTS_VIEW"))
		if _, err := f.insight.GetTeacherThresholds(scoped, viewer.ID); err != nil {
			t.Errorf("vai chỉ xem đọc được ngưỡng: %v", err)
		}
		if _, err := f.insight.PutTeacherThresholds(scoped, viewer.ID, dto.AlertThresholdValuesDTO{AbsentConsecutive: intPtr(3)}); !errors.Is(err, errOrgAlertForbidden) {
			t.Errorf("vai chỉ xem ghi ngưỡng: muốn từ chối, được %v", err)
		}
		if _, err := f.insight.PutTeacherThresholds(scoped, f.actors["owner"].ID, dto.AlertThresholdValuesDTO{AbsentConsecutive: intPtr(99)}); err == nil {
			t.Error("giá trị ngoài miền phải bị từ chối")
		}
		// Ngưỡng của tổ chức A không lẫn sang tổ chức B (và ngược lại).
		if _, err := f.insight.PutTeacherThresholds(scoped, f.actors["owner"].ID, dto.AlertThresholdValuesDTO{AbsentConsecutive: intPtr(4)}); err != nil {
			t.Fatal(err)
		}
		outB, err := f.insight.GetTeacherThresholds(WithInsightOrgScope(ctx, f.orgB.ID), f.actors["owner-b"].ID)
		if err != nil || outB.Effective.AbsentConsecutive != 2 {
			t.Errorf("ngưỡng tổ chức B phải giữ mặc định 2: %v %+v", err, outB)
		}
		// Không phải route tổ chức: GetTeacherThresholds vẫn là cấp giảng viên của người gọi.
		mine, err := f.insight.GetTeacherThresholds(ctx, f.actors["owner"].ID)
		if err != nil || mine.Scope != model.AlertThresholdScopeTeacher || mine.Effective.AbsentConsecutive != 2 {
			t.Errorf("cấp giảng viên không bị ngưỡng org đè: %v %+v", err, mine)
		}
	})
}

// Ngưỡng cấp org quyết định kết quả job quét; giảng viên chính, lớp, học viên ghi đè lên nó.
func TestOrgStudentAlerts_NguongToChucQuyetDinhJobQuet_Postgres(t *testing.T) {
	f := newOrgAlertFx(t)
	ctx := context.Background()
	scoped := WithInsightOrgScope(ctx, f.orgA.ID)
	owner := f.actors["owner"].ID
	// Hv Lớp A vắng 3 buổi liên tiếp; lớp cá nhân cùng hoàn cảnh để chứng minh ngưỡng org không đụng lớp ngoài tổ chức.
	f.absences(f.classA, f.stuA, 3)
	f.absences(f.personal, f.stuB, 3)
	if _, err := f.insight.RunAlertSweep(ctx, f.now); err != nil {
		t.Fatal(err)
	}
	if !hasSignal(f.openAlerts(f.classA.ID), model.StudentAlertSignalAbsentStreak) {
		t.Fatal("mặc định N=2: vắng 3 buổi phải bị cảnh báo")
	}
	// Tổ chức nâng ngưỡng vắng lên 5 buổi liên tiếp -> tính lại -> cảnh báo vắng của lớp A tự đóng.
	if _, err := f.insight.PutTeacherThresholds(scoped, owner, dto.AlertThresholdValuesDTO{AbsentConsecutive: intPtr(5)}); err != nil {
		t.Fatal(err)
	}
	res, err := f.insight.RecomputeOrgAlerts(ctx, owner, f.orgA.ID)
	if err != nil || res.Classes != 1 {
		t.Fatalf("tính lại toàn tổ chức: %v %+v", err, res)
	}
	if hasSignal(f.openAlerts(f.classA.ID), model.StudentAlertSignalAbsentStreak) {
		t.Error("ngưỡng org N=5: cảnh báo vắng phải tự đóng")
	}
	if !hasSignal(f.openAlerts(f.personal.ID), model.StudentAlertSignalAbsentStreak) {
		t.Error("ngưỡng org không được đổi lớp cá nhân (vẫn N=2)")
	}
	// Lớp ghi đè cấp lớp N=2 thắng cấp org.
	if _, err := f.insight.PutClassThresholds(scoped, owner, f.classA.ID, dto.AlertThresholdValuesDTO{AbsentConsecutive: intPtr(2)}); err != nil {
		t.Fatal(err)
	}
	cls, err := f.insight.GetClassThresholds(scoped, owner, f.classA.ID)
	if err != nil || cls.Effective.AbsentConsecutive != 2 || cls.Inherited.AbsentConsecutive != 5 || cls.Sources["absent_consecutive"] != "class" {
		t.Fatalf("cấp lớp thắng, kế thừa từ org (5): %v %+v", err, cls)
	}
	f.now = f.now.Add(2 * time.Minute) // qua khung khoá tính lại (không có Redis locker nên bỏ qua)
	if _, err := f.insight.RecomputeClassAlerts(scoped, owner, f.classA.ID); err != nil {
		t.Fatal(err)
	}
	if !hasSignal(f.openAlerts(f.classA.ID), model.StudentAlertSignalAbsentStreak) {
		t.Error("cấp lớp N=2 thắng org N=5: cảnh báo phải mở lại")
	}
	// Bỏ ghi đè cấp lớp -> kế thừa org.
	del, err := f.insight.DeleteClassThresholds(scoped, owner, f.classA.ID)
	if err != nil || del.Effective.AbsentConsecutive != 5 || del.Sources["absent_consecutive"] != "org" {
		t.Fatalf("bỏ ghi đè lớp: kế thừa org: %v %+v", err, del)
	}
	// Chỉ ORG_STUDENT_ALERTS_MANAGE tính lại toàn tổ chức.
	if _, err := f.insight.RecomputeOrgAlerts(ctx, f.actors["accountant"].ID, f.orgA.ID); !errors.Is(err, errOrgAlertForbidden) {
		t.Errorf("kế toán tính lại: muốn từ chối, được %v", err)
	}
	// Lớp B và lớp cá nhân: ngưỡng cấp lớp qua route tổ chức A là 404.
	for _, c := range []model.Class{f.classB, f.personal} {
		if _, err := f.insight.PutClassThresholds(scoped, owner, c.ID, dto.AlertThresholdValuesDTO{AbsentConsecutive: intPtr(3)}); !errors.Is(err, errInsightClassNotFound) {
			t.Errorf("ngưỡng lớp %s ngoài tổ chức: muốn 404, được %v", c.Name, err)
		}
	}
}

// Quyết định 05/12: trên lớp của tổ chức, ngưỡng cấp org đè ngưỡng mặc định riêng của giảng viên chính (trường org không đặt thì
// vẫn kế thừa giảng viên); lớp cá nhân của cùng giảng viên không bị org đụng. Đảo lại thứ tự ở classThresholdLayers thì ca này ĐỎ.
func TestOrgStudentAlerts_NguongToChucDeGiangVienChinh_Postgres(t *testing.T) {
	f := newOrgAlertFx(t)
	ctx := context.Background()
	scoped := WithInsightOrgScope(ctx, f.orgA.ID)
	owner := f.actors["owner"].ID
	teacher := f.user("primary-teacher")
	for _, c := range []model.Class{f.classA, f.personal} {
		mustCreate(t, f.db, &model.TeacherClass{TeacherID: teacher.ID, ClassID: c.ID, Role: "primary"})
	}
	mustCreate(t, f.db, &model.StudentAlertThreshold{Scope: model.AlertThresholdScopeTeacher, TeacherID: &teacher.ID,
		AbsentConsecutive: intPtr(3), InactiveDays: intPtr(10)})
	if _, err := f.insight.PutTeacherThresholds(scoped, owner, dto.AlertThresholdValuesDTO{AbsentConsecutive: intPtr(5)}); err != nil {
		t.Fatal(err)
	}
	cls, err := f.insight.GetClassThresholds(scoped, owner, f.classA.ID)
	if err != nil || cls.Effective.AbsentConsecutive != 5 || cls.Sources["absent_consecutive"] != "org" ||
		cls.Effective.InactiveDays != 10 || cls.Sources["inactive_days"] != "teacher" {
		t.Fatalf("lớp tổ chức: org (5) đè giảng viên (3), trường org không đặt kế thừa giảng viên (10): %v %+v", err, cls)
	}
	// Ghi đè cấp lớp vẫn cao nhất.
	if _, err := f.insight.PutClassThresholds(scoped, owner, f.classA.ID, dto.AlertThresholdValuesDTO{AbsentConsecutive: intPtr(4)}); err != nil {
		t.Fatal(err)
	}
	if cls, err = f.insight.GetClassThresholds(scoped, owner, f.classA.ID); err != nil || cls.Effective.AbsentConsecutive != 4 || cls.Inherited.AbsentConsecutive != 5 {
		t.Fatalf("cấp lớp (4) thắng, kế thừa org (5): %v %+v", err, cls)
	}
	// Lớp cá nhân của cùng giảng viên: không có cấp org.
	pers, err := f.insight.GetClassThresholds(ctx, teacher.ID, f.personal.ID)
	if err != nil || pers.Effective.AbsentConsecutive != 3 || pers.Sources["absent_consecutive"] != "teacher" {
		t.Fatalf("lớp cá nhân giữ ngưỡng giảng viên (3): %v %+v", err, pers)
	}
}

// Tính lại toàn tổ chức: có hàng đợi thì chỉ xếp task (không tính trong request), worker RunOrgAlertRecompute tính theo lô và bỏ
// lớp khoá phí sàn; task trùng vẫn là "đã xếp"; xếp lỗi thì chạy đồng bộ.
func TestOrgStudentAlerts_TinhLaiQuaHangDoi_Postgres(t *testing.T) {
	f := newOrgAlertFx(t)
	ctx := context.Background()
	scoped := WithInsightOrgScope(ctx, f.orgA.ID)
	owner := f.actors["owner"].ID
	f.absences(f.classA, f.stuA, 3)
	if _, err := f.insight.RunAlertSweep(ctx, f.now); err != nil {
		t.Fatal(err)
	}
	if _, err := f.insight.PutTeacherThresholds(scoped, owner, dto.AlertThresholdValuesDTO{AbsentConsecutive: intPtr(5)}); err != nil {
		t.Fatal(err)
	}
	var queued []uuid.UUID
	enqueueErr := error(nil)
	f.insight.SetOrgAlertRecomputeEnqueuer(func(_ context.Context, orgID uuid.UUID) error {
		queued = append(queued, orgID)
		return enqueueErr
	})
	out, err := f.insight.RecomputeOrgAlerts(ctx, owner, f.orgA.ID)
	if err != nil || !out.Queued || out.Classes != 0 || len(queued) != 1 || queued[0] != f.orgA.ID {
		t.Fatalf("có hàng đợi: muốn xếp đúng 1 task của tổ chức A, không tính trong request: %v %+v %v", err, out, queued)
	}
	if !hasSignal(f.openAlerts(f.classA.ID), model.StudentAlertSignalAbsentStreak) {
		t.Fatal("chưa chạy worker: cảnh báo vắng còn mở")
	}
	// Không có quyền: bị từ chối trước khi xếp.
	if _, err := f.insight.RecomputeOrgAlerts(ctx, f.actors["accountant"].ID, f.orgA.ID); !errors.Is(err, errOrgAlertForbidden) || len(queued) != 1 {
		t.Errorf("kế toán: muốn từ chối, không xếp task: %v %v", err, queued)
	}
	// Lớp khoá phí sàn bị worker bỏ qua.
	if res, err := f.insight.RunOrgAlertRecompute(WithPartnerGate(ctx, lockedClassGate{class: f.classA.ID}), f.orgA.ID); err != nil || res.Classes != 0 {
		t.Fatalf("lớp khoá phí sàn: muốn bỏ qua: %v %+v", err, res)
	}
	res, err := f.insight.RunOrgAlertRecompute(ctx, f.orgA.ID)
	if err != nil || res.Classes != 1 || res.Errors != 0 {
		t.Fatalf("worker: %v %+v", err, res)
	}
	if hasSignal(f.openAlerts(f.classA.ID), model.StudentAlertSignalAbsentStreak) {
		t.Error("worker với ngưỡng org N=5: cảnh báo vắng phải tự đóng")
	}
	enqueueErr = ErrOrgAlertRecomputeQueued
	if out, err := f.insight.RecomputeOrgAlerts(ctx, owner, f.orgA.ID); err != nil || !out.Queued || !out.Deduped {
		t.Errorf("task đang chờ: vẫn trả queued, deduped: %v %+v", err, out)
	}
	// Có hàng đợi mà xếp lỗi: 503 ERR_QUEUE_UNAVAILABLE, KHÔNG chạy đồng bộ thay.
	enqueueErr = errors.New("redis down")
	if out, err := f.insight.RecomputeOrgAlerts(ctx, owner, f.orgA.ID); !errors.Is(err, ErrOrgAlertQueueUnavailable) || out != nil {
		t.Errorf("xếp lỗi: muốn ERR_QUEUE_UNAVAILABLE, được %v %+v", err, out)
	}
	// Khoá chạy theo tổ chức: lượt thứ hai khi lượt đầu còn giữ khoá thì bỏ qua; xong thì nhả.
	locker := &insightWindowLocker{held: map[string]bool{"lock:student-alert-recompute-org:run:" + f.orgA.ID.String(): true}}
	f.insight.SetSweepLocker(locker)
	if res, err := f.insight.RunOrgAlertRecompute(ctx, f.orgA.ID); err != nil || !res.Skipped || res.Classes != 0 {
		t.Errorf("tổ chức đang có lượt chạy: muốn bỏ qua: %v %+v", err, res)
	}
	locker.held = map[string]bool{}
	if res, err := f.insight.RunOrgAlertRecompute(ctx, f.orgA.ID); err != nil || res.Skipped || res.Classes != 1 || len(locker.held) != 0 {
		t.Errorf("lượt chạy phải nhả khoá khi xong: %v %+v %v", err, res, locker.held)
	}
}

// Tab tiến độ trong phạm vi tổ chức khi DB chưa có courses.organization_id (ORG-1.1 chưa vào): rỗng, kể cả khi lớp của tổ chức gắn
// khoá cá nhân mà học viên có ghi danh.
func TestOrgStudentProgress_ChuaCoCotToChucCuaKhoa_Postgres(t *testing.T) {
	f := newOrgAlertFx(t)
	var has bool
	f.db.Raw(`SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = 'courses' AND column_name = 'organization_id')`).Scan(&has)
	if has {
		t.Skip("DB đã có courses.organization_id: ca có cột do TestOrgStudentProfile_ChiDuLieuCuaToChuc_Postgres phủ")
	}
	teacher := f.user("course-owner")
	course := model.Course{InstructorID: teacher.ID, Title: "Khoá cá nhân", Slug: "p-" + uuid.NewString()[:10], Status: model.CourseStatusPublished, Level: "beginner"}
	mustCreate(t, f.db, &course)
	mustCreate(t, f.db, &model.Enrollment{UserID: f.stuA.ID, CourseID: course.ID})
	if err := f.db.Model(&model.Class{}).Where("id = ?", f.classA.ID).Update("course_id", course.ID).Error; err != nil {
		t.Fatal(err)
	}
	scoped := WithInsightOrgScope(context.Background(), f.orgA.ID)
	if pr, err := f.insight.GetStudentProgress(scoped, f.actors["owner"].ID, f.stuA.ID, nil); err != nil || len(pr.Courses) != 0 {
		t.Fatalf("phạm vi tổ chức, chưa có cột: muốn rỗng: %v %+v", err, pr)
	}
}

package service

// GET /classes/me: mỗi dòng có can_manage / can_assign_teachers tính theo lô nhưng phải khớp từng lớp với đúng hàm kiểm
// mà GET /classes/:id và các thao tác ghi dùng; lớp có buổi dạy thay còn cửa sổ truy cập cũng có mặt, vai "substitute",
// không có quyền ghi nào nhờ việc dạy thay.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// assertMyClassFlagsMatchDetail: cờ của từng dòng = kết quả hàm kiểm từng lớp (requireClassTeacherOrAdmin, ensureOwner),
// tức đúng thứ GetClassByID đặt vào can_manage / can_assign_teachers.
func assertMyClassFlagsMatchDetail(t *testing.T, ctx context.Context, svc *ClassService, who string, user uuid.UUID, isAdmin bool, rows []dto.ClassResponseDTO) {
	t.Helper()
	for _, row := range rows {
		manage := svc.requireClassTeacherOrAdmin(ctx, row.ID, user, isAdmin) == nil
		assign := svc.ensureOwner(ctx, row.ID, user, isAdmin) == nil
		if row.CanManage != manage || row.CanAssignTeachers != assign {
			t.Errorf("%s, lớp %s: list can_manage=%v can_assign=%v, chi tiết %v/%v", who, row.Name, row.CanManage, row.CanAssignTeachers, manage, assign)
		}
	}
}

func myClassRow(t *testing.T, rows []dto.ClassResponseDTO, classID uuid.UUID) *dto.ClassResponseDTO {
	t.Helper()
	for i := range rows {
		if rows[i].ID == classID {
			return &rows[i]
		}
	}
	return nil
}

func TestGetMyClasses_PermissionFlagsMatchClassDetail_Postgres(t *testing.T) {
	f := newPFFixture(t)
	o := f.orgClass() // lớp của trung tâm, o.teacher là người tạo + giảng viên chính, trung tâm có đăng ký phí sàn
	orgOwner := f.user("my-classes-org-owner")
	assistant, instructor, creator := f.user("my-classes-assistant"), f.user("my-classes-instructor"), f.user("my-classes-creator")
	personal := model.Class{Name: "QA my-classes personal", Status: "active", CreatedBy: &creator.ID}
	course := f.course(instructor)
	personal.CourseID = &course.ID
	mustCreate(t, f.db, &personal)
	for _, tc := range []model.TeacherClass{
		{TeacherID: creator.ID, ClassID: personal.ID, Role: "primary"},
		{TeacherID: assistant.ID, ClassID: personal.ID, Role: "assistant"},
		{TeacherID: instructor.ID, ClassID: personal.ID, Role: "assistant"},
		{TeacherID: orgOwner.ID, ClassID: o.class.ID, Role: "assistant"},
		{TeacherID: assistant.ID, ClassID: o.class.ID, Role: "assistant"},
	} {
		tc := tc
		mustCreate(t, f.db, &tc)
	}
	svc := NewClassService(repository.NewClassRepository(f.db), repository.NewCourseRepository(f.db), nil, nil, nil).
		WithAuthorizer(pfOrgAuthz{owner: orgOwner.ID, orgID: o.org.ID})
	ctx := WithPartnerGate(context.Background(), f.lock)

	type want struct {
		classID        uuid.UUID
		role           string
		manage, assign bool
	}
	actors := []struct {
		name    string
		user    uuid.UUID
		isAdmin bool
		want    []want
	}{
		{"người tạo + giảng viên chính", creator.ID, false, []want{{personal.ID, "primary", true, true}}},
		{"trợ giảng (không phải chủ lớp)", assistant.ID, false, []want{{personal.ID, "assistant", true, false}, {o.class.ID, "assistant", true, false}}},
		{"chủ khoá được gán trợ giảng", instructor.ID, false, []want{{personal.ID, "assistant", true, true}}},
		{"chủ trung tâm được gán trợ giảng", orgOwner.ID, false, []want{{o.class.ID, "assistant", true, true}}},
		{"trợ giảng là admin hệ thống", assistant.ID, true, []want{{personal.ID, "assistant", true, true}, {o.class.ID, "assistant", true, true}}},
	}
	check := func(phase string, locked bool) {
		for _, a := range actors {
			rows, err := svc.GetMyClasses(ctx, a.user, a.isAdmin)
			if err != nil {
				t.Fatalf("%s %s: %v", phase, a.name, err)
			}
			if len(rows) != len(a.want) {
				t.Fatalf("%s %s: %d dòng, muốn %d", phase, a.name, len(rows), len(a.want))
			}
			for _, w := range a.want {
				row := myClassRow(t, rows, w.classID)
				if row == nil {
					t.Fatalf("%s %s: thiếu lớp %s", phase, a.name, w.classID)
				}
				manage, assign := w.manage, w.assign
				if locked && w.classID == o.class.ID && !a.isAdmin {
					manage, assign = false, false
				}
				if row.TeacherRole != w.role || row.CanManage != manage || row.CanAssignTeachers != assign {
					t.Errorf("%s %s, lớp %s: role=%q manage=%v assign=%v, muốn %q %v %v",
						phase, a.name, row.Name, row.TeacherRole, row.CanManage, row.CanAssignTeachers, w.role, manage, assign)
				}
			}
			assertMyClassFlagsMatchDetail(t, ctx, svc, phase+" "+a.name, a.user, a.isAdmin, rows)
		}
	}
	check("trung tâm còn hạn", false)

	// Trung tâm hết hạn phí sàn: lớp của trung tâm tắt mọi cờ quản lý (trừ admin hệ thống), lớp cá nhân không đổi.
	f.expire(o.sub, time.Hour)
	check("trung tâm hết hạn", true)

	// Cổng không có đường theo lô (cổng giả) cho cùng kết quả qua ClassLocked từng lớp.
	fallback := WithPartnerGate(context.Background(), lockedClassGate{class: personal.ID})
	rows, err := svc.GetMyClasses(fallback, creator.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if row := myClassRow(t, rows, personal.ID); row == nil || row.CanManage || row.CanAssignTeachers {
		t.Errorf("cổng giả khoá lớp cá nhân: dòng=%+v, muốn có lớp và tắt cả hai cờ", row)
	}
	assertMyClassFlagsMatchDetail(t, fallback, svc, "cổng giả", creator.ID, false, rows)
}

// substituteSession tạo một buổi của lớp do sub dạy thay, ngày = hôm nay (giờ VN) + dayOffset.
func substituteSession(t *testing.T, f *s2Fixture, classID, sub uuid.UUID, dayOffset int, status model.ClassSessionStatus) {
	t.Helper()
	day := time.Now().In(sessionDayZone).AddDate(0, 0, dayOffset)
	date := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)
	mustCreate(t, f.db, &model.ClassSession{ClassID: classID, SessionNumber: 1, Date: date, StartTime: "08:00", EndTime: "10:00",
		Status: status, SubstituteTeacherID: &sub})
}

func TestGetMyClasses_IncludesOpenWindowSubstituteClassesWithoutWriteFlags_Postgres(t *testing.T) {
	f := newS2Fixture(t)
	ctx := context.Background()
	owner, sub := f.user("sub-owner"), f.user("sub-teacher")
	newClass := func(name string) model.Class {
		c := model.Class{Name: "QA sub " + name, Status: "active", CreatedBy: &owner.ID}
		mustCreate(t, f.db, &c)
		mustCreate(t, f.db, &model.TeacherClass{TeacherID: owner.ID, ClassID: c.ID, Role: "primary"})
		return c
	}
	// Tạo lớp được gán TRƯỚC lớp dạy thay: danh sách gộp vẫn mới tạo trước, lớp dạy thay không bị dồn xuống cuối.
	own := newClass("own")
	openNow, upcoming, closed, cancelled := newClass("today"), newClass("in three days"), newClass("three days ago"), newClass("cancelled")
	substituteSession(t, f, openNow.ID, sub.ID, 0, model.SessionScheduled)
	substituteSession(t, f, openNow.ID, sub.ID, 1, model.SessionScheduled)  // hai buổi cùng lớp: vẫn một dòng
	substituteSession(t, f, upcoming.ID, sub.ID, 3, model.SessionScheduled) // cửa sổ chưa mở (mở 24h trước giờ học)
	substituteSession(t, f, closed.ID, sub.ID, -3, model.SessionCompleted)  // cửa sổ đã đóng (48h sau giờ kết thúc)
	substituteSession(t, f, cancelled.ID, sub.ID, 0, model.SessionCancelled)
	// Lớp người đó đã được gán: giữ vai trong teacher_classes, không nhân đôi thành dòng dạy thay.
	mustCreate(t, f.db, &model.TeacherClass{TeacherID: sub.ID, ClassID: own.ID, Role: "assistant"})
	substituteSession(t, f, own.ID, sub.ID, 0, model.SessionScheduled)

	svc := NewClassService(repository.NewClassRepository(f.db), repository.NewCourseRepository(f.db), nil, nil, nil)
	rows, err := svc.GetMyClasses(ctx, sub.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	wantOrder := []uuid.UUID{openNow.ID, own.ID}
	wantRole := map[uuid.UUID]string{openNow.ID: "substitute", own.ID: "assistant"}
	if len(rows) != len(wantOrder) {
		t.Fatalf("có %d dòng, muốn %d (%v)", len(rows), len(wantOrder), rows)
	}
	for i, id := range wantOrder {
		row := rows[i]
		if row.ID != id {
			t.Errorf("dòng %d là %s, muốn %s (mới tạo trước)", i, row.Name, id)
			continue
		}
		role := wantRole[id]
		wantManage := role != "substitute"
		if row.TeacherRole != role || row.CanManage != wantManage || row.CanAssignTeachers {
			t.Errorf("lớp %s: role=%q manage=%v assign=%v, muốn %q %v false", row.Name, row.TeacherRole, row.CanManage, row.CanAssignTeachers, role, wantManage)
		}
	}
	assertMyClassFlagsMatchDetail(t, ctx, svc, "người dạy thay", sub.ID, false, rows)

	// Danh sách = những gì chi tiết cho xem: mọi dòng mở được GET /classes/:id (không có quyền ghi nhờ dạy thay), còn lớp
	// dạy thay ngoài cửa sổ (chưa tới, đã qua, buổi huỷ) không có trong danh sách và chi tiết cũng 404.
	for _, row := range rows {
		detail, err := svc.GetClassByID(ctx, row.ID, sub.ID, false)
		if err != nil || detail.CanManage != row.CanManage || detail.CanAssignTeachers != row.CanAssignTeachers {
			t.Errorf("chi tiết lớp %s: %+v err=%v, muốn xem được và cờ khớp danh sách", row.Name, detail, err)
		}
	}
	for _, c := range []model.Class{upcoming, closed, cancelled} {
		if myClassRow(t, rows, c.ID) != nil {
			t.Errorf("lớp %s không được có trong /classes/me", c.Name)
		}
		if _, err := svc.GetClassByID(ctx, c.ID, sub.ID, false); !errors.Is(err, ErrClassNotFound) {
			t.Errorf("chi tiết lớp %s: err=%v, muốn ErrClassNotFound", c.Name, err)
		}
	}
}

// failingOrgAuthz: tra vai tổ chức luôn lỗi (DB/permission checker hỏng).
type failingOrgAuthz struct{}

func (failingOrgAuthz) IsSystemAdmin(context.Context, uuid.UUID) (bool, error) { return false, nil }
func (failingOrgAuthz) HasOrgRolePermission(context.Context, uuid.UUID, uuid.UUID, string) (bool, error) {
	return false, errors.New("org role lookup failed")
}

// Tra vai tổ chức lỗi: danh sách vẫn trả về, chỉ phần quyền nhờ vai tổ chức bị tắt (đóng khi lỗi), như chi tiết lớp.
func TestGetMyClasses_OrgRoleLookupErrorTurnsOrgFlagsOff_Postgres(t *testing.T) {
	f := newS2Fixture(t)
	ctx := context.Background()
	teacher := f.user("org-err-teacher")
	org := model.Organization{Name: "QA org-err " + uuid.NewString()[:8]}
	mustCreate(t, f.db, &org)
	class := model.Class{Name: "QA org-err class", Status: "active", OrganizationID: &org.ID}
	mustCreate(t, f.db, &class)
	mustCreate(t, f.db, &model.TeacherClass{TeacherID: teacher.ID, ClassID: class.ID, Role: "assistant"})
	svc := NewClassService(repository.NewClassRepository(f.db), repository.NewCourseRepository(f.db), nil, nil, nil).
		WithAuthorizer(failingOrgAuthz{})
	rows, err := svc.GetMyClasses(ctx, teacher.ID, false)
	if err != nil {
		t.Fatalf("lỗi tra vai tổ chức làm hỏng cả danh sách: %v", err)
	}
	if len(rows) != 1 || !rows[0].CanManage || rows[0].CanAssignTeachers {
		t.Fatalf("dòng=%+v, muốn 1 lớp: can_manage (trợ giảng) bật, can_assign (chỉ nhờ vai tổ chức) tắt", rows)
	}
	// Cùng kết quả với hai hàm kiểm từng lớp mà chi tiết lớp dùng (lỗi -> không có quyền).
	assertMyClassFlagsMatchDetail(t, ctx, svc, "tra vai tổ chức lỗi", teacher.ID, false, rows)
}

package service

// Các cạnh ủy quyền của TeacherReach trên Postgres THẬT (review PR #171, S3): mỗi dòng bảng dưới đây ứng với MỘT điều kiện
// lọc trong teacherTaughtStudentsCTE; xoá điều kiện đó thì đúng dòng tương ứng đỏ. Mỗi ca kiểm cả guard (hai chiều) lẫn danh bạ.

import (
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

func (f *reachFixture) softDelete(table string, id uuid.UUID) {
	f.t.Helper()
	if err := f.db.Exec("UPDATE "+table+" SET deleted_at = now() WHERE id = ?", id).Error; err != nil {
		f.t.Fatalf("xoá mềm %s: %v", table, err)
	}
}

func (f *reachFixture) setMemberStatus(student, class uuid.UUID, status string) {
	f.t.Helper()
	if err := f.db.Model(&model.StudentClass{}).Where("student_id = ? AND class_id = ?", student, class).Update("status", status).Error; err != nil {
		f.t.Fatalf("đặt trạng thái thành viên lớp: %v", err)
	}
}

func (f *reachFixture) enroll(student, course uuid.UUID) uuid.UUID {
	f.t.Helper()
	e := model.Enrollment{UserID: student, CourseID: course}
	if err := f.db.Create(&e).Error; err != nil {
		f.t.Fatalf("ghi danh: %v", err)
	}
	return e.ID
}

func (f *reachFixture) assignTeacher(teacher, class uuid.UUID) {
	f.t.Helper()
	if err := f.db.Create(&model.TeacherClass{TeacherID: teacher, ClassID: class, Role: "assistant"}).Error; err != nil {
		f.t.Fatalf("gán giáo viên vào lớp: %v", err)
	}
}

func TestTeacherReach_CacCanhUyQuyen(t *testing.T) {
	f := newReachFixture(t)
	org := classOpts{org: &f.orgID}
	student := func(tag string) uuid.UUID { return f.named(tag, "HV "+tag) }

	type scenario struct {
		name  string
		other uuid.UUID
		want  bool
	}
	var cases []scenario
	add := func(name string, other uuid.UUID, want bool) { cases = append(cases, scenario{name, other, want}) }

	// student_classes.status không còn 'active' (StudentClassActiveCondition).
	dropped := student("dropped")
	f.setMemberStatus(dropped, f.class("Lớp có người nghỉ", "active", f.teacher, org, dropped), "dropped")
	add("thành viên lớp đã nghỉ (dropped)", dropped, false)

	// Lớp / khoá / ghi danh xoá mềm.
	inDeletedClass := student("delclass")
	f.softDelete("classes", f.class("Lớp xoá mềm", "active", f.teacher, org, inDeletedClass))
	add("lớp đã xoá mềm", inDeletedClass, false)

	deletedCourse := f.course(f.teacher)
	inDeletedCourseClass, enrolledDeletedCourse := student("delcourse"), student("delcourseen")
	f.class("Lớp của khoá xoá mềm", "active", f.teacher, classOpts{course: &deletedCourse}, inDeletedCourseClass)
	f.enroll(enrolledDeletedCourse, deletedCourse)
	f.softDelete("courses", deletedCourse)
	add("lớp chỉ gắn khoá đã xoá mềm", inDeletedCourseClass, false)
	add("ghi danh khoá đã xoá mềm", enrolledDeletedCourse, false)

	orgAndDeletedCourse := student("orgdelcourse")
	delCourse2 := f.course(f.teacher)
	f.class("Lớp tổ chức + khoá xoá mềm", "active", f.teacher, classOpts{course: &delCourse2, org: &f.orgID}, orgAndDeletedCourse)
	f.softDelete("courses", delCourse2)
	add("lớp gắn tổ chức còn sống dù khoá đã xoá mềm", orgAndDeletedCourse, true)

	softEnrollment := student("delenroll")
	f.softDelete("enrollments", f.enroll(softEnrollment, f.courseID))
	add("ghi danh đã xoá mềm", softEnrollment, false)

	// Tổ chức xoá mềm: lớp tổ chức không khoá mất quyền (xoá mềm không chạy FK SET NULL).
	deletedOrg := f.org()
	inDeletedOrg := student("delorg")
	f.class("Lớp của tổ chức xoá mềm", "active", f.teacher, classOpts{org: &deletedOrg}, inDeletedOrg)
	f.softDelete("organizations", deletedOrg)
	add("lớp thuộc tổ chức đã xoá mềm", inDeletedOrg, false)

	// Chỉ qua teacher_classes (lớp do người khác tạo, tổ chức) / chỉ là giảng viên chủ khoá của lớp người khác tạo.
	viaTeacherClasses := student("viatc")
	f.assignTeacher(f.teacher, f.class("Lớp người khác tạo, gán tôi", "active", f.otherTeacher, org, viaTeacherClasses))
	add("chỉ qua teacher_classes", viaTeacherClasses, true)

	viaInstructor := student("viainstr")
	ownCourse := f.course(f.teacher)
	f.class("Lớp người khác tạo trên khoá của tôi", "active", f.otherTeacher, classOpts{course: &ownCourse}, viaInstructor)
	add("chỉ là giảng viên chủ khoá của lớp", viaInstructor, true)

	notMine := student("notmine")
	f.class("Lớp người khác tạo, không liên quan tôi", "active", f.otherTeacher, org, notMine)
	add("lớp tổ chức của giáo viên khác, không gán tôi", notMine, false)

	// B1: lớp cá nhân không cấp quyền kể cả khi được gán qua teacher_classes.
	personalAssigned := student("personalassign")
	f.assignTeacher(f.teacher, f.class("Lớp cá nhân người khác, gán tôi", "active", f.otherTeacher, classOpts{}, personalAssigned))
	add("lớp cá nhân (không khoá, không tổ chức) dù được gán", personalAssigned, false)

	// Phụ huynh: pending / revoked của một học viên giáo viên dạy đều không qua.
	pendingParent, revokedParent := f.named("pend", "PH pending"), f.named("rev", "PH revoked")
	guardParentChild(t, f.db, pendingParent, f.enrolled, model.ParentStudentStatusPending)
	guardParentChild(t, f.db, revokedParent, f.enrolled, model.ParentStudentStatusRevoked)
	add("liên kết phụ huynh pending", pendingParent, false)
	add("liên kết phụ huynh revoked", revokedParent, false)

	// Chặn chiều giáo viên -> học viên (kiểm bằng guard, không chỉ danh bạ).
	teacherBlocked := student("tblock")
	f.enroll(teacherBlocked, f.courseID)
	guardBlock(t, f.db, f.teacher, teacherBlocked)
	add("giáo viên đã chặn học viên", teacherBlocked, false)

	svc := newConversationServiceWithFriends(f.db)
	listed := contactIDs(f.contacts(f.teacher, "", "", nil, nil, 0))
	for _, tc := range cases {
		for dir, pair := range map[string][2]uuid.UUID{"gv->người": {f.teacher, tc.other}, "người->gv": {tc.other, f.teacher}} {
			ok, err := svc.CanStartDirectConversation(t.Context(), pair[0], pair[1])
			if err != nil || ok != tc.want {
				t.Errorf("%s (%s): guard = %v, muốn %v (lỗi %v)", tc.name, dir, ok, tc.want, err)
			}
		}
		// Người bị giáo viên chặn vẫn nằm trong danh bạ (đánh dấu is_blocked) dù guard từ chối.
		wantListed := tc.want || tc.other == teacherBlocked
		if _, ok := listed[tc.other]; ok != wantListed {
			t.Errorf("%s: trong danh bạ = %v, muốn %v", tc.name, ok, wantListed)
		}
	}
	if !listed[teacherBlocked].IsBlocked {
		t.Error("giáo viên chặn học viên: is_blocked phải true")
	}
}

// B1 (review PR #171): giáo viên tự tạo lớp cá nhân rồi thêm học viên bất kỳ không được nhắn học viên đó, cũng không nhắn
// được phụ huynh của họ; ba đường chặn (guard, danh bạ, tạo DM thật) phải cùng đóng.
func TestTeacherReach_LopCaNhanKhongKhoa_KhongCapQuyen(t *testing.T) {
	f := newReachFixture(t)
	svc := newConversationServiceWithFriends(f.db)
	if _, ok := contactIDs(f.contacts(f.teacher, "", "", nil, nil, 0))[f.personal]; ok {
		t.Error("học viên lớp cá nhân xuất hiện trong danh bạ")
	}
	if _, ok := contactIDs(f.contacts(f.teacher, "", "", nil, nil, 0))[f.personalParent]; ok {
		t.Error("phụ huynh của học viên lớp cá nhân xuất hiện trong danh bạ")
	}
	for _, other := range []uuid.UUID{f.personal, f.personalParent} {
		if ok, err := svc.CanStartDirectConversation(t.Context(), f.teacher, other); err != nil || ok {
			t.Errorf("guard cho nhắn người chỉ gắn lớp cá nhân: %v (lỗi %v)", ok, err)
		}
		if _, err := svc.CreateDirectConversation(t.Context(), f.teacher, other); err == nil {
			t.Error("tạo DM với người chỉ gắn lớp cá nhân phải bị từ chối")
		}
	}
	// Lọc theo chính lớp cá nhân cũng không lộ ai.
	if got := contactIDs(f.contacts(f.teacher, "", "", &f.personalClassID, nil, 0)); len(got) != 0 {
		t.Errorf("class_id = lớp cá nhân: muốn rỗng, nhận %v", got)
	}
}

// Admin vượt chặn: một cặp admin <-> giáo viên có block vẫn tạo được (đúng thứ tự guard: admin trước chặn).
func TestTeacherReach_AdminVuotChan(t *testing.T) {
	f := newReachFixture(t)
	admin := f.named("adm", "Quản trị")
	guardMakeAdmin(t, f.db, admin)
	guardBlock(t, f.db, f.teacher, admin)
	svc := newConversationServiceWithFriends(f.db)
	for dir, pair := range map[string][2]uuid.UUID{"gv->admin": {f.teacher, admin}, "admin->gv": {admin, f.teacher}} {
		if ok, err := svc.CanStartDirectConversation(t.Context(), pair[0], pair[1]); err != nil || !ok {
			t.Errorf("%s: admin phải vượt chặn, nhận %v (lỗi %v)", dir, ok, err)
		}
	}
}

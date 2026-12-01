package seeds

import (
	"fmt"
	"log"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// demoTeacherContactUsers: học viên + phụ huynh phụ để teacher1@demo.com thấy đủ các trạng thái của danh bạ nhắn tin
// (GET /teachers/me/contacts, plan 261130-teacher-new-conversation). Mật khẩu DemoPassword như mọi tài khoản demo.
var demoTeacherContactUsers = []demoUserSpec{
	{Email: "student6@demo.com", UserName: "student6", FullName: "Ngô Minh Khôi", SystemRole: "STUDENT",
		Bio: "Chỉ học trong lớp của giáo viên, chưa ghi danh khoá nào."},
	{Email: "student7@demo.com", UserName: "student7", FullName: "Lý Thanh Mai", SystemRole: "STUDENT",
		Bio: "Chỉ học trong lớp; phụ huynh đã tắt cho phép liên hệ giáo viên."},
	{Email: "student8@demo.com", UserName: "student8", FullName: "Trịnh Quốc Bảo", SystemRole: "STUDENT",
		Bio: "Chỉ học trong lớp; đã chặn giáo viên."},
	{Email: "student9@demo.com", UserName: "student9", FullName: "Phạm Gia Huy", SystemRole: "STUDENT",
		Bio: "Chỉ nằm trong lớp cá nhân (không khoá, không tổ chức) của giáo viên: giáo viên KHÔNG nhắn được."},
	{Email: "parent2@demo.com", UserName: "parent2", FullName: "Ngô Văn Hùng", SystemRole: "PARENT",
		Bio: "Phụ huynh của Ngô Minh Khôi (cho phép liên hệ giáo viên)."},
	{Email: "parent3@demo.com", UserName: "parent3", FullName: "Lý Thị Hoa", SystemRole: "PARENT",
		Bio: "Phụ huynh của Lý Thanh Mai (đã tắt liên hệ giáo viên, nên không hiện trong danh bạ)."},
}

// Tên hai lớp seed (khoá tự nhiên cùng created_by = teacher1).
const (
	demoContactsOrgClassName      = "Lớp danh bạ - Trung tâm ABC"
	demoContactsPersonalClassName = "Lớp cá nhân - không cấp quyền nhắn"
)

// SeedDemoTeacherContacts dựng các ca của danh bạ giáo viên quanh teacher1@demo.com (plan 261130). Quy tắc reach: lớp chỉ
// cấp quyền nhắn khi gắn với khoá hoặc tổ chức còn sống, nên học viên "chỉ học lớp" nằm trong MỘT LỚP TỔ CHỨC không khoá
// (đúng với QA-B-10: lớp gắn khoá chỉ nhận người đã ghi danh khoá, nên không nhét họ vào lớp khoá):
//   - student6 + parent2 (can_contact_teachers = true): hiện trong danh bạ, nhắn được;
//   - student7 + parent3 (can_contact_teachers = false): student7 hiện, parent3 bị ẩn;
//   - student8 đã chặn teacher1: hiện trong danh bạ nhưng nhắn không được;
//   - student9 chỉ ở lớp cá nhân không khoá không tổ chức: KHÔNG hiện trong danh bạ, guard từ chối.
//
// Phụ thuộc SeedDemoUsers. Idempotent: tra theo khoá tự nhiên; đặt lại can_contact_teachers và trạng thái thành viên lớp
// (active) mỗi lần chạy vì QA có thể đã đổi tay; gỡ student6..9 khỏi lớp khoá của teacher1 nếu bản seed cũ đã nhét vào.
func (s *Seeder) SeedDemoTeacherContacts(users map[string]model.User) error {
	log.Println("Seeding demo teacher contacts...")

	all, err := s.ensureDemoUsers(users, demoTeacherContactUsers)
	if err != nil {
		return fmt.Errorf("teacher contact users: %w", err)
	}
	teacher, err := demoUser(all, "teacher1@demo.com")
	if err != nil {
		return err
	}
	org := model.Organization{Name: demoPrimaryOrgName, Description: nullStr("Trung tâm đào tạo lập trình thực chiến."), Status: "active"}
	if err := s.db.Where("name = ?", demoPrimaryOrgName).Attrs(org).FirstOrCreate(&org).Error; err != nil {
		return fmt.Errorf("demo org: %w", err)
	}
	orgClass, err := s.upsertContactsClass(demoContactsOrgClassName, teacher.ID, &org.ID)
	if err != nil {
		return err
	}
	personalClass, err := s.upsertContactsClass(demoContactsPersonalClassName, teacher.ID, nil)
	if err != nil {
		return err
	}
	tc := model.TeacherClass{TeacherID: teacher.ID, ClassID: orgClass.ID, Role: "primary"}
	if err := s.db.Where("teacher_id = ? AND class_id = ?", teacher.ID, orgClass.ID).Attrs(tc).FirstOrCreate(&tc).Error; err != nil {
		return fmt.Errorf("assign teacher1 to org class: %w", err)
	}

	legacy := []uuid.UUID{all["student6@demo.com"].ID, all["student7@demo.com"].ID, all["student8@demo.com"].ID, all["student9@demo.com"].ID}
	if err := s.db.Where("student_id IN ? AND class_id IN (?)", legacy,
		s.db.Model(&model.Class{}).Select("id").Where("created_by = ? AND course_id IS NOT NULL", teacher.ID)).
		Delete(&model.StudentClass{}).Error; err != nil {
		return fmt.Errorf("gỡ học viên danh bạ khỏi lớp khoá: %w", err)
	}
	placements := map[string]model.Class{"student6@demo.com": orgClass, "student7@demo.com": orgClass,
		"student8@demo.com": orgClass, "student9@demo.com": personalClass}
	for email, class := range placements {
		student := all[email]
		sc := model.StudentClass{StudentID: student.ID, ClassID: class.ID, Status: "active", EnrolledAt: dateOrToday(class.StartDate)}
		if err := s.db.Where("student_id = ? AND class_id = ?", student.ID, class.ID).Attrs(sc).FirstOrCreate(&sc).Error; err != nil {
			return fmt.Errorf("add %s to class: %w", email, err)
		}
		if err := s.db.Model(&model.StudentClass{}).Where("student_id = ? AND class_id = ?", student.ID, class.ID).
			Update("status", "active").Error; err != nil {
			return fmt.Errorf("reactivate %s in class: %w", email, err)
		}
	}

	links := []struct {
		parent, child string
		canContact    bool
	}{
		{"parent2@demo.com", "student6@demo.com", true},
		{"parent3@demo.com", "student7@demo.com", false},
	}
	for _, l := range links {
		if err := s.upsertContactLink(all[l.parent], all[l.child], l.canContact); err != nil {
			return err
		}
	}

	block := model.UserBlock{BlockerID: all["student8@demo.com"].ID, BlockedID: teacher.ID}
	if err := s.db.Where("blocker_id = ? AND blocked_id = ?", block.BlockerID, block.BlockedID).
		Attrs(block).FirstOrCreate(&block).Error; err != nil {
		return fmt.Errorf("student8 chặn teacher1: %w", err)
	}

	if err := s.seedDualRoleContacts(all, teacher, org, orgClass); err != nil {
		return err
	}

	log.Printf("Seeded teacher contacts around teacher1 (classes %q, %q): student6/7/8/9, parent2/3\n", orgClass.Name, personalClass.Name)
	return nil
}

// upsertContactsClass tạo lớp active KHÔNG khoá của teacher (khoá tự nhiên: tên + created_by); orgID nil = lớp cá nhân.
// Ép lại organization_id và trạng thái mỗi lần chạy để lớp luôn đúng vai trò trong demo dù QA có sửa tay.
func (s *Seeder) upsertContactsClass(name string, teacherID uuid.UUID, orgID *uuid.UUID) (model.Class, error) {
	start := demoToday().AddDate(0, 0, -7)
	class := model.Class{Name: name, Description: ptr("Lớp demo cho danh bạ nhắn tin của giáo viên."), Status: "active",
		MaxStudents: ptr(30), StartDate: &start, CreatedBy: &teacherID, OrganizationID: orgID}
	if err := s.db.Where("name = ? AND created_by = ?", name, teacherID).Attrs(class).FirstOrCreate(&class).Error; err != nil {
		return model.Class{}, fmt.Errorf("class %q: %w", name, err)
	}
	if err := s.db.Model(&model.Class{}).Where("id = ?", class.ID).
		Updates(map[string]any{"organization_id": orgID, "course_id": nil, "status": "active"}).Error; err != nil {
		return model.Class{}, fmt.Errorf("reset class %q: %w", name, err)
	}
	class.OrganizationID, class.CourseID, class.Status = orgID, nil, "active"
	return class, nil
}

// upsertContactLink tạo liên kết phụ huynh-con ACTIVE và ép can_contact_teachers về giá trị seed (Attrs chỉ áp khi TẠO MỚI).
func (s *Seeder) upsertContactLink(parent, child model.User, canContact bool) error {
	rel := model.ParentStudentRelation{
		ParentUserID: parent.ID, StudentUserID: child.ID, Relationship: model.RelationshipParent,
		Status: model.ParentStudentStatusActive, ConfirmedBy: ptr("system"), CanContactTeachers: canContact,
	}
	err := s.db.Where("parent_user_id = ? AND student_user_id = ?", parent.ID, child.ID).Attrs(rel).FirstOrCreate(&rel).Error
	if err != nil {
		return fmt.Errorf("link %s -> %s: %w", parent.Email, child.Email, err)
	}
	return s.db.Model(&model.ParentStudentRelation{}).
		Where("parent_user_id = ? AND student_user_id = ?", parent.ID, child.ID).
		Updates(map[string]any{"status": model.ParentStudentStatusActive, "can_contact_teachers": canContact}).Error
}

package seeds

import (
	"fmt"
	"log"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// Hai ca QA trên trình duyệt cho danh bạ nhắn tin (plan 261130 follow-up). Mật khẩu DemoPassword như mọi tài khoản demo.
//   - teacher3: vừa TEACHER vừa STUDENT (học viên trong lớp tổ chức của teacher1, đồng thời tự dạy lớp tổ chức riêng có
//     student6): đổi vai trò đang dùng thì hộp thoại tin nhắn và nhãn vai trò phải đổi theo;
//   - student10: một dòng GỘP trong danh bạ teacher1: học viên của lớp tổ chức VÀ phụ huynh (can_contact_teachers = true)
//     của student11, một học viên khác cùng lớp: hiện ở cả tab Học viên lẫn Phụ huynh.
var demoDualRoleContactUsers = []demoUserSpec{
	{Email: "teacher3@demo.com", UserName: "teacher3", FullName: "Đặng Thu Trang", SystemRole: "TEACHER",
		Bio:             "Giáo viên đồng thời là học viên trong lớp của teacher1 (tài khoản hai vai trò TEACHER + STUDENT).",
		Specialization:  "Thiết kế UI/UX",
		Education:       "Cử nhân Thiết kế Đồ hoạ - ĐH Mỹ thuật Công nghiệp",
		ExperienceYears: 4},
	{Email: "student10@demo.com", UserName: "student10", FullName: "Vũ Thị Lan", SystemRole: "STUDENT",
		Bio: "Học viên trong lớp của teacher1 và là phụ huynh của Đỗ Minh Quân (hai vai trò STUDENT + PARENT): một dòng gộp trong danh bạ."},
	{Email: "student11@demo.com", UserName: "student11", FullName: "Đỗ Minh Quân", SystemRole: "STUDENT",
		Bio: "Học viên lớp của teacher1; phụ huynh là student10 (cho phép liên hệ giáo viên)."},
}

// Tên lớp tổ chức do teacher3 tự dạy (khoá tự nhiên cùng created_by = teacher3).
const demoDualRoleOwnClassName = "Lớp UI/UX - Trung tâm ABC"

// seedDualRoleContacts dựng hai ca trên, gọi từ SeedDemoTeacherContacts (cần tổ chức demo và lớp tổ chức của teacher1).
// Idempotent: tra theo khoá tự nhiên, đặt lại trạng thái thành viên lớp và can_contact_teachers mỗi lần chạy.
func (s *Seeder) seedDualRoleContacts(users map[string]model.User, teacher1 model.User, org model.Organization, teacher1OrgClass model.Class) error {
	all, err := s.ensureDemoUsers(users, demoDualRoleContactUsers)
	if err != nil {
		return fmt.Errorf("dual-role contact users: %w", err)
	}
	teacher3, parentStudent, child := all["teacher3@demo.com"], all["student10@demo.com"], all["student11@demo.com"]
	if err := s.assignSystemRole(teacher3.ID, "STUDENT"); err != nil {
		return err
	}
	if err := s.assignSystemRole(parentStudent.ID, "PARENT"); err != nil {
		return err
	}
	if err := s.upsertTeacherProfile(teacher3.ID, demoDualRoleContactUsers[0]); err != nil {
		return err
	}

	ownClass, err := s.upsertContactsClass(demoDualRoleOwnClassName, teacher3.ID, &org.ID)
	if err != nil {
		return err
	}
	tc := model.TeacherClass{TeacherID: teacher3.ID, ClassID: ownClass.ID, Role: "primary"}
	if err := s.db.Where("teacher_id = ? AND class_id = ?", teacher3.ID, ownClass.ID).Attrs(tc).FirstOrCreate(&tc).Error; err != nil {
		return fmt.Errorf("assign teacher3 to own class: %w", err)
	}

	placements := []struct {
		student uuid.UUID
		class   model.Class
	}{
		{teacher3.ID, teacher1OrgClass}, // teacher3 học trong lớp của teacher1
		{all["student6@demo.com"].ID, ownClass},
		{parentStudent.ID, teacher1OrgClass},
		{child.ID, teacher1OrgClass},
	}
	for _, p := range placements {
		if err := s.activateClassMember(p.student, p.class); err != nil {
			return err
		}
	}
	if err := s.upsertContactLink(parentStudent, child, true); err != nil {
		return err
	}
	log.Printf("Seeded dual-role contacts: teacher3 (TEACHER+STUDENT of %s), student10 (STUDENT+PARENT of student11)\n", teacher1.Email)
	return nil
}

// activateClassMember thêm học viên vào lớp nếu chưa có và ép trạng thái active (QA có thể đã đổi tay).
func (s *Seeder) activateClassMember(studentID uuid.UUID, class model.Class) error {
	sc := model.StudentClass{StudentID: studentID, ClassID: class.ID, Status: "active", EnrolledAt: dateOrToday(class.StartDate)}
	if err := s.db.Where("student_id = ? AND class_id = ?", studentID, class.ID).Attrs(sc).FirstOrCreate(&sc).Error; err != nil {
		return fmt.Errorf("add %s to class %q: %w", studentID, class.Name, err)
	}
	if err := s.db.Model(&model.StudentClass{}).Where("student_id = ? AND class_id = ?", studentID, class.ID).
		Update("status", "active").Error; err != nil {
		return fmt.Errorf("reactivate %s in class %q: %w", studentID, class.Name, err)
	}
	return nil
}

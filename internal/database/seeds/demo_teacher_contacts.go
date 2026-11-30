package seeds

import (
	"fmt"
	"log"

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
	{Email: "parent2@demo.com", UserName: "parent2", FullName: "Ngô Văn Hùng", SystemRole: "PARENT",
		Bio: "Phụ huynh của Ngô Minh Khôi (cho phép liên hệ giáo viên)."},
	{Email: "parent3@demo.com", UserName: "parent3", FullName: "Lý Thị Hoa", SystemRole: "PARENT",
		Bio: "Phụ huynh của Lý Thanh Mai (đã tắt liên hệ giáo viên, nên không hiện trong danh bạ)."},
}

// SeedDemoTeacherContacts dựng các ca của danh bạ giáo viên quanh teacher1@demo.com, tất cả qua một lớp teacher1 dạy
// (student6..8 KHÔNG ghi danh khoá nào, chỉ học trong lớp, ca trước đây guard từ chối):
//   - student6 + parent2 (can_contact_teachers = true): hiện trong danh bạ, nhắn được;
//   - student7 + parent3 (can_contact_teachers = false): student7 hiện, parent3 bị ẩn;
//   - student8 đã chặn teacher1: hiện trong danh bạ nhưng nhắn không được.
//
// Phụ thuộc SeedDemoUsers và SeedDemoClasses (lớp của teacher1 phải có sẵn). Idempotent: tra theo khoá tự nhiên, và đặt lại
// can_contact_teachers mỗi lần chạy vì QA có thể đã bật/tắt tay.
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
	var class model.Class
	if err := s.db.Where("created_by = ? AND status <> 'archived'", teacher.ID).Order("created_at").First(&class).Error; err != nil {
		return fmt.Errorf("teacher1 chưa có lớp demo (chạy SeedDemoClasses trước): %w", err)
	}

	for _, email := range []string{"student6@demo.com", "student7@demo.com", "student8@demo.com"} {
		student := all[email]
		sc := model.StudentClass{StudentID: student.ID, ClassID: class.ID, Status: "active", EnrolledAt: dateOrToday(class.StartDate)}
		if err := s.db.Where("student_id = ? AND class_id = ?", student.ID, class.ID).Attrs(sc).FirstOrCreate(&sc).Error; err != nil {
			return fmt.Errorf("add %s to class: %w", email, err)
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

	log.Printf("Seeded teacher contacts around teacher1 (class %q): student6/7/8, parent2/3\n", class.Name)
	return nil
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

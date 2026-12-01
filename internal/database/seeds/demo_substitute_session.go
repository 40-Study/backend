package seeds

import (
	"fmt"
	"log"

	"study.com/v1/internal/model"
)

// Giảng viên dạy thay trong dữ liệu demo: teacher2 dạy thay một buổi của lớp do teacher1 dạy, để QA mở /me/timetable của teacher2
// thấy một buổi có teacher_role = substitute và kiểm tra chi tiết buổi, lối vào lớp, phòng trực tuyến.
const (
	demoSubstituteEmail = "teacher2@demo.com"
	demoSubstituteOwner = "teacher1@demo.com"
)

// seedDemoSubstituteSession gán teacher2 làm người dạy thay cho MỘT buổi sắp tới (từ ngày mai) của lớp teacher1 dạy.
// Chọn buổi chưa huỷ, chưa có người dạy thay và không trùng giờ với bất kỳ buổi nào teacher2 đang dạy. Idempotent: teacher2 đã
// có một buổi dạy thay từ hôm nay trở đi thì giữ nguyên, không đổi sang buổi khác. Chỉ ghi cột substitute_teacher_id của đúng
// một dòng, không xoá hay đổi dữ liệu khác.
func (s *Seeder) seedDemoSubstituteSession(users map[string]model.User) error {
	substitute, ok := users[demoSubstituteEmail]
	if !ok {
		return fmt.Errorf("teacher %s not found", demoSubstituteEmail)
	}
	owner, ok := users[demoSubstituteOwner]
	if !ok {
		return fmt.Errorf("teacher %s not found", demoSubstituteOwner)
	}
	today := demoToday().Format("2006-01-02")
	// Chỉ lớp demo của teacher1 (theo spec): DB dùng chung còn có lớp do QA tự tạo, không được đụng vào buổi của chúng.
	var classNames []string
	for _, spec := range demoClassSpecs() {
		if spec.TeacherEmail == demoSubstituteOwner {
			classNames = append(classNames, spec.Name)
		}
	}

	var existing int64
	if err := s.db.Model(&model.ClassSession{}).
		Where("substitute_teacher_id = ? AND date >= ?::date", substitute.ID, today).Count(&existing).Error; err != nil {
		return fmt.Errorf("failed to check substitute session: %w", err)
	}
	if existing > 0 {
		return nil
	}

	var picked []model.ClassSession
	err := s.db.Raw(`
SELECT cs.* FROM class_sessions cs
JOIN teacher_classes tc ON tc.class_id = cs.class_id AND tc.teacher_id = ?
JOIN classes c ON c.id = cs.class_id AND c.deleted_at IS NULL AND c.name IN ?
WHERE cs.deleted_at IS NULL AND cs.status = 'scheduled' AND cs.substitute_teacher_id IS NULL AND cs.date > ?::date
  AND NOT EXISTS (
    SELECT 1 FROM class_sessions o
    JOIN teacher_classes otc ON otc.class_id = o.class_id AND otc.teacher_id = ?
    WHERE o.deleted_at IS NULL AND o.status <> 'cancelled' AND o.date = cs.date
      AND o.start_time < cs.end_time AND o.end_time > cs.start_time)
ORDER BY cs.date, cs.start_time LIMIT 1`, owner.ID, classNames, today, substitute.ID).Scan(&picked).Error
	if err != nil {
		return fmt.Errorf("failed to pick substitute session: %w", err)
	}
	if len(picked) == 0 {
		// Không có buổi nào hợp: bỏ qua buổi dạy thay chứ không làm hỏng cả lần seed demo.
		log.Printf("Demo substitute session: không có buổi sắp tới của %s rảnh cho %s, bỏ qua\n", demoSubstituteOwner, demoSubstituteEmail)
		return nil
	}
	if err := s.db.Model(&model.ClassSession{}).Where("id = ?", picked[0].ID).
		Update("substitute_teacher_id", substitute.ID).Error; err != nil {
		return fmt.Errorf("failed to assign substitute teacher: %w", err)
	}
	log.Printf("Demo substitute session: %s dạy thay buổi %s (lớp %s, ngày %s)\n",
		demoSubstituteEmail, picked[0].ID, picked[0].ClassID, picked[0].Date.Format("2006-01-02"))
	return nil
}

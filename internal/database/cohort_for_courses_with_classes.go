package database

// cohort_for_courses_with_classes.go — luật "khoá tự học không có lớp": khoá có ít nhất một lớp chưa lưu trữ (draft, active) và chưa
// xoá thì đã vận hành theo lớp, nên phải là khoá theo lớp (delivery_mode = 'cohort'); trước khi có luật này mọi khoá cũ đều
// self_paced dù có lớp. Khoá theo lớp vẫn bán được khi còn lớp mở (xem course_delivery_gate.go).
//
// Idempotent: chỉ chạm khoá đang self_paced, nên chạy lại ở mỗi lần API khởi động không đổi gì (log 0 dòng). Không bao giờ đổi
// ngược cohort về self_paced, không đụng lớp hay ghi danh. Số khoá đã chuyển được ghi log để người vận hành đối chiếu.

import (
	"fmt"
	"log"

	"gorm.io/gorm"
)

const cohortForCoursesWithClassesSQL = `
	UPDATE courses c
	SET delivery_mode = 'cohort'
	WHERE c.delivery_mode = 'self_paced'
	  AND c.deleted_at IS NULL
	  AND EXISTS (
		SELECT 1 FROM classes cl
		WHERE cl.course_id = c.id AND cl.deleted_at IS NULL AND cl.status <> 'archived'
	  );
`

// runCohortForCoursesWithClasses gọi từ RunPostMigrations sau AutoMigrate (đã có cột courses.delivery_mode).
func runCohortForCoursesWithClasses(db *gorm.DB) error {
	res := db.Exec(cohortForCoursesWithClassesSQL)
	if res.Error != nil {
		return fmt.Errorf("post-migration %q failed: %w", "set delivery_mode cohort for courses with classes", res.Error)
	}
	log.Printf("post-migration: %d course(s) with non-archived classes set to delivery_mode=cohort", res.RowsAffected)
	return nil
}

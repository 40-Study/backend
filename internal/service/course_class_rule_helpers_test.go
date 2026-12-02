package service

import (
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// markCohort đặt khoá thành khoá theo lớp: chỉ khoá cohort mới có lớp (course_class_rules.go).
func markCohort(t *testing.T, db *gorm.DB, c model.Course) model.Course {
	t.Helper()
	if err := db.Model(&model.Course{}).Where("id = ?", c.ID).Update("delivery_mode", model.CourseDeliveryModeCohort).Error; err != nil {
		t.Fatalf("đặt khoá cohort: %v", err)
	}
	c.DeliveryMode = model.CourseDeliveryModeCohort
	return c
}

// enrollInCourse ghi danh học viên vào khoá: lịch của học viên chỉ hiện lớp của khoá mà họ còn ghi danh.
func enrollInCourse(t *testing.T, db *gorm.DB, userID, courseID uuid.UUID) {
	t.Helper()
	if err := db.Create(&model.Enrollment{UserID: userID, CourseID: courseID}).Error; err != nil {
		t.Fatalf("ghi danh vào khoá: %v", err)
	}
}

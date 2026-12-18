package service

// Test tích hợp Postgres THẬT cho giới hạn tín dụng theo thời gian thực của tiến độ video:
// cột ngân sách được ghi/đọc đúng qua repository, request tay không chốt hoàn thành, còn người
// xem thật vẫn hoàn thành bài. Dữ liệu nằm trong schema tạm của pgtest, bị DROP khi test xong.

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestProgressWallClock_Postgres_RequestTayKhongChotHoanThanhNguoiXemThatThi(t *testing.T) {
	db := isolatedAPISchema(t)
	ctx := context.Background()
	s := uuid.NewString()[:8]

	teacher := model.User{Email: "wc-teacher-" + s + "@40study.test", PasswordHash: "x", UserName: "wc-t-" + s}
	student := model.User{Email: "wc-student-" + s + "@40study.test", PasswordHash: "x", UserName: "wc-s-" + s}
	for _, u := range []*model.User{&teacher, &student} {
		if err := db.Create(u).Error; err != nil {
			t.Fatalf("tạo user: %v", err)
		}
	}
	course := model.Course{InstructorID: teacher.ID, Title: "WC " + s, Slug: "wc-" + s, Price: decimal.Zero, Status: "published"}
	if err := db.Create(&course).Error; err != nil {
		t.Fatalf("tạo course: %v", err)
	}
	sec := model.Section{CourseID: course.ID, Title: "Chương 1", DisplayOrder: 1}
	if err := db.Create(&sec).Error; err != nil {
		t.Fatalf("tạo section: %v", err)
	}
	lessons := make([]model.Lesson, 2)
	for i := range lessons {
		lessons[i] = model.Lesson{SectionID: sec.ID, Title: "Bài", DisplayOrder: i + 1, IsMandatory: true}
		if err := db.Create(&lessons[i]).Error; err != nil {
			t.Fatalf("tạo lesson: %v", err)
		}
		url := "https://interactive-examples.mdn.mozilla.net/media/cc0-videos/flower.mp4"
		content := model.LessonContent{LessonID: lessons[i].ID, Type: "video", VideoURL: &url, Duration: 600, IsMandatory: true, DisplayOrder: 1}
		if err := db.Create(&content).Error; err != nil {
			t.Fatalf("tạo content: %v", err)
		}
	}

	svc := NewEnrollmentService(repository.NewEnrollmentRepository(db), repository.NewCourseRepository(db),
		repository.NewLessonRepository(db), repository.NewVideoUploadRepository(db))
	now := time.Now().Truncate(time.Millisecond)
	svc.clock = func() time.Time { return now }
	if _, err := svc.Enroll(ctx, student.ID, course.ID); err != nil {
		t.Fatalf("enroll: %v", err)
	}

	// Request tay phủ cả video 600s: chỉ được ngân sách ban đầu, không completed.
	forgedLesson := lessons[0].ID
	pos := 600
	res, err := svc.UpdateLessonProgress(ctx, student.ID, forgedLesson, dto.UpdateLessonProgressDTO{
		PositionSeconds: &pos,
		PlayedRanges:    dto.PlayedRangesDTO{{Start: 0, End: 600}},
	}, false)
	if err != nil {
		t.Fatalf("request tay: %v", err)
	}
	if res.Status == "completed" || res.WatchedSeconds > int(initialProgressCreditSeconds) {
		t.Fatalf("request tay: status=%q watched=%d, không được completed và <= %v giây", res.Status, res.WatchedSeconds, initialProgressCreditSeconds)
	}
	for i := 0; i < 5; i++ { // gửi lại ngay nhiều lần cũng không cộng thêm
		if res, err = svc.UpdateLessonProgress(ctx, student.ID, forgedLesson, dto.UpdateLessonProgressDTO{
			PlayedRanges: dto.PlayedRangesDTO{{Start: 0, End: 600}},
		}, false); err != nil {
			t.Fatalf("request tay lần %d: %v", i+2, err)
		}
	}
	if res.Status == "completed" || res.WatchedSeconds > int(initialProgressCreditSeconds) {
		t.Fatalf("gửi lặp: status=%q watched=%d", res.Status, res.WatchedSeconds)
	}
	var row model.LessonProgress
	if err := db.Where("user_id = ? AND lesson_id = ?", student.ID, forgedLesson).First(&row).Error; err != nil {
		t.Fatalf("đọc lesson_progress: %v", err)
	}
	if row.ProgressCreditedAt == nil || row.ProgressCreditSeconds < 0 {
		t.Fatalf("mốc/ngân sách không được lưu: at=%v credit=%v", row.ProgressCreditedAt, row.ProgressCreditSeconds)
	}

	// Người xem thật ở 2x, heartbeat 10s: 27 nhịp × 20s = 540s >= 90% của 600s -> completed.
	watchLesson := lessons[1].ID
	start := 0.0
	for i := 0; i < 27; i++ {
		now = now.Add(10 * time.Second)
		if res, err = svc.UpdateLessonProgress(ctx, student.ID, watchLesson, dto.UpdateLessonProgressDTO{
			PlayedRanges: dto.PlayedRangesDTO{{Start: start, End: start + 20}},
		}, false); err != nil {
			t.Fatalf("heartbeat %d: %v", i+1, err)
		}
		start += 20
	}
	if res.Status != "completed" || res.WatchedSeconds != 540 {
		t.Fatalf("người xem thật: status=%q watched=%d, muốn completed/540", res.Status, res.WatchedSeconds)
	}
}

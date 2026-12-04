package service

// grade_publish_notifier.go: báo học viên (và phụ huynh được xem điểm) khi giảng viên CHỐT một điểm (grades.is_final
// chuyển false -> true). Điểm chưa chốt không lộ cho học viên / phụ huynh nên chỉ lúc chốt họ mới biết có điểm.
//
// Gửi thông báo là việc PHỤ: lỗi chỉ ghi log, không làm hỏng thao tác chốt điểm đã thành công.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// gradePublishNotifier: phần GradeService cần để báo điểm đã chốt (nil = không báo, như test không dựng).
type gradePublishNotifier interface {
	NotifyGradesPublished(ctx context.Context, grades []model.Grade)
}

// GradePublishNotifier gửi thông báo in-app + realtime/push cho học viên và phụ huynh.
type GradePublishNotifier struct {
	notifier NotificationServiceInterface
	parents  *ParentActivityNotifier
}

func NewGradePublishNotifier(notifier NotificationServiceInterface, parents *ParentActivityNotifier) *GradePublishNotifier {
	return &GradePublishNotifier{notifier: notifier, parents: parents}
}

// WithGradeNotifier gắn nơi báo điểm đã chốt (setter để không đổi chữ ký NewGradeService).
func (s *GradeService) WithGradeNotifier(n gradePublishNotifier) *GradeService {
	s.publisher = n
	return s
}

// notifyGradesPublished gọi SAU khi transaction chốt điểm đã commit.
func (s *GradeService) notifyGradesPublished(ctx context.Context, grades []model.Grade) {
	if s.publisher == nil || len(grades) == 0 {
		return
	}
	s.publisher.NotifyGradesPublished(ctx, grades)
}

func gradeScoreText(g *model.Grade) string {
	return fmt.Sprintf("%s/%s", g.Score.String(), g.MaxScore.String())
}

func gradeNoticeData(g *model.Grade) childNoticeData {
	return childNoticeData{ClassID: &g.ClassID, GradeID: &g.ID, AssignmentID: g.AssignmentID, GradeTitle: g.Title}
}

func (n *GradePublishNotifier) NotifyGradesPublished(ctx context.Context, grades []model.Grade) {
	if n == nil || n.notifier == nil {
		return
	}
	for i := range grades {
		g := &grades[i]
		d := gradeNoticeData(g)
		raw, err := json.Marshal(map[string]any{"grade_id": g.ID, "class_id": g.ClassID, "assignment_id": g.AssignmentID,
			"title": g.Title, "score": g.Score, "max_score": g.MaxScore})
		if err != nil {
			continue
		}
		refType := "grade"
		if err := n.notifier.SendNotification(dto.CreateNotificationDTO{
			Title:            "Đã có điểm: " + g.Title,
			Content:          fmt.Sprintf("Giáo viên đã chốt điểm \"%s\": %s.", g.Title, gradeScoreText(g)),
			NotificationType: model.NotificationTypeGradePublished,
			ReferenceType:    &refType, ReferenceID: &g.ID, UserIDs: []uuid.UUID{g.StudentID}, Data: raw,
		}); err != nil {
			log.Printf("[WARN] grade published notice for student %s: %v", g.StudentID, err)
		}
		if n.parents != nil {
			n.parents.send(ctx, g.StudentID, func(r model.ParentStudentRelation) bool { return r.CanViewGrades },
				func(name string) (string, string, string, childNoticeData) {
					return model.NotificationTypeChildGradePublished, "Con có điểm mới",
						fmt.Sprintf("%s vừa có điểm \"%s\": %s.", name, g.Title, gradeScoreText(g)), d
				})
		}
	}
}

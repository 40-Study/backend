package service

// assignment_manage_publish_notify.go: báo học viên đang học lớp khi giảng viên công bố bài tập của lớp ("Bài tập mới" kèm
// hạn nộp). Bản ghi in-app + realtime/push đi qua NotificationService như các thông báo bài tập khác.

import (
	"context"
	"fmt"
	"log"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// OnAssignmentPublished gọi SAU khi bài vừa được công bố (từ chưa công bố sang đã công bố). Chỉ bài gắn trực tiếp vào lớp:
// bài của phiên livestream đã được phát thẳng vào phòng live. Lỗi chỉ ghi log, việc công bố đã xong.
func (s *AssignmentManageService) OnAssignmentPublished(ctx context.Context, a *model.Assignment) {
	if a == nil || a.ClassID == nil {
		return
	}
	students, err := s.repo.ActiveMemberIDs(ctx, *a.ClassID, nil)
	if err != nil {
		log.Printf("[assignment-manage] học viên lớp %s: %v", *a.ClassID, err)
		return
	}
	content := fmt.Sprintf("Giáo viên vừa giao bài \"%s\".", a.Title)
	if a.StartTime != nil && a.StartTime.After(s.now()) {
		content += " Bắt đầu lúc " + vnTime(*a.StartTime) + "."
	}
	if a.EndTime != nil {
		content += " Hạn nộp: " + vnTime(*a.EndTime) + "."
	}
	s.notify(dto.CreateNotificationDTO{Title: "Bài tập mới", Content: content, NotificationType: model.NotificationTypeAssignmentPublished,
		ReferenceType: assignmentRefType(), ReferenceID: &a.ID, UserIDs: students,
		Data: mustJSON(map[string]any{"assignment_id": a.ID, "class_id": *a.ClassID, "start_time": utcPtr(a.StartTime), "end_time": utcPtr(a.EndTime)})})
}

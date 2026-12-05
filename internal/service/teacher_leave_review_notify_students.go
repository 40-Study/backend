package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// notifyClassOfSubstitute báo học viên đang học lớp và phụ huynh đang liên kết với họ rằng buổi học có người dạy thay. Chỉ gọi
// khi duyệt đơn thật sự đổi class_sessions.substitute_teacher_id. Lỗi đọc/gửi chỉ ghi log: đơn và buổi đã lưu, lịch học viên
// vẫn hiện đúng người dạy.
func (s *TeacherLeaveReviewService) notifyClassOfSubstitute(ctx context.Context, r *dto.TeacherLeaveRequestDTO) {
	if s.notifier == nil || r.SubstituteTeacherID == nil {
		return
	}
	students, parents, err := s.repo.ClassStudentAndParentIDs(ctx, r.ClassID)
	if err != nil {
		log.Printf("[TeacherLeave] đọc học viên/phụ huynh lớp %s để báo đổi người dạy: %v", r.ClassID, err)
		return
	}
	teacher := r.TeacherName
	if teacher == "" {
		teacher = "giảng viên phụ trách"
	}
	substitute := "một giảng viên khác"
	if r.SubstituteTeacherName != nil && *r.SubstituteTeacherName != "" {
		substitute = *r.SubstituteTeacherName
	}
	when := fmt.Sprintf("%s (Buổi %d, %s %s-%s)", r.ClassName, r.SessionNumber, r.SessionDate, r.StartTime, r.EndTime)
	data := substituteNoticeData(r)
	ref := "class_session"
	send := func(userIDs []uuid.UUID, title, content, typ string) {
		if len(userIDs) == 0 {
			return
		}
		if err := s.notifier.SendNotification(dto.CreateNotificationDTO{
			Title: title, Content: content, NotificationType: typ,
			ReferenceType: &ref, ReferenceID: &r.SessionID, UserIDs: userIDs, Data: data,
		}); err != nil {
			log.Printf("[TeacherLeave] gửi thông báo đổi người dạy buổi %s (%s): %v", r.SessionID, typ, err)
		}
	}
	send(students, "Buổi học đổi người dạy",
		fmt.Sprintf("Buổi %s sẽ do %s dạy thay %s.", when, substitute, teacher), model.NotificationTypeSessionSubstituteChanged)
	send(parents, "Buổi học của con đổi người dạy",
		fmt.Sprintf("Buổi %s của con sẽ do %s dạy thay %s.", when, substitute, teacher), model.NotificationTypeChildSubstituteChanged)
}

// substituteNoticeData: client mở thẳng buổi/lớp mà không phải parse Content (không có id đơn: học viên không đọc được đơn của giảng viên).
func substituteNoticeData(r *dto.TeacherLeaveRequestDTO) json.RawMessage {
	raw, err := json.Marshal(struct {
		SessionID           uuid.UUID  `json:"session_id"`
		ClassID             uuid.UUID  `json:"class_id"`
		SubstituteTeacherID *uuid.UUID `json:"substitute_teacher_id"`
	}{r.SessionID, r.ClassID, r.SubstituteTeacherID})
	if err != nil {
		log.Printf("[TeacherLeave] marshal data đổi người dạy buổi %s: %v", r.SessionID, err)
		return nil
	}
	return raw
}

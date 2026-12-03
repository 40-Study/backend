package service

import (
	"encoding/json"
	"fmt"
	"log"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// Thông báo kết quả duyệt đơn xin nghỉ. Lỗi gửi chỉ ghi log: đơn đã lưu, người nhận vẫn thấy trạng thái mới trong danh sách.

func leaveRef() *string {
	ref := "teacher_leave_request"
	return &ref
}

// notifyDecision: người xin nghỉ luôn nhận kết quả; khi duyệt có người dạy thay thì người đó nhận thông báo được giao buổi.
func (s *TeacherLeaveReviewService) notifyDecision(r *dto.TeacherLeaveRequestDTO, approved bool) {
	if s.notifier == nil {
		return
	}
	when := fmt.Sprintf("%s (Buổi %d, %s %s-%s)", r.ClassName, r.SessionNumber, r.SessionDate, r.StartTime, r.EndTime)
	title, typ, content := "Đơn xin nghỉ bị từ chối", model.NotificationTypeTeacherLeaveRejected, "Đơn xin nghỉ buổi "+when+" đã bị từ chối."
	if approved {
		title, typ, content = "Đơn xin nghỉ đã được duyệt", model.NotificationTypeTeacherLeaveApproved, "Đơn xin nghỉ buổi "+when+" đã được duyệt."
		if r.SubstituteTeacherName != nil {
			content += " Người dạy thay: " + *r.SubstituteTeacherName + "."
		}
	}
	if r.ReviewNote != nil {
		content += " Ghi chú: " + *r.ReviewNote
	}
	data := leaveNoticeData(r)
	if err := s.notifier.SendNotification(dto.CreateNotificationDTO{
		Title: title, Content: content, NotificationType: typ,
		ReferenceType: leaveRef(), ReferenceID: &r.ID, UserIDs: []uuid.UUID{r.TeacherID}, Data: data,
	}); err != nil {
		log.Printf("[TeacherLeave] gửi thông báo kết quả đơn %s: %v", r.ID, err)
	}
	if !approved || r.SubstituteTeacherID == nil {
		return
	}
	teacher := r.TeacherName
	if teacher == "" {
		teacher = "Một giảng viên"
	}
	if err := s.notifier.SendNotification(dto.CreateNotificationDTO{
		Title: "Bạn được giao dạy thay", Content: fmt.Sprintf("Bạn dạy thay %s buổi %s.", teacher, when),
		NotificationType: model.NotificationTypeSubstituteAssigned,
		ReferenceType:    leaveRef(), ReferenceID: &r.ID, UserIDs: []uuid.UUID{*r.SubstituteTeacherID}, Data: data,
	}); err != nil {
		log.Printf("[TeacherLeave] gửi thông báo dạy thay đơn %s: %v", r.ID, err)
	}
}

// leaveNoticeData: client mở thẳng buổi/lớp/đơn mà không phải parse Content. Lỗi marshal (không thể với struct cố định) thì gửi không kèm data.
func leaveNoticeData(r *dto.TeacherLeaveRequestDTO) json.RawMessage {
	raw, err := json.Marshal(struct {
		RequestID uuid.UUID `json:"request_id"`
		SessionID uuid.UUID `json:"session_id"`
		ClassID   uuid.UUID `json:"class_id"`
	}{r.ID, r.SessionID, r.ClassID})
	if err != nil {
		log.Printf("[TeacherLeave] marshal data đơn %s: %v", r.ID, err)
		return nil
	}
	return raw
}

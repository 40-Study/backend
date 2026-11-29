package service

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// Phần phụ của AbsenceRequestService: ánh xạ lỗi quyền lớp, thông báo, dựng DTO.

// classAccessErr: lỗi quyền lớp (sentinel của class_access.go) -> KnownError để handler trả đúng mã.
func classAccessErr(err error) error {
	switch {
	case errors.Is(err, ErrClassNotFound):
		return apperr.NotFound("Không tìm thấy lớp học.")
	case errors.Is(err, ErrNotClassTeacher):
		return apperr.ForbiddenCode("ERR_FORBIDDEN", "Chỉ giảng viên của lớp mới duyệt được đơn xin phép.")
	case errors.Is(err, ErrClassArchived):
		return apperr.ConflictCode("ERR_CLASS_ARCHIVED", "Lớp đã lưu trữ, chỉ được xem.")
	}
	return err
}

func absenceRef() *string {
	ref := "absence_request"
	return &ref
}

// notifyTeachers: lỗi gửi thông báo chỉ ghi log — đơn đã lưu, giảng viên vẫn thấy trong danh sách chờ duyệt.
func (s *AbsenceRequestService) notifyTeachers(ctx context.Context, r *dto.AbsenceRequestDTO) {
	if s.notifier == nil {
		return
	}
	teachers, err := s.repo(s.db).ClassTeacherIDs(ctx, r.ClassID)
	if err != nil || len(teachers) == 0 {
		if err != nil {
			log.Printf("[AbsenceRequest] không đọc được giảng viên lớp %s: %v", r.ClassID, err)
		}
		return
	}
	err = s.notifier.SendNotification(dto.CreateNotificationDTO{
		Title:            "Đơn xin phép vắng mới",
		Content:          fmt.Sprintf("Phụ huynh %s xin phép cho %s vắng %s (Buổi %d, %s).", r.ParentName, r.StudentName, r.ClassName, r.SessionNumber, r.SessionDate),
		NotificationType: model.NotificationTypeAbsenceRequestCreated,
		ReferenceType:    absenceRef(), ReferenceID: &r.ID, UserIDs: teachers,
	})
	if err != nil {
		log.Printf("[AbsenceRequest] gửi thông báo đơn %s cho giảng viên: %v", r.ID, err)
	}
}

func (s *AbsenceRequestService) notifyParent(r *dto.AbsenceRequestDTO, approved bool) {
	if s.notifier == nil {
		return
	}
	title, typ, verb := "Đơn xin phép bị từ chối", model.NotificationTypeAbsenceRequestRejected, "đã bị từ chối"
	if approved {
		title, typ, verb = "Đơn xin phép đã được duyệt", model.NotificationTypeAbsenceRequestApproved, "đã được duyệt"
	}
	content := fmt.Sprintf("Đơn xin phép cho %s vắng %s (Buổi %d, %s) %s.", r.StudentName, r.ClassName, r.SessionNumber, r.SessionDate, verb)
	if r.ReviewNote != nil {
		content += " Ghi chú của giảng viên: " + *r.ReviewNote
	}
	err := s.notifier.SendNotification(dto.CreateNotificationDTO{
		Title: title, Content: content, NotificationType: typ,
		ReferenceType: absenceRef(), ReferenceID: &r.ID, UserIDs: []uuid.UUID{r.ParentID},
	})
	if err != nil {
		log.Printf("[AbsenceRequest] gửi thông báo đơn %s cho phụ huynh: %v", r.ID, err)
	}
}

func absenceUserName(u model.User) string {
	if u.FullName != nil && *u.FullName != "" {
		return *u.FullName
	}
	return u.UserName
}

func toAbsenceRequestDTO(r *model.AbsenceRequest) dto.AbsenceRequestDTO {
	return dto.AbsenceRequestDTO{
		ID: r.ID, StudentID: r.StudentUserID, StudentName: absenceUserName(r.Student), ParentID: r.ParentUserID, ParentName: absenceUserName(r.Parent),
		SessionID: r.SessionID, ClassID: r.Session.ClassID, ClassName: r.Session.Class.Name, SessionNumber: r.Session.SessionNumber,
		SessionDate: r.Session.Date.Format("2006-01-02"), StartTime: string(r.Session.StartTime), EndTime: string(r.Session.EndTime),
		Reason: r.Reason, Status: r.Status, ReviewNote: r.ReviewNote, ReviewedBy: r.ReviewedBy, ReviewedAt: r.ReviewedAt, CreatedAt: r.CreatedAt,
	}
}

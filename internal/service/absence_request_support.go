package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// Phần phụ của AbsenceRequestService: ánh xạ lỗi quyền lớp, thông báo, dựng DTO.

// activeRequestConflict: INSERT bị unique index từ chối -> đã có đơn còn hiệu lực. Chỉ đọc để chọn mã lỗi; lỗi đọc thì
// trả mã trùng chung (vẫn là 409 đúng nghĩa).
func (s *AbsenceRequestService) activeRequestConflict(ctx context.Context, childID, sessionID uuid.UUID) error {
	approved, err := s.repo(s.db).HasRequestWithStatus(ctx, childID, sessionID, model.AbsenceRequestApproved)
	if err != nil {
		log.Printf("[AbsenceRequest] đọc đơn đã duyệt của %s / buổi %s: %v", childID, sessionID, err)
	}
	if approved {
		return apperr.ConflictCode(ErrAbsenceAlreadyApprovedCode, "Buổi học này đã được giảng viên cho phép vắng.")
	}
	return errAbsenceDuplicate
}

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
	content := fmt.Sprintf("Phụ huynh %s xin phép cho %s vắng %s (Buổi %d, %s).", r.ParentName, r.StudentName, r.ClassName, r.SessionNumber, r.SessionDate)
	if r.RequesterRole == model.AbsenceRequesterStudent {
		content = fmt.Sprintf("Học sinh %s tự xin phép vắng %s (Buổi %d, %s).", r.StudentName, r.ClassName, r.SessionNumber, r.SessionDate)
	}
	err = s.notifier.SendNotification(dto.CreateNotificationDTO{
		Title:            "Đơn xin phép vắng mới",
		Content:          content,
		NotificationType: model.NotificationTypeAbsenceRequestCreated,
		ReferenceType:    absenceRef(), ReferenceID: &r.ID, UserIDs: teachers, Data: absenceNoticeData(r),
	})
	if err != nil {
		log.Printf("[AbsenceRequest] gửi thông báo đơn %s cho giảng viên: %v", r.ID, err)
	}
}

// linkedParentIDs: phụ huynh đang liên kết (active) với học sinh. Lỗi đọc chỉ ghi log (thông báo không được làm hỏng thao tác).
func (s *AbsenceRequestService) linkedParentIDs(ctx context.Context, studentID uuid.UUID) []uuid.UUID {
	if s.links == nil {
		return nil
	}
	rels, err := s.links.GetParentsByStudentID(ctx, studentID)
	if err != nil {
		log.Printf("[AbsenceRequest] không đọc được phụ huynh của %s: %v", studentID, err)
		return nil
	}
	ids := make([]uuid.UUID, 0, len(rels))
	seen := map[uuid.UUID]bool{}
	for _, rel := range rels {
		if !seen[rel.ParentUserID] {
			seen[rel.ParentUserID] = true
			ids = append(ids, rel.ParentUserID)
		}
	}
	return ids
}

// notifyParentsOfStudentRequest: học sinh tự gửi đơn -> phụ huynh đang liên kết chỉ được BÁO (không có nút từ chối);
// giảng viên lớp vẫn là người duyệt. Không có phụ huynh thì thôi.
func (s *AbsenceRequestService) notifyParentsOfStudentRequest(ctx context.Context, r *dto.AbsenceRequestDTO) {
	if s.notifier == nil {
		return
	}
	parents := s.linkedParentIDs(ctx, r.StudentID)
	if len(parents) == 0 {
		return
	}
	err := s.notifier.SendNotification(dto.CreateNotificationDTO{
		Title: "Con đã gửi đơn xin phép vắng",
		Content: fmt.Sprintf("%s đã tự xin phép vắng %s (Buổi %d, %s). Lý do: %s. Giảng viên lớp sẽ duyệt đơn.",
			r.StudentName, r.ClassName, r.SessionNumber, r.SessionDate, r.Reason),
		NotificationType: model.NotificationTypeChildAbsenceRequested,
		ReferenceType:    absenceRef(), ReferenceID: &r.ID, UserIDs: parents, Data: absenceNoticeData(r),
	})
	if err != nil {
		log.Printf("[AbsenceRequest] gửi thông báo đơn %s cho phụ huynh: %v", r.ID, err)
	}
}

// notifyReviewResult: kết quả duyệt/từ chối gửi phụ huynh đang liên kết (gồm phụ huynh gửi đơn nếu còn liên kết) và chính
// học sinh, mỗi phía một câu riêng.
func (s *AbsenceRequestService) notifyReviewResult(ctx context.Context, r *dto.AbsenceRequestDTO, approved bool) {
	if s.notifier == nil {
		return
	}
	title, typ, verb := "Đơn xin phép bị từ chối", model.NotificationTypeAbsenceRequestRejected, "đã bị từ chối"
	if approved {
		title, typ, verb = "Đơn xin phép đã được duyệt", model.NotificationTypeAbsenceRequestApproved, "đã được duyệt"
	}
	note := ""
	if r.ReviewNote != nil {
		note = " Ghi chú của giảng viên: " + *r.ReviewNote
	}
	send := func(userIDs []uuid.UUID, content, who string) {
		if len(userIDs) == 0 {
			return
		}
		err := s.notifier.SendNotification(dto.CreateNotificationDTO{
			Title: title, Content: content + note, NotificationType: typ,
			ReferenceType: absenceRef(), ReferenceID: &r.ID, UserIDs: userIDs, Data: absenceNoticeData(r),
		})
		if err != nil {
			log.Printf("[AbsenceRequest] gửi thông báo đơn %s cho %s: %v", r.ID, who, err)
		}
	}
	send(s.linkedParentIDs(ctx, r.StudentID),
		fmt.Sprintf("Đơn xin phép cho %s vắng %s (Buổi %d, %s) %s.", r.StudentName, r.ClassName, r.SessionNumber, r.SessionDate, verb), "phụ huynh")
	send([]uuid.UUID{r.StudentID},
		fmt.Sprintf("Đơn xin phép vắng %s (Buổi %d, %s) của bạn %s.", r.ClassName, r.SessionNumber, r.SessionDate, verb), "học sinh")
}

// absenceNoticeData (lane BE-TRACK, cột notifications.data): client dựng link tới con / buổi học / đơn mà không phải parse
// Content. Marshal struct cố định không thể lỗi; lỡ lỗi thì gửi thông báo không kèm data thay vì bỏ thông báo.
func absenceNoticeData(r *dto.AbsenceRequestDTO) json.RawMessage {
	raw, err := json.Marshal(struct {
		ChildID   uuid.UUID `json:"child_id"`
		ChildName string    `json:"child_name"`
		SessionID uuid.UUID `json:"session_id"`
		RequestID uuid.UUID `json:"request_id"`
	}{r.StudentID, r.StudentName, r.SessionID, r.ID})
	if err != nil {
		log.Printf("[AbsenceRequest] marshal data đơn %s: %v", r.ID, err)
		return nil
	}
	return raw
}

func absenceUserName(u model.User) string {
	if u.FullName != nil && *u.FullName != "" {
		return *u.FullName
	}
	return u.UserName
}

// absenceOptionalUserName: như absenceUserName, nil (đơn học sinh tự gửi không có phụ huynh) -> "".
func absenceOptionalUserName(u *model.User) string {
	if u == nil {
		return ""
	}
	return absenceUserName(*u)
}

func toAbsenceRequestDTO(r *model.AbsenceRequest) dto.AbsenceRequestDTO {
	role := r.RequesterRole
	if role == "" {
		role = model.AbsenceRequesterParent
	}
	requester := r.Requester
	if requester == nil {
		requester = r.Parent // dòng backend bản cũ ghi, chưa backfill requester_user_id
	}
	return dto.AbsenceRequestDTO{
		ID: r.ID, StudentID: r.StudentUserID, StudentName: absenceUserName(r.Student), ParentID: r.ParentUserID, ParentName: absenceOptionalUserName(r.Parent),
		RequesterID: r.RequesterID(), RequesterRole: role, RequesterName: absenceOptionalUserName(requester),
		SessionID: r.SessionID, ClassID: r.Session.ClassID, ClassName: r.Session.Class.Name, SessionNumber: r.Session.SessionNumber,
		SessionDate: r.Session.Date.Format("2006-01-02"), StartTime: string(r.Session.StartTime), EndTime: string(r.Session.EndTime),
		Reason: r.Reason, Status: r.Status, ReviewNote: r.ReviewNote, ReviewedBy: r.ReviewedBy, ReviewedAt: r.ReviewedAt, CreatedAt: r.CreatedAt,
	}
}

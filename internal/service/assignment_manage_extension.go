package service

// assignment_manage_extension.go: gia hạn từng học viên (bảng extension_requests có từ trước nhưng chưa có API nào) và báo
// phụ huynh khi bài quá hạn mà con chưa nộp.
//
// Hiệu lực khi nộp bài (SubmissionService.Submit): hạn của học viên = max(end_time, approved_until muộn nhất đã duyệt). Gia
// hạn cả lớp (Extend) chỉ đổi end_time nên gia hạn riêng MUỘN HƠN hạn mới của lớp vẫn giữ hiệu lực (quyết định PO 04/12).
// Gia hạn riêng còn hiệu lực cũng cho nộp khi bài đã đóng sớm.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

const (
	// extensionMaxAfterDue: hạn xin gia hạn tối đa 30 ngày sau hạn nộp của bài.
	extensionMaxAfterDue = 30 * 24 * time.Hour
	// overdueParentLookback: job chỉ xét bài quá hạn trong 7 ngày gần nhất (bản đầu chạy không báo dồn bài cũ).
	overdueParentLookback = 7 * 24 * time.Hour
	overdueParentBatch    = 500
	overdueParentJobName  = "assignment_overdue_parent"
)

var (
	errExtensionExists      = apperr.ConflictCode("EXTENSION_REQUEST_EXISTS", "Bạn đã có một yêu cầu gia hạn đang chờ duyệt cho bài này.")
	errExtensionNotPending  = apperr.ConflictCode("EXTENSION_REQUEST_NOT_PENDING", "Yêu cầu gia hạn đã được xử lý.")
	errExtensionNotFound    = apperr.NotFound("Không tìm thấy yêu cầu gia hạn.")
	errExtensionNoDeadline  = apperr.ConflictCode("ASSIGNMENT_NO_DEADLINE", "Bài tập không có hạn nộp nên không cần gia hạn.")
	errExtensionUntil       = apperr.BadRequestCode("EXTENSION_UNTIL_INVALID", "Hạn mới phải sau hạn nộp hiện tại và ở tương lai.")
	errExtensionTooLong     = apperr.BadRequestCode("EXTENSION_TOO_LONG", "Chỉ xin gia hạn tối đa 30 ngày sau hạn nộp.")
	errExtensionNotStudent  = apperr.ForbiddenCode("ERR_FORBIDDEN", "Chỉ học viên đang học lớp mới xin gia hạn được.")
	errExtensionReasonEmpty = apperr.BadRequestCode("ERR_VALIDATION", "Lý do xin gia hạn không được để trống.")
	errExtensionStatus      = apperr.BadRequestCode("ERR_INVALID_STATUS", "status phải là pending, approved hoặc rejected.")
)

func extensionRefType() *string {
	ref := "extension_request"
	return &ref
}

func toExtensionDTO(er model.ExtensionRequest, name string) dto.ExtensionRequestDTO {
	return dto.ExtensionRequestDTO{ID: er.ID, AssignmentID: er.AssignmentID, StudentID: er.StudentID, StudentName: name, Reason: er.Reason,
		RequestedDays: er.RequestedDays, RequestedUntil: utcPtr(er.RequestedUntil), Status: string(er.Status), ReviewedBy: er.ReviewedBy,
		ReviewedAt: utcPtr(er.ReviewedAt), ReviewNote: er.ReviewNote, ApprovedUntil: utcPtr(er.ApprovedUntil), CreatedAt: er.CreatedAt.UTC()}
}

// CreateExtensionRequest: học viên đang học lớp xin gia hạn bài đã công bố có hạn nộp. Mỗi học viên một yêu cầu đang chờ cho
// mỗi bài.
func (s *AssignmentManageService) CreateExtensionRequest(ctx context.Context, assignmentID, studentID uuid.UUID, req dto.CreateExtensionRequestDTO) (*dto.ExtensionRequestDTO, error) {
	view, err := s.assignments.CanView(ctx, assignmentID, studentID, false)
	if err != nil {
		return nil, err
	}
	if !view {
		return nil, errManageAssignmentNotFound
	}
	a, err := s.assignments.repo.GetByID(ctx, assignmentID)
	if err != nil {
		return nil, err
	}
	if a == nil || !a.IsPublished {
		return nil, errManageAssignmentNotFound
	}
	classID, err := s.repo.AssignmentClassID(ctx, assignmentID)
	if err != nil {
		return nil, err
	}
	if classID == nil {
		return nil, errExtensionNotStudent
	}
	member, err := s.repo.ActiveMemberIDs(ctx, *classID, []uuid.UUID{studentID})
	if err != nil {
		return nil, err
	}
	if len(member) == 0 {
		return nil, errExtensionNotStudent
	}
	if a.EndTime == nil {
		return nil, errExtensionNoDeadline
	}
	if err := s.assignments.EnsureWritable(ctx, a); err != nil {
		return nil, err
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		return nil, errExtensionReasonEmpty
	}
	until, err := parseRFC3339(req.RequestedUntil)
	if err != nil {
		return nil, err
	}
	now := s.now()
	if !until.After(*a.EndTime) || !until.After(now) {
		return nil, errExtensionUntil
	}
	if until.Sub(*a.EndTime) > extensionMaxAfterDue {
		return nil, errExtensionTooLong
	}
	days := int(math.Ceil(until.Sub(*a.EndTime).Hours() / 24))
	er := &model.ExtensionRequest{AssignmentID: assignmentID, StudentID: studentID, Reason: reason,
		RequestedDays: max(days, 1), RequestedUntil: &until, Status: model.ExtensionPending}
	if err := s.repo.CreateExtensionRequest(ctx, er); err != nil {
		if errors.Is(err, repository.ErrExtensionRequestExists) {
			return nil, errExtensionExists
		}
		return nil, err
	}
	out := toExtensionDTO(*er, s.displayName(ctx, studentID))
	s.notifyExtensionRequested(ctx, a, *classID, er, out.StudentName)
	return &out, nil
}

// notifyExtensionRequested báo giảng viên của lớp có yêu cầu gia hạn mới; bấm vào mở màn duyệt (reference = extension_request).
// Lỗi chỉ ghi log: yêu cầu đã được tạo.
func (s *AssignmentManageService) notifyExtensionRequested(ctx context.Context, a *model.Assignment, classID uuid.UUID, er *model.ExtensionRequest, studentName string) {
	teachers, err := s.repo.ClassTeacherIDs(ctx, classID)
	if err != nil {
		log.Printf("[assignment-manage] giảng viên lớp %s: %v", classID, err)
		return
	}
	if studentName == "" {
		studentName = "Một học viên"
	}
	content := fmt.Sprintf("%s xin gia hạn bài \"%s\"", studentName, a.Title)
	if er.RequestedUntil != nil {
		content += " tới " + vnTime(*er.RequestedUntil)
	}
	content += "."
	s.notify(dto.CreateNotificationDTO{Title: "Yêu cầu gia hạn mới", Content: content, NotificationType: model.NotificationTypeAssignmentExtensionRequested,
		ReferenceType: extensionRefType(), ReferenceID: &er.ID, UserIDs: teachers,
		Data: mustJSON(map[string]any{"request_id": er.ID, "assignment_id": a.ID, "class_id": classID, "student_id": er.StudentID,
			"student_name": studentName, "requested_until": utcPtr(er.RequestedUntil)})})
}

// displayName: tên hiển thị của một người (lỗi đọc -> "").
func (s *AssignmentManageService) displayName(ctx context.Context, id uuid.UUID) string {
	names, err := s.repo.UserDisplayNames(ctx, []uuid.UUID{id})
	if err != nil {
		return ""
	}
	return names[id]
}

// ListExtensionRequests: người quản lý bài (hoặc chủ tổ chức) thấy mọi yêu cầu; học viên xem được bài chỉ thấy của mình.
func (s *AssignmentManageService) ListExtensionRequests(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin bool, status string) ([]dto.ExtensionRequestDTO, error) {
	switch status {
	case "", string(model.ExtensionPending), string(model.ExtensionApproved), string(model.ExtensionRejected):
	default:
		return nil, errExtensionStatus
	}
	var only *uuid.UUID
	if _, err := s.authorizeRead(ctx, assignmentID, actorID, isAdmin); err != nil {
		if !errors.Is(err, errManageAssignmentDenied) {
			return nil, err
		}
		only = &actorID // xem được bài nhưng không quản lý: chỉ yêu cầu của chính mình
	}
	rows, err := s.repo.ListExtensionRequests(ctx, assignmentID, only, status)
	if err != nil {
		return nil, err
	}
	out := make([]dto.ExtensionRequestDTO, 0, len(rows))
	for _, r := range rows {
		out = append(out, toExtensionDTO(r.ExtensionRequest, personName(r.FullName, r.UserName)))
	}
	return out, nil
}

// DecideExtensionRequest duyệt (approve=true) hoặc từ chối yêu cầu đang chờ. Duyệt: approved_until = body hoặc hạn học viên
// xin, phải ở tương lai; lớp phải chưa lưu trữ. Từ chối được cả khi lớp đã lưu trữ. Báo kết quả cho học viên.
func (s *AssignmentManageService) DecideExtensionRequest(ctx context.Context, requestID, actorID uuid.UUID, isAdmin, approve bool, req dto.DecideExtensionRequestDTO) (*dto.ExtensionRequestDTO, error) {
	er, err := s.repo.GetExtensionRequest(ctx, requestID)
	if err != nil {
		return nil, err
	}
	if er == nil {
		return nil, errExtensionNotFound
	}
	a, err := s.authorizeWrite(ctx, er.AssignmentID, actorID, isAdmin)
	if err != nil {
		if errors.Is(err, errManageAssignmentNotFound) {
			return nil, errExtensionNotFound
		}
		return nil, err
	}
	if er.Status != model.ExtensionPending {
		return nil, errExtensionNotPending
	}
	var note *string
	if req.Note != nil {
		if n := strings.TrimSpace(*req.Note); n != "" {
			note = &n
		}
	}
	now := s.now()
	status := model.ExtensionRejected
	var until *time.Time
	if approve {
		if err := s.assignments.EnsureWritable(ctx, a); err != nil {
			return nil, err
		}
		status = model.ExtensionApproved
		switch {
		case req.ApprovedUntil != nil:
			t, err := parseRFC3339(*req.ApprovedUntil)
			if err != nil {
				return nil, err
			}
			until = &t
		case er.RequestedUntil != nil:
			t := *er.RequestedUntil
			until = &t
		case a.EndTime != nil:
			t := a.EndTime.Add(time.Duration(er.RequestedDays) * 24 * time.Hour)
			until = &t
		}
		if until == nil || !until.After(now) || (a.EndTime != nil && !until.After(*a.EndTime)) {
			return nil, errExtensionUntil
		}
		if a.EndTime != nil && until.Sub(*a.EndTime) > extensionMaxAfterDue {
			return nil, errExtensionTooLong
		}
	}
	changed, err := s.repo.DecideExtensionRequest(ctx, requestID, status, actorID, note, until, now)
	if err != nil {
		return nil, err
	}
	if !changed {
		return nil, errExtensionNotPending
	}
	updated, err := s.repo.GetExtensionRequest(ctx, requestID)
	if err != nil || updated == nil {
		return nil, err
	}
	title, content := "Yêu cầu gia hạn bị từ chối", fmt.Sprintf("Yêu cầu gia hạn bài \"%s\" đã bị từ chối.", a.Title)
	if approve {
		title, content = "Yêu cầu gia hạn được duyệt", fmt.Sprintf("Bài \"%s\" được gia hạn cho bạn tới %s.", a.Title, vnTime(*until))
	}
	if note != nil {
		content += " Ghi chú: " + *note
	}
	s.notify(dto.CreateNotificationDTO{Title: title, Content: content, NotificationType: model.NotificationTypeAssignmentExtensionDecided,
		ReferenceType: extensionRefType(), ReferenceID: &updated.ID, UserIDs: []uuid.UUID{updated.StudentID},
		Data: mustJSON(map[string]any{"request_id": updated.ID, "assignment_id": updated.AssignmentID, "status": updated.Status, "approved_until": utcPtr(updated.ApprovedUntil)})})
	out := toExtensionDTO(*updated, s.displayName(ctx, updated.StudentID))
	return &out, nil
}

// RunOverdueParentSweep (job 15 phút): báo phụ huynh (liên kết active, được con cho xem tiến độ) khi bài đã quá hạn (end_time +
// ân hạn) mà con chưa nộp, MỘT lần cho mỗi (bài, học viên) — dấu ghi trước khi gửi trong cùng câu lệnh nhận việc nên nhiều
// instance cùng chạy không gửi trùng; gửi lỗi thì gỡ dấu để lần quét sau thử lại. Hạn của học viên = max(end_time, hạn riêng
// đã duyệt) + ân hạn. Chỉ xét bài hết hạn trong 7 ngày gần nhất VÀ sau lần đầu job chạy trên DB (assignment_job_markers).
// Trả số thông báo đã gửi.
func (s *AssignmentManageService) RunOverdueParentSweep(ctx context.Context, now time.Time) (int, error) {
	since := now.Add(-overdueParentLookback)
	started, err := s.repo.JobStartedAt(ctx, overdueParentJobName, now)
	if err != nil {
		return 0, err
	}
	if started.After(since) {
		since = started // lần triển khai đầu: không báo dồn bài đã quá hạn từ trước khi job tồn tại
	}
	claims, err := s.repo.ClaimOverdueNotices(ctx, now, since, overdueParentBatch)
	if err != nil || len(claims) == 0 {
		return 0, err
	}
	students := make([]uuid.UUID, 0, len(claims))
	for _, c := range claims {
		students = append(students, c.StudentID)
	}
	parents, err := s.repo.ParentsToNotify(ctx, students)
	if err != nil {
		return 0, err
	}
	names, err := s.repo.UserDisplayNames(ctx, students)
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, c := range claims {
		recipients := parents[c.StudentID]
		if len(recipients) == 0 {
			continue
		}
		child := names[c.StudentID]
		if child == "" {
			child = "Con"
		}
		aid := c.AssignmentID
		if s.notifier == nil {
			continue
		}
		if err := s.notifier.SendNotification(dto.CreateNotificationDTO{
			Title:            "Con chưa nộp bài tập",
			Content:          fmt.Sprintf("%s chưa nộp bài \"%s\" (hạn %s).", child, c.Title, vnTime(c.EndTime)),
			NotificationType: model.NotificationTypeChildAssignmentOverdue, ReferenceType: assignmentRefType(), ReferenceID: &aid,
			UserIDs: recipients,
			Data: mustJSON(map[string]any{"child_id": c.StudentID, "child_name": child, "assignment_id": aid, "assignment_title": c.Title,
				"class_id": c.ClassID, "end_time": c.EndTime.UTC()}),
		}); err != nil {
			log.Printf("[assignment-overdue] báo phụ huynh của %s bài %s: %v (gỡ dấu để thử lại)", c.StudentID, aid, err)
			if derr := s.repo.DeleteOverdueNotice(ctx, aid, c.StudentID); derr != nil {
				log.Printf("[assignment-overdue] gỡ dấu: %v", derr)
			}
			continue
		}
		sent += len(recipients)
		if err := s.repo.SetOverdueNoticeParentCount(ctx, aid, c.StudentID, len(recipients)); err != nil {
			log.Printf("[assignment-overdue] ghi số phụ huynh: %v", err)
		}
	}
	return sent, nil
}

// ApprovedExtensionUntil: hạn riêng muộn nhất đã duyệt của học viên ở bài (SubmissionService dùng khi nộp bài).
func (s *AssignmentManageService) ApprovedExtensionUntil(ctx context.Context, assignmentID, studentID uuid.UUID) (*time.Time, error) {
	return s.repo.ApprovedExtensionUntil(ctx, assignmentID, studentID)
}

// ApprovedExtensionUntilByAssignment: như ApprovedExtensionUntil cho nhiều bài (danh sách bài tập của học viên).
func (s *AssignmentManageService) ApprovedExtensionUntilByAssignment(ctx context.Context, studentID uuid.UUID, assignmentIDs []uuid.UUID) (map[uuid.UUID]time.Time, error) {
	return s.repo.ApprovedExtensionUntilByAssignment(ctx, studentID, assignmentIDs)
}

// RevokeIfClosedBefore: xoá mềm bài nộp nếu bài đã bị đóng sớm trước (hoặc đúng) lúc ghi bài nộp và học viên không có hạn
// riêng còn hiệu lực (SubmissionService gọi ngay sau khi ghi).
func (s *AssignmentManageService) RevokeIfClosedBefore(ctx context.Context, submissionID uuid.UUID) (bool, error) {
	return s.repo.RevokeSubmissionIfClosedBefore(ctx, submissionID, s.now())
}

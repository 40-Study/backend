package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// Phần chung của gửi đơn (phụ huynh hoặc học sinh tự gửi) và các thao tác phía học sinh của AbsenceRequestService.

// absenceRequester — người gửi đơn. role PARENT thì id là phụ huynh (ghi cả parent_user_id); STUDENT thì id là chính học sinh.
type absenceRequester struct {
	id   uuid.UUID
	role string
}

var (
	errAbsenceSessionStarted = &apperr.KnownError{Status: 422, Code: ErrSessionAlreadyStartedCode,
		Message: "Buổi học đã bắt đầu hoặc đã diễn ra, chỉ xin phép được trước giờ bắt đầu."}
	errAbsenceNotRequester       = apperr.ForbiddenCode(ErrAbsenceRequestNotRequesterCode, "Đơn này do phụ huynh gửi, chỉ phụ huynh huỷ được.")
	errAbsenceParentCannotCancel = apperr.ForbiddenCode(ErrAbsenceRequestNotRequesterCode, "Đơn này do học sinh tự gửi, chỉ học sinh huỷ được; giảng viên lớp sẽ duyệt.")
)

// absenceNow: đồng hồ của service (test thay để kiểm mốc giờ bắt đầu buổi).
var absenceNow = time.Now

// absenceSessionStarted: buổi đã tới giờ bắt đầu (date + start_time, giờ Việt Nam) hoặc đã chuyển sang đang học/đã xong.
// Giờ bắt đầu hỏng thì so theo ngày: từ ngày của buổi trở đi coi như đã bắt đầu (an toàn: không nhận đơn muộn).
func absenceSessionStarted(session *model.ClassSession, now time.Time) bool {
	if session.Status == model.SessionInProgress || session.Status == model.SessionCompleted {
		return true
	}
	if start, err := session.StartTime.On(session.Date, sessionDayZone); err == nil {
		return !now.Before(start)
	}
	sy, sm, sd := session.Date.Date()
	ny, nm, nd := now.In(sessionDayZone).Date()
	return !time.Date(sy, sm, sd, 0, 0, 0, 0, time.UTC).After(time.Date(ny, nm, nd, 0, 0, 0, 0, time.UTC))
}

// requestableSession: buổi học sinh xin vắng được — thuộc lớp học sinh ĐANG học (buổi lớp khác trả 404 như không tồn tại),
// chưa huỷ, chưa tới giờ bắt đầu.
func (s *AbsenceRequestService) requestableSession(ctx context.Context, studentID uuid.UUID, rawSessionID string) (*model.ClassSession, error) {
	sessionID, err := uuid.Parse(strings.TrimSpace(rawSessionID))
	if err != nil {
		return nil, apperr.BadRequestCode("ERR_INVALID_ID", "ID buổi học không hợp lệ.")
	}
	session, err := s.scheduleRepo.GetSessionByID(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("load session: %w", err)
	}
	if session == nil {
		return nil, errAbsenceSessionNotFound
	}
	inClass, err := s.scheduleRepo.StudentCanAttendSession(ctx, sessionID, studentID)
	if err != nil {
		return nil, fmt.Errorf("check student session membership: %w", err)
	}
	if !inClass {
		return nil, errAbsenceSessionNotFound
	}
	// Lớp đã lưu trữ thì giảng viên không duyệt được (Review đòi lớp ghi được) nên đơn sẽ kẹt pending: chặn ngay lúc gửi.
	// Lớp đã xoá như buổi không tồn tại.
	if err := ensureClassWritable(ctx, s.classRepo, session.ClassID); err != nil {
		if errors.Is(err, ErrClassNotFound) {
			return nil, errAbsenceSessionNotFound
		}
		if errors.Is(err, ErrClassArchived) {
			return nil, apperr.ConflictCode("ERR_CLASS_ARCHIVED", "Lớp đã lưu trữ, không xin phép vắng được.")
		}
		return nil, err
	}
	if session.Status == model.SessionCancelled {
		return nil, apperr.ConflictCode(ErrSessionCancelledCode, "Buổi học đã bị huỷ, không cần xin phép.")
	}
	if absenceSessionStarted(session, absenceNow()) {
		return nil, errAbsenceSessionStarted
	}
	return session, nil
}

// ensureNoActiveRequest: báo sớm (409) khi học sinh đã có đơn chờ duyệt/đã duyệt cho buổi. Chỉ để preview và thông báo lỗi
// rõ ràng; chặn trùng thật vẫn là unique partial index lúc INSERT.
func (s *AbsenceRequestService) ensureNoActiveRequest(ctx context.Context, studentID, sessionID uuid.UUID) error {
	repo := s.repo(s.db)
	for _, st := range []string{model.AbsenceRequestApproved, model.AbsenceRequestPending} {
		has, err := repo.HasRequestWithStatus(ctx, studentID, sessionID, st)
		if err != nil {
			return fmt.Errorf("check active absence request: %w", err)
		}
		if has {
			return s.activeRequestConflict(ctx, studentID, sessionID)
		}
	}
	return nil
}

func (s *AbsenceRequestService) preview(ctx context.Context, studentID uuid.UUID, rawSessionID string) (*dto.AbsencePreviewDTO, error) {
	session, err := s.requestableSession(ctx, studentID, rawSessionID)
	if err != nil {
		return nil, err
	}
	if err := s.ensureNoActiveRequest(ctx, studentID, session.ID); err != nil {
		return nil, err
	}
	stats, err := s.absenceStats(ctx, studentID, session.ID, session.ClassID, session.Class.Name, session.Date, nil)
	if err != nil {
		return nil, err
	}
	return &dto.AbsencePreviewDTO{
		SessionID: session.ID, ClassID: session.ClassID, ClassName: session.Class.Name, SessionNumber: session.SessionNumber,
		SessionDate: session.Date.Format("2006-01-02"), StartTime: string(session.StartTime), EndTime: string(session.EndTime),
		Stats: *stats,
	}, nil
}

// create: phần chung của Create (phụ huynh) và CreateForStudent. Có cảnh báo nghỉ nhiều mà chưa xác nhận -> 409
// ERR_ABSENCE_CONFIRM_REQUIRED kèm absence_stats (không lưu gì). Cảnh báo không bao giờ chặn khi đã xác nhận.
func (s *AbsenceRequestService) create(ctx context.Context, by absenceRequester, studentID uuid.UUID, req dto.CreateAbsenceRequestDTO) (*dto.AbsenceRequestDTO, error) {
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		if _, err := uuid.Parse(req.SessionID); err != nil {
			return nil, apperr.BadRequestCode("ERR_INVALID_ID", "ID buổi học không hợp lệ.")
		}
		return nil, apperr.BadRequestCode("ERR_VALIDATION", "Vui lòng nhập lý do xin phép.")
	}
	session, err := s.requestableSession(ctx, studentID, req.SessionID)
	if err != nil {
		return nil, err
	}
	if err := s.ensureNoActiveRequest(ctx, studentID, session.ID); err != nil {
		return nil, err
	}
	stats, err := s.absenceStats(ctx, studentID, session.ID, session.ClassID, session.Class.Name, session.Date, nil)
	if err != nil {
		return nil, err
	}
	if len(stats.Warnings) > 0 && !warningsConfirmed(by, req) {
		return nil, apperr.ConflictCode(ErrAbsenceConfirmRequiredCode,
			"Học sinh đã nghỉ nhiều. Vui lòng xem cảnh báo và xác nhận nếu vẫn muốn gửi đơn.").
			WithFields(map[string]any{"absence_stats": stats})
	}

	row := &model.AbsenceRequest{StudentUserID: studentID, SessionID: session.ID, Reason: reason,
		Status: model.AbsenceRequestPending, RequesterUserID: &by.id, RequesterRole: by.role}
	if by.role == model.AbsenceRequesterParent {
		row.ParentUserID = &by.id
	}
	// Ràng buộc nằm ở DB (unique partial index trên đơn pending/approved, xem model.AbsenceRequest): hai người gửi cùng lúc,
	// hoặc gửi đúng lúc giảng viên vừa duyệt, thì INSERT sau bị DB từ chối. Chỉ SAU khi bị từ chối mới đọc để chọn mã lỗi.
	if err := s.repo(s.db).Create(ctx, row); err != nil {
		if isUniqueViolation(err) {
			return nil, s.activeRequestConflict(ctx, studentID, session.ID)
		}
		return nil, fmt.Errorf("create absence request: %w", err)
	}
	created, err := s.load(ctx, row.ID)
	if err != nil {
		return nil, err
	}
	s.notifyTeachers(ctx, created)
	if by.role == model.AbsenceRequesterStudent {
		s.notifyParentsOfStudentRequest(ctx, created)
	}
	return created, nil
}

// PreviewForChild GET /parent/children/:id/absence-requests/preview?session_id=
func (s *AbsenceRequestService) PreviewForChild(ctx context.Context, parentID, childID uuid.UUID, sessionID string) (*dto.AbsencePreviewDTO, error) {
	if _, err := verifyParentChildRelation(ctx, s.links, parentID, childID); err != nil {
		return nil, err
	}
	return s.preview(ctx, childID, sessionID)
}

// PreviewForStudent GET /student/absence-requests/preview?session_id=
func (s *AbsenceRequestService) PreviewForStudent(ctx context.Context, studentID uuid.UUID, sessionID string) (*dto.AbsencePreviewDTO, error) {
	return s.preview(ctx, studentID, sessionID)
}

// CreateForStudent POST /student/absence-requests: học sinh tự xin phép. Phụ huynh đang liên kết chỉ được báo (không duyệt);
// giảng viên lớp duyệt như đơn của phụ huynh.
func (s *AbsenceRequestService) CreateForStudent(ctx context.Context, studentID uuid.UUID, req dto.CreateAbsenceRequestDTO) (*dto.AbsenceRequestDTO, error) {
	return s.create(ctx, absenceRequester{id: studentID, role: model.AbsenceRequesterStudent}, studentID, req)
}

// ListForStudent GET /student/absence-requests: mọi đơn của học sinh (cả đơn phụ huynh gửi cho mình).
func (s *AbsenceRequestService) ListForStudent(ctx context.Context, studentID uuid.UUID, status string, page, pageSize int) (*dto.AbsenceRequestListDTO, error) {
	if err := validAbsenceStatus(status); err != nil {
		return nil, err
	}
	page, pageSize = absencePaging(page, pageSize)
	return s.list(ctx, repository.AbsenceRequestFilter{StudentID: &studentID, Status: status}, page, pageSize)
}

// CancelForStudent POST /student/absence-requests/:id/cancel: học sinh huỷ đơn MÌNH gửi khi còn chờ duyệt. Đơn của học sinh
// khác -> 404; đơn phụ huynh gửi -> 403 ERR_ABSENCE_NOT_REQUESTER.
func (s *AbsenceRequestService) CancelForStudent(ctx context.Context, studentID, requestID uuid.UUID) (*dto.AbsenceRequestDTO, error) {
	row, err := s.repo(s.db).FindByID(ctx, requestID)
	if err != nil {
		return nil, fmt.Errorf("load absence request: %w", err)
	}
	if row == nil || row.StudentUserID != studentID {
		return nil, errAbsenceRequestNotFound
	}
	if row.RequesterRole != model.AbsenceRequesterStudent {
		return nil, errAbsenceNotRequester
	}
	return s.cancelPending(ctx, requestID)
}

func (s *AbsenceRequestService) cancelPending(ctx context.Context, requestID uuid.UUID) (*dto.AbsenceRequestDTO, error) {
	ok, err := s.repo(s.db).TransitionFromPending(ctx, requestID, model.AbsenceRequestCancelled, nil, nil, time.Now())
	if err != nil {
		return nil, fmt.Errorf("cancel absence request: %w", err)
	}
	if !ok {
		return nil, errAbsenceNotPending
	}
	return s.load(ctx, requestID)
}

// warningsConfirmed: route học sinh chặt (thiếu = chưa xác nhận); route phụ huynh coi THIẾU trường là đã xác nhận để app
// mobile phụ huynh bản cũ (không gửi confirm_warnings) không bị 409; gửi rõ false vẫn phải xác nhận.
func warningsConfirmed(by absenceRequester, req dto.CreateAbsenceRequestDTO) bool {
	if req.ConfirmWarnings == nil {
		return by.role == model.AbsenceRequesterParent
	}
	return *req.ConfirmWarnings
}

// excusedAttendanceNote: tiền tố ghi chú điểm danh khi duyệt (chỉ dùng khi dòng điểm danh chưa có ghi chú).
func excusedAttendanceNote(r *model.AbsenceRequest) string {
	if r.RequesterRole == model.AbsenceRequesterStudent {
		return "Có phép (học sinh tự xin): "
	}
	return "Có phép (phụ huynh xin): "
}

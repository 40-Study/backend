package service

// teacher_leave_review_apply.go: phần chung của "duyệt đơn xin nghỉ" cho hai đường vào: người có quyền bấm duyệt
// (TeacherLeaveReviewService.Approve) và lớp cá nhân tự duyệt khi giảng viên gửi đơn (AutoApprovePersonal).
//
// Kết quả với buổi học:
//   - có người dạy thay (người duyệt chọn hoặc người xin nghỉ đề xuất): gán người dạy thay (LeaveOutcomeSubstituteAssigned);
//   - không có người dạy thay và người xin nghỉ chính là người đang dạy buổi: buổi bị huỷ qua đường huỷ-dồn-bài của lịch, học viên
//     và phụ huynh được báo (LeaveOutcomeSessionCancelled);
//   - người xin nghỉ không phải người đang dạy buổi (trợ giảng, hoặc buổi đã có người khác dạy thay): buổi giữ nguyên
//     (LeaveOutcomeSessionUnchanged).
//
// Lớp cá nhân chỉ tự duyệt khi người xin nghỉ thực sự chịu trách nhiệm về buổi (giảng viên chính duy nhất của lớp hoặc người dạy thay
// hiện tại của buổi). Trợ giảng thì đơn vẫn chờ chủ lớp / giảng viên chính duyệt qua API duyệt có sẵn, không được tự giao buổi cho ai.

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// leaveSessionCanceller: nơi huỷ buổi khi duyệt nghỉ mà không có người dạy thay (ScheduleService.CancelSessionForLeave).
type leaveSessionCanceller interface {
	CancelSessionForLeave(ctx context.Context, sessionID, actorID uuid.UUID, reason string) (*dto.SessionCancelResultDTO, error)
}

// WithSessionCanceller gắn nơi huỷ buổi. nil = duyệt không người dạy thay chỉ ghi đơn (chỉ dùng trong test không cần huỷ).
func (s *TeacherLeaveReviewService) WithSessionCanceller(c leaveSessionCanceller) *TeacherLeaveReviewService {
	s.canceller = c
	return s
}

const leaveCancelReason = "Giảng viên xin nghỉ và không có người dạy thay."

// errLeaveSessionStarted: buổi đã bắt đầu nên không huỷ được; mã riêng để client giữ hộp thoại duyệt và nhắc chọn người dạy thay.
var errLeaveSessionStarted = apperr.ConflictCode(ErrTeacherLeaveSessionStartedCode,
	"Buổi học đã bắt đầu nên không thể huỷ. Hãy chọn người dạy thay hoặc từ chối đơn này.")

// errLeaveNeedsReviewer: nội bộ, người xin nghỉ không đủ tư cách tự duyệt đơn của chính mình (AutoApprovePersonal giữ đơn ở pending).
var errLeaveNeedsReviewer = errors.New("leave requester is not responsible for the session")

// leaveSoleLead: id là giảng viên chính duy nhất của lớp (primaries = mọi giảng viên chính).
func leaveSoleLead(primaries []uuid.UUID, id uuid.UUID) bool {
	return len(primaries) == 1 && primaries[0] == id
}

// leaveRequesterTeaches: người xin nghỉ đang dạy buổi — người dạy thay hiện tại, hoặc giảng viên chính duy nhất khi buổi chưa giao ai.
// Không có ai thay mà người này nghỉ thì buổi mất người dạy nên bị huỷ.
func leaveRequesterTeaches(current *uuid.UUID, requesterID uuid.UUID, primaries []uuid.UUID) bool {
	if current != nil {
		return *current == requesterID
	}
	return leaveSoleLead(primaries, requesterID)
}

// leaveRequesterResponsible: người xin nghỉ đủ tư cách tự quyết số phận buổi (lớp cá nhân tự duyệt): người dạy thay hiện tại của buổi
// hoặc giảng viên chính duy nhất của lớp. Trợ giảng và giảng viên chính khi lớp còn giảng viên chính khác thì không.
func leaveRequesterResponsible(current *uuid.UUID, requesterID uuid.UUID, primaries []uuid.UUID) bool {
	return (current != nil && *current == requesterID) || leaveSoleLead(primaries, requesterID)
}

// AutoApprovePersonal duyệt đơn của lớp cá nhân ngay khi gửi: người duyệt ghi là chính giảng viên. Chỉ áp cho người chịu trách nhiệm về
// buổi (leaveRequesterResponsible); người khác (trợ giảng, ...) thì đơn giữ pending cho chủ lớp / giảng viên chính duyệt, không đổi buổi.
// Lỗi (buổi đã bắt đầu, không tìm được khung bù, ...) thì đơn được rút để giảng viên gửi lại, không kẹt ở "chờ duyệt" mà không ai duyệt được.
func (s *TeacherLeaveReviewService) AutoApprovePersonal(ctx context.Context, requestID uuid.UUID) (*dto.TeacherLeaveRequestDTO, error) {
	row, err := s.repo.FindByID(ctx, requestID)
	if err != nil {
		return nil, fmt.Errorf("load leave request: %w", err)
	}
	if row == nil {
		return nil, errLeaveRequestNotFound
	}
	class, err := s.classRepo.GetByID(ctx, row.Session.ClassID)
	if err != nil {
		return nil, fmt.Errorf("load class: %w", err)
	}
	if class == nil || class.OrganizationID != nil {
		return nil, errLeaveRequestNotFound
	}
	note := "Lớp cá nhân: đơn tự động được duyệt."
	out, err := s.approveRow(ctx, row, class, row.TeacherID, row.SubstituteTeacherID, &note, true)
	if err != nil {
		if errors.Is(err, errLeaveNeedsReviewer) {
			return s.reload(ctx, row.ID)
		}
		if ok, cerr := s.repo.CancelPending(ctx, row.ID, row.TeacherID, s.now()); cerr != nil || !ok {
			log.Printf("[TeacherLeave] rút đơn %s sau khi tự duyệt lỗi: ok=%v err=%v", row.ID, ok, cerr)
		}
		return nil, err
	}
	return out, nil
}

// approveRow ghi kết quả duyệt (đơn approved + buổi) trong một transaction, rồi huỷ buổi nếu cần và gửi thông báo.
// Thứ tự: kiểm người dạy thay (đọc, ngoài transaction, để báo lỗi sớm) -> transaction: khoá theo người dạy thay, khoá dòng buổi,
// kiểm lại lớp chưa lưu trữ và người dạy thay hợp lệ dưới khoá FOR SHARE, kiểm buổi còn dạy được/không trùng lịch/không đè người
// dạy thay khác, gán người dạy thay, rồi đổi đơn có điều kiện status = pending. Bất kỳ bước nào trong transaction thất bại thì
// buổi cũng không bị đổi. Huỷ buổi chạy sau transaction (nó có transaction và khoá lớp riêng); nếu huỷ thất bại thì đơn được
// đưa về pending và lỗi trả cho người duyệt, nên "đã duyệt" luôn đi cùng "buổi đã có người dạy hoặc đã huỷ".
func (s *TeacherLeaveReviewService) approveRow(ctx context.Context, row *model.TeacherLeaveRequest, class *model.Class, reviewerID uuid.UUID,
	chosen *uuid.UUID, notePtr *string, selfApprove bool) (*dto.TeacherLeaveRequestDTO, error) {
	if chosen != nil {
		if err := validateLeaveSubstitute(ctx, s.teachers, s.classRepo, class, row.TeacherID, *chosen); err != nil {
			return nil, err
		}
	}
	now := s.now()
	substituteChanged, cancelSession := false, false
	err := s.repo.Transaction(ctx, func(tx *repository.TeacherLeaveRequestRepository) error {
		if chosen != nil {
			if err := tx.LockSubstitute(ctx, *chosen); err != nil {
				return err
			}
		}
		sess, err := tx.LockSession(ctx, row.SessionID)
		if err != nil {
			return err
		}
		if sess == nil || sess.Status == model.SessionCancelled {
			return errLeaveSessionGone
		}
		// Kiểm lại trong transaction, dưới khoá, những gì đã kiểm ở trên (lớp lưu trữ, người dạy thay hợp lệ): giữa lúc đọc và
		// lúc ghi, lớp có thể vừa bị lưu trữ hoặc người dạy thay vừa bị thu hồi vai/rời tổ chức. Khoá FOR SHARE bắt các thao
		// tác đó chờ transaction này xong. Khoá buổi trước, lớp sau (luồng ghi buổi cũng khoá dòng buổi trước) để giảm khả
		// năng chờ vòng tròn; nếu Postgres vẫn phát hiện deadlock thì transaction này bị huỷ nguyên vẹn, không ghi dở.
		classStatus, found, err := tx.ClassStatusForShare(ctx, class.ID)
		if err != nil {
			return err
		}
		if !found {
			return errLeaveRequestNotFound
		}
		if classStatus == classStatusArchived {
			return classAccessErr(ErrClassArchived)
		}
		primaries, err := tx.PrimaryTeachersForShare(ctx, class.ID)
		if err != nil {
			return err
		}
		if selfApprove && !leaveRequesterResponsible(sess.SubstituteTeacherID, row.TeacherID, primaries) {
			return errLeaveNeedsReviewer
		}
		if chosen != nil {
			isTeacher, isMember, err := tx.SubstituteEligibleForShare(ctx, *chosen, class.OrganizationID)
			if err != nil {
				return err
			}
			if !isTeacher {
				return apperr.BadRequestCode(ErrTeacherLeaveSubstituteCode, "Người dạy thay phải là một giảng viên.")
			}
			if !isMember {
				return apperr.BadRequestCode(ErrTeacherLeaveSubstituteCode, "Người dạy thay phải là thành viên của tổ chức sở hữu lớp.")
			}
		}
		if effectiveSessionStatus(sess, now) == model.SessionCompleted {
			return apperr.ConflictCode(ErrTeacherLeaveSessionEndedCode, "Buổi học đã kết thúc, không duyệt được đơn xin nghỉ. Hãy từ chối đơn này.")
		}
		current := sess.SubstituteTeacherID
		currentIsRequester := current != nil && *current == row.TeacherID
		switch {
		case chosen != nil:
			// Buổi đã có người khác dạy thay (không phải người xin nghỉ, không phải người được chọn): không lặng lẽ đè lên.
			if current != nil && !currentIsRequester && *current != *chosen {
				return apperr.ConflictCode(ErrTeacherLeaveSessionHasSubstitute, "Buổi học này đã có người khác dạy thay. Hãy đổi người dạy thay của buổi trước.")
			}
			busy, err := tx.SubstituteBusy(ctx, *chosen, sess.ID, sess.Date, sess.StartTime, sess.EndTime)
			if err != nil {
				return err
			}
			if busy {
				return apperr.ConflictCode(ErrTeacherLeaveSubstituteBusyCode, "Người dạy thay đã có buổi dạy khác trùng giờ với buổi này.")
			}
			if current == nil || *current != *chosen {
				if err := tx.SetSessionSubstitute(ctx, sess.ID, chosen, now); err != nil {
					return err
				}
				substituteChanged = true
			}
		case leaveRequesterTeaches(current, row.TeacherID, primaries):
			// Người xin nghỉ đang dạy buổi (người dạy thay của buổi, hoặc giảng viên chính duy nhất khi buổi chưa giao ai) và
			// không ai thay: buổi không còn ai dạy, nên phải huỷ. Chưa huỷ ở đây vì huỷ có transaction riêng; chỉ kiểm còn huỷ được.
			if err := requireSessionNotStarted(sess, now); err != nil {
				return errLeaveSessionStarted
			}
			cancelSession = true
		}
		ok, err := tx.ReviewPending(ctx, row.ID, model.TeacherLeaveApproved, reviewerID, notePtr, true, chosen, now)
		if err != nil {
			return err
		}
		if !ok {
			return errLeaveNotPending // đã bị rút hoặc người khác vừa duyệt: rollback cả việc gán người dạy thay
		}
		return nil
	})
	if err != nil {
		return nil, leaveTxErr("approve", err)
	}
	var cancelled *dto.SessionCancelResultDTO
	if cancelSession {
		var cerr error
		if cancelled, cerr = s.cancelAfterApprove(ctx, row, reviewerID); cerr != nil {
			return nil, cerr
		}
	}
	out, err := s.reload(ctx, row.ID)
	if err != nil {
		return nil, err
	}
	switch {
	case cancelSession:
		out.SessionOutcome, out.SessionCancel = dto.LeaveOutcomeSessionCancelled, cancelled
	case chosen != nil:
		out.SessionOutcome = dto.LeaveOutcomeSubstituteAssigned
	default:
		out.SessionOutcome = dto.LeaveOutcomeSessionUnchanged
	}
	if reviewerID != row.TeacherID { // tự duyệt (lớp cá nhân): người xin nghỉ đã thấy kết quả ngay trong phản hồi
		s.notifyDecision(out, true)
	}
	if substituteChanged {
		s.notifyClassOfSubstitute(ctx, out)
	}
	return out, nil
}

// cancelAfterApprove huỷ buổi của đơn vừa duyệt. Thất bại thì đưa đơn về pending (hoặc ghi log nếu không đưa về được) và trả lỗi.
func (s *TeacherLeaveReviewService) cancelAfterApprove(ctx context.Context, row *model.TeacherLeaveRequest, reviewerID uuid.UUID) (*dto.SessionCancelResultDTO, error) {
	var err error
	if s.canceller == nil {
		err = errors.New("leave session canceller is not configured")
	} else {
		var res *dto.SessionCancelResultDTO
		if res, err = s.canceller.CancelSessionForLeave(ctx, row.SessionID, reviewerID, leaveCancelReason); err == nil {
			return res, nil
		}
	}
	if ok, rerr := s.repo.ReopenApproved(ctx, row.ID, reviewerID, row.SubstituteTeacherID, s.now()); rerr != nil || !ok {
		log.Printf("[TeacherLeave] đưa đơn %s về chờ duyệt sau khi huỷ buổi lỗi: ok=%v err=%v", row.ID, ok, rerr)
	}
	if errors.Is(err, ErrSessionAlreadyStarted) {
		return nil, errLeaveSessionStarted
	}
	return nil, leaveTxErr("cancel session of", err)
}

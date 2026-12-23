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

// Thực hiện một thao tác MCP đã được kiểm (thẻ hành động chuẩn hoá) bằng ĐÚNG service mà API web gọi khi người dùng bấm thẻ
// (ai-action-executors.ts phía web), nên mọi luật nghiệp vụ, thông báo và nhật ký của service vẫn chạy. isAdmin luôn false:
// token MCP không bao giờ mang quyền quản trị. Các service được nối ở internal/app (một số dựng muộn hơn MCP nên gán sau).

type mcpConversations interface {
	CreateDirectConversation(ctx context.Context, userID, targetUserID uuid.UUID) (*dto.ConversationResponse, error)
	SendMessage(ctx context.Context, userID, convID uuid.UUID, req dto.SendMessageRequest) (*dto.MessageResponse, error)
}

type mcpAbsences interface {
	Review(ctx context.Context, actorID uuid.UUID, isAdmin bool, requestID uuid.UUID, approve bool, note string) (*dto.AbsenceRequestDTO, error)
}

type mcpSessions interface {
	CreateSession(ctx context.Context, classID, actorID uuid.UUID, isAdmin bool, req dto.CreateClassSessionDTO) (*dto.ClassSessionResponseDTO, error)
	UpdateSession(ctx context.Context, id, actorID uuid.UUID, isAdmin bool, req dto.UpdateClassSessionDTO) (*dto.ClassSessionResponseDTO, error)
	CancelSessionWithResult(ctx context.Context, id, actorID uuid.UUID, isAdmin bool, reason string) (*dto.SessionCancelResultDTO, error)
}

type mcpAssignments interface {
	Update(ctx context.Context, id uuid.UUID, req dto.UpdateAssignmentDTO) (*model.Assignment, error)
}

// mcpAssignmentEditAuth: luật sửa bài của nhóm route /assignments/:id (AssignmentManageService.AuthorizeEdit).
type mcpAssignmentEditAuth interface {
	AuthorizeEdit(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin bool) error
}

type mcpLeaves interface {
	Create(ctx context.Context, teacherID uuid.UUID, req dto.CreateTeacherLeaveRequestDTO) (*dto.TeacherLeaveRequestDTO, error)
}

type mcpEvents interface {
	CreateEvent(ctx context.Context, userID uuid.UUID, req dto.CreatePersonalEventDTO) (*dto.PersonalEventResponseDTO, error)
}

type mcpEvaluationNotes interface {
	SaveParentNote(ctx context.Context, parentID, childID, evalID uuid.UUID, note string) (*dto.SessionEvaluationDetailDTO, error)
}

// MCPActionServices: các service ghi. Trường nil = thao tác đó chưa sẵn sàng (trả lỗi, không làm gì).
type MCPActionServices struct {
	Conversations  mcpConversations
	Absences       mcpAbsences
	Sessions       mcpSessions
	Assignments    mcpAssignments
	AssignmentEdit mcpAssignmentEditAuth
	Leaves         mcpLeaves
	Events         mcpEvents
	Evaluations    mcpEvaluationNotes
	LiveDrafts     mcpLiveDrafts
}

// mcpLiveDrafts: giao bản nháp bài tập AI soạn cho buổi live (LiveAssignmentDraftService).
type mcpLiveDrafts interface {
	PublishDraft(ctx context.Context, actorID, draftID uuid.UUID) (*LivePublishedAssignment, error)
}

var errMCPActionUnavailable = errors.New("mcp action service not wired")

func mcpPayloadStr(a dto.AIChatAction, key string) string {
	s, _ := a.Payload[key].(string)
	return s
}

func mcpPayloadID(a dto.AIChatAction, key string) (uuid.UUID, error) {
	return uuid.Parse(mcpPayloadStr(a, key))
}

// execute chạy thao tác; trả vài trường kết quả (mã đối tượng vừa tạo...) cho agent.
func (x *MCPActionServices) execute(ctx context.Context, userID uuid.UUID, a dto.AIChatAction) (map[string]interface{}, error) {
	target, _ := uuid.Parse(a.TargetID)
	switch a.Kind {
	case "message_child", "message_teacher", aiActionMessageStudent, aiActionMessageParent:
		if x.Conversations == nil {
			return nil, errMCPActionUnavailable
		}
		recipient, err := uuid.Parse(a.RecipientUserID)
		if err != nil {
			return nil, err
		}
		conv, err := x.Conversations.CreateDirectConversation(ctx, userID, recipient)
		if err != nil {
			return nil, err
		}
		text := a.Text
		msg, err := x.Conversations.SendMessage(ctx, userID, conv.ID, dto.SendMessageRequest{Content: &text, Type: "TEXT"})
		if err != nil {
			return nil, err
		}
		return map[string]interface{}{"conversation_id": conv.ID, "message_id": msg.ID}, nil
	case aiActionApproveAbsence, aiActionRejectAbsence:
		if x.Absences == nil {
			return nil, errMCPActionUnavailable
		}
		r, err := x.Absences.Review(ctx, userID, false, target, a.Kind == aiActionApproveAbsence, a.Text)
		if err != nil {
			return nil, err
		}
		return map[string]interface{}{"request_id": r.ID, "status": r.Status}, nil
	case aiActionCreateSession:
		if x.Sessions == nil {
			return nil, errMCPActionUnavailable
		}
		s, err := x.Sessions.CreateSession(ctx, target, userID, false, dto.CreateClassSessionDTO{Date: mcpPayloadStr(a, "date"),
			StartTime: mcpPayloadStr(a, "start_time"), EndTime: mcpPayloadStr(a, "end_time"), Topic: mcpPayloadStr(a, "topic")})
		if err != nil {
			return nil, err
		}
		return map[string]interface{}{"session_id": s.ID, "session_number": s.SessionNumber}, nil
	case aiActionRescheduleSession:
		if x.Sessions == nil {
			return nil, errMCPActionUnavailable
		}
		date, start, end := mcpPayloadStr(a, "date"), mcpPayloadStr(a, "start_time"), mcpPayloadStr(a, "end_time")
		s, err := x.Sessions.UpdateSession(ctx, target, userID, false, dto.UpdateClassSessionDTO{Date: &date, StartTime: &start, EndTime: &end})
		if err != nil {
			return nil, err
		}
		return map[string]interface{}{"session_id": s.ID}, nil
	case aiActionCancelSession:
		if x.Sessions == nil {
			return nil, errMCPActionUnavailable
		}
		if _, err := x.Sessions.CancelSessionWithResult(ctx, target, userID, false, mcpPayloadStr(a, "cancel_reason")); err != nil {
			return nil, err
		}
		return map[string]interface{}{"session_id": target}, nil
	case aiActionExtendDeadline:
		// Không có luật sửa bài (khoá phí sàn, quyền tổ chức) thì từ chối, không rơi về chỉ CanManage.
		if x.Assignments == nil || x.AssignmentEdit == nil {
			return nil, errMCPActionUnavailable
		}
		if err := x.AssignmentEdit.AuthorizeEdit(ctx, target, userID, false); err != nil {
			return nil, err
		}
		end := mcpPayloadStr(a, "end_time")
		if _, err := x.Assignments.Update(ctx, target, dto.UpdateAssignmentDTO{EndTime: &end}); err != nil {
			return nil, err
		}
		return map[string]interface{}{"assignment_id": target, "end_time": end}, nil
	case aiActionCreateLiveAssignment:
		if x.LiveDrafts == nil {
			return nil, errMCPActionUnavailable
		}
		out, err := x.LiveDrafts.PublishDraft(ctx, userID, target)
		if err != nil {
			return nil, err
		}
		return map[string]interface{}{"assignment_id": out.ID, "title": out.Title, "session_id": out.SessionID, "end_time": out.EndTime}, nil
	case aiActionCreateLeave:
		if x.Leaves == nil {
			return nil, errMCPActionUnavailable
		}
		r, err := x.Leaves.Create(ctx, userID, dto.CreateTeacherLeaveRequestDTO{SessionID: target.String(), Reason: mcpPayloadStr(a, "reason")})
		if err != nil {
			return nil, err
		}
		// status + session_outcome cho biết đơn chờ duyệt (lớp tổ chức) hay đã duyệt ngay và buổi đã huỷ/giao người dạy thay (lớp cá nhân).
		out := map[string]interface{}{"leave_request_id": r.ID, "status": r.Status}
		if r.SessionOutcome != "" {
			out["session_outcome"] = r.SessionOutcome
		}
		return out, nil
	case aiActionPersonalEvent:
		if x.Events == nil {
			return nil, errMCPActionUnavailable
		}
		req := dto.CreatePersonalEventDTO{Title: mcpPayloadStr(a, "title"), StartTime: mcpPayloadStr(a, "start_time"), EndTime: mcpPayloadStr(a, "end_time")}
		if d := mcpPayloadStr(a, "description"); d != "" {
			req.Description = &d
		}
		e, err := x.Events.CreateEvent(ctx, userID, req)
		if err != nil {
			return nil, err
		}
		return map[string]interface{}{"event_id": e.ID}, nil
	case aiActionEvaluationNote:
		if x.Evaluations == nil {
			return nil, errMCPActionUnavailable
		}
		childID, err := mcpPayloadID(a, "child_id")
		if err != nil {
			return nil, err
		}
		if _, err := x.Evaluations.SaveParentNote(ctx, userID, childID, target, mcpPayloadStr(a, "note")); err != nil {
			return nil, err
		}
		return map[string]interface{}{"evaluation_id": target}, nil
	}
	return nil, fmt.Errorf("mcp: kind %q không thực hiện được", a.Kind)
}

// mcpActionError: lỗi nghiệp vụ đã biết thì trả nguyên thông báo (an toàn để hiển thị); lỗi khác ghi log, trả câu chung.
func mcpActionError(err error) (string, string) {
	var known *apperr.KnownError
	if errors.As(err, &known) {
		code := known.Code
		if code == "" {
			code = "rejected"
		}
		return code, "Không thực hiện được: " + known.Message
	}
	if errors.Is(err, errMCPActionUnavailable) {
		return "unavailable", "Thao tác này tạm thời chưa dùng được qua AI agent. Hãy làm trên web."
	}
	log.Printf("[MCP] thực hiện thao tác lỗi: %v", err)
	return "failed", "Không thực hiện được thao tác (máy chủ từ chối hoặc gặp lỗi). Hãy kiểm tra và làm lại trên web nếu cần."
}

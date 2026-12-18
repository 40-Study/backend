package service

import (
	"context"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
)

// Thẻ hành động giảng viên có kèm payload (nhắn phụ huynh, lịch dạy, hạn bài, xin nghỉ) và thẻ chung cho gia đình
// (sự kiện cá nhân, ghi chú đánh giá, học phí). Backend KHÔNG ghi gì: chỉ kiểm quyền bằng đúng service của API ghi, dựng lại
// payload chuẩn và gắn nhãn; web gọi API sẵn có sau khi người dùng bấm xác nhận.

const (
	aiActionMessageParent    = "message_parent"
	aiActionExtendDeadline   = "extend_assignment_deadline"
	aiActionCreateLeave      = "create_leave_request"
	aiActionPersonalEvent    = "create_personal_event"
	aiActionEvaluationNote   = "add_evaluation_note"
	aiActionOpenTuition      = "open_tuition"
	aiLeaveReasonMaxRune     = 1000
	aiEvaluationNoteMaxRunes = 500
)

func (s *AIPlatformToolService) validatePlannedAction(ctx context.Context, actor AIActor, kind, target, text string, args aiToolArgs) (dto.AIChatAction, bool) {
	switch kind {
	case aiActionPersonalEvent:
		return s.validatePersonalEvent(actor, args)
	case aiActionEvaluationNote:
		return s.validateEvaluationNote(ctx, actor, target, args, text)
	case aiActionOpenTuition:
		return s.validateOpenTuition(ctx, actor, target)
	case aiActionMessageParent, aiActionCreateSession, aiActionRescheduleSession, aiActionCancelSession, aiActionStartNow, aiActionExtendDeadline, aiActionCreateLeave:
	default:
		return dto.AIChatAction{}, false
	}
	id, err := uuid.Parse(target)
	if err != nil || actor.Role != "TEACHER" {
		return dto.AIChatAction{}, false
	}
	switch kind {
	case aiActionMessageParent:
		return s.validateMessageParent(ctx, actor, id, text)
	case aiActionExtendDeadline:
		return s.validateExtendDeadline(ctx, actor, id, args)
	case aiActionCreateLeave:
		return s.validateLeaveRequest(ctx, actor, id, args)
	}
	return s.validateScheduleAction(ctx, actor, kind, id, args)
}

// message_parent: phụ huynh có liên kết active với một học sinh giảng viên đang dạy và cho phép liên hệ giảng viên, cùng luật
// với guard tạo cuộc trò chuyện (TeacherReach), nên POST /conversations/direct sau đó không bị từ chối vì quan hệ.
func (s *AIPlatformToolService) validateMessageParent(ctx context.Context, actor AIActor, parentID uuid.UUID, text string) (dto.AIChatAction, bool) {
	if text == "" || parentID == actor.UserID || s.d.TeacherReach == nil {
		return dto.AIChatAction{}, false
	}
	if ok, err := s.d.TeacherReach.IsParentOfTaughtStudent(ctx, actor.UserID, parentID); err != nil || !ok {
		return dto.AIChatAction{}, false
	}
	name, ok := s.userDisplayName(ctx, parentID)
	if !ok {
		return dto.AIChatAction{}, false
	}
	return dto.AIChatAction{Kind: aiActionMessageParent, TargetID: parentID.String(), Label: "Gửi tin nhắn cho phụ huynh " + name, Href: "/messages",
		Text: text, RecipientUserID: parentID.String()}, true
}

// extend_assignment_deadline: bài tập giảng viên quản lý (AssignmentService.CanManage), hạn mới ở tương lai và sau hạn hiện tại.
// Chỉ có API dời hạn cho cả bài (PUT /assignments/:id {end_time}); chưa có dời hạn riêng từng học sinh.
func (s *AIPlatformToolService) validateExtendDeadline(ctx context.Context, actor AIActor, id uuid.UUID, args aiToolArgs) (dto.AIChatAction, bool) {
	due, ok := aiParseActionTime(args.str("due_at"))
	if !ok || s.d.Assignment == nil || !due.After(s.now()) {
		return dto.AIChatAction{}, false
	}
	if can, err := s.d.Assignment.CanManage(ctx, id, actor.UserID, false); err != nil || !can {
		return dto.AIChatAction{}, false
	}
	a, err := s.d.Assignment.GetByID(ctx, id, true)
	if err != nil || a == nil || a.EndTime == nil {
		return dto.AIChatAction{}, false
	}
	current := *a.EndTime
	if !due.After(current) {
		return dto.AIChatAction{}, false
	}
	return dto.AIChatAction{Kind: aiActionExtendDeadline, TargetID: id.String(), Href: "/teacher/assignments/" + id.String() + "/submissions",
		Label:   "Dời hạn nộp bài \"" + aiClip(a.Title, 100) + "\" từ " + current.In(vnZone).Format("02/01/2006 15:04") + " sang " + due.Format("02/01/2006 15:04"),
		Payload: map[string]interface{}{"assignment_id": id.String(), "end_time": due.Format(time.RFC3339), "previous_end_time": current.In(vnZone).Format(time.RFC3339)}}, true
}

// leaveRequestConsequence: câu hệ quả hiển thị trong bản xem trước, để người dùng không xác nhận mà tưởng đơn chỉ "chờ duyệt".
// Lớp tổ chức: đơn chờ tổ chức duyệt. Lớp cá nhân không có ai duyệt nên đơn được duyệt ngay; nếu người xin nghỉ là người đang dạy
// buổi và không có người dạy thay thì buổi bị huỷ ngay (bài dồn sang buổi sau, học viên và phụ huynh được báo).
func leaveRequestConsequence(personalClass bool) string {
	if !personalClass {
		return "Đơn sẽ chờ tổ chức duyệt."
	}
	return "Lớp cá nhân nên đơn được duyệt ngay, không cần ai duyệt; buổi có thể bị huỷ ngay (bài dồn sang buổi sau, học viên và phụ huynh được báo)."
}

// create_leave_request: đơn xin nghỉ theo từng buổi (POST /me/leave-requests {session_id, reason}); giảng viên của lớp hoặc người dạy
// thay buổi đó, buổi chưa kết thúc và chưa huỷ. Trùng đơn và người dạy thay do TeacherLeaveRequestService kiểm lúc xác nhận.
func (s *AIPlatformToolService) validateLeaveRequest(ctx context.Context, actor AIActor, sessionID uuid.UUID, args aiToolArgs) (dto.AIChatAction, bool) {
	reason := aiClip(args.str("reason"), aiLeaveReasonMaxRune)
	if reason == "" || s.d.Schedule == nil {
		return dto.AIChatAction{}, false
	}
	sess, err := s.d.Schedule.sessionClass(ctx, sessionID)
	if err != nil {
		return dto.AIChatAction{}, false
	}
	teaches := sess.SubstituteTeacherID != nil && *sess.SubstituteTeacherID == actor.UserID
	if classes, err := s.teacherClasses(ctx, actor.UserID); err == nil {
		for i := range classes {
			teaches = teaches || classes[i].ID == sess.ClassID
		}
	}
	start, errStart := sess.StartTime.On(sess.Date, vnZone)
	end, errEnd := sess.EndTime.On(sess.Date, vnZone)
	if !teaches || errStart != nil || errEnd != nil || sess.Status != "scheduled" || !end.After(s.now()) {
		return dto.AIChatAction{}, false
	}
	return dto.AIChatAction{Kind: aiActionCreateLeave, TargetID: sessionID.String(), Href: "/teacher/classes/" + sess.ClassID.String(),
		Label:   "Xin nghỉ buổi " + aiClockLabel(start, end) + " " + aiClassLabel(s.className(ctx, sess.ClassID)) + ". " + leaveRequestConsequence(sess.Class.OrganizationID == nil),
		Payload: map[string]interface{}{"session_id": sessionID.String(), "class_id": sess.ClassID.String(), "reason": reason}}, true
}

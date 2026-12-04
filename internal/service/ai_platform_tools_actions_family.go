package service

import (
	"context"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
)

const (
	aiEventTitleMax = 255
	aiEventNoteMax  = 1000
)

// create_personal_event: mọi vai; chỉ chuẩn hoá giờ (POST /me/events cần start_time và end_time RFC3339, thiếu end_at thì 1 giờ).
func (s *AIPlatformToolService) validatePersonalEvent(actor AIActor, args aiToolArgs) (dto.AIChatAction, bool) {
	switch actor.Role {
	case "TEACHER", "PARENT", "STUDENT":
	default:
		return dto.AIChatAction{}, false
	}
	title := aiClip(args.str("title"), aiEventTitleMax)
	start, ok := aiParseActionTime(args.str("start_at"))
	if title == "" || !ok || !start.After(s.now()) {
		return dto.AIChatAction{}, false
	}
	end := start.Add(time.Hour)
	if raw := args.str("end_at"); raw != "" {
		var okEnd bool
		if end, okEnd = aiParseActionTime(raw); !okEnd || !end.After(start) {
			return dto.AIChatAction{}, false
		}
	}
	payload := map[string]interface{}{"title": title, "start_time": start.Format(time.RFC3339), "end_time": end.Format(time.RFC3339), "is_all_day": false}
	if note := aiClip(args.str("note"), aiEventNoteMax); note != "" {
		payload["description"] = note
	}
	return dto.AIChatAction{Kind: aiActionPersonalEvent, Href: "/schedule", Payload: payload,
		Label: "Thêm vào lịch cá nhân: " + title + " (" + aiClockLabel(start, end) + ")"}, true
}

// add_evaluation_note: phụ huynh có liên kết active với quyền xem tiến độ (đúng luật của POST …/session-evaluations/:evalId/note),
// phiếu thuộc đúng con đó, lời nhắn tối đa 500 ký tự. Không đọc phiếu qua service đọc vì nó đánh dấu "đã xem".
func (s *AIPlatformToolService) validateEvaluationNote(ctx context.Context, actor AIActor, evalTarget string, args aiToolArgs, text string) (dto.AIChatAction, bool) {
	evalID, errEval := uuid.Parse(evalTarget)
	childID, errChild := uuid.Parse(args.str("child_id"))
	note := text
	if v := args.str("note"); v != "" {
		note = v
	}
	if errEval != nil || errChild != nil || actor.Role != "PARENT" || s.d.ParentStudents == nil || s.d.DB == nil || note == "" {
		return dto.AIChatAction{}, false
	}
	rel, err := verifyParentChildRelation(ctx, s.d.ParentStudents, actor.UserID, childID)
	if err != nil || !rel.CanViewProgress {
		return dto.AIChatAction{}, false
	}
	var title string
	err = s.d.DB.WithContext(ctx).Raw(`SELECT session_title FROM session_evaluations WHERE id = ? AND student_id = ?`, evalID, childID).Scan(&title).Error
	if err != nil || title == "" {
		return dto.AIChatAction{}, false
	}
	return dto.AIChatAction{Kind: aiActionEvaluationNote, TargetID: evalID.String(), Href: "/parent/children/" + childID.String(), Text: aiClip(note, aiEvaluationNoteMaxRunes),
		Label:   "Gửi lời nhắn cho giảng viên về buổi \"" + aiClip(title, 100) + "\"",
		Payload: map[string]interface{}{"child_id": childID.String(), "evaluation_id": evalID.String(), "note": aiClip(note, aiEvaluationNoteMaxRunes)}}, true
}

// open_tuition: chỉ điều hướng tới tab Học phí của con đang liên kết; việc thanh toán vẫn là luồng người dùng tự làm trên trang.
func (s *AIPlatformToolService) validateOpenTuition(ctx context.Context, actor AIActor, target string) (dto.AIChatAction, bool) {
	childID, err := uuid.Parse(target)
	if err != nil || actor.Role != "PARENT" || s.d.ParentStudents == nil {
		return dto.AIChatAction{}, false
	}
	if _, err := verifyParentChildRelation(ctx, s.d.ParentStudents, actor.UserID, childID); err != nil {
		return dto.AIChatAction{}, false
	}
	name, ok := s.userDisplayName(ctx, childID)
	if !ok {
		return dto.AIChatAction{}, false
	}
	return dto.AIChatAction{Kind: aiActionOpenTuition, TargetID: childID.String(), Label: "Xem học phí của " + name,
		Href: "/parent/children/" + childID.String() + "?tab=tuition"}, true
}

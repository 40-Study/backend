package service

// Hỏi AI trong phòng live, phía GIẢNG VIÊN của buổi: cùng agent root_edu nhưng có actor token, nên agent gọi được tool nền
// tảng của giảng viên (ngữ cảnh buổi live, soạn bản nháp bài tập...) và đề xuất thẻ hành động ("Giao ngay"). Học sinh
// không bao giờ đi nhánh này: không có actor, không có tool, prompt vẫn bám lời giảng như cũ.

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/aiharness"
	"study.com/v1/internal/dto"
)

// SetPlatformTools nối cổng tool nền tảng cho giảng viên hỏi AI trong phòng live (nil = phòng live chỉ hỏi đáp bài giảng).
func (s *StudyAssistService) SetPlatformTools(p *AIPlatformToolService) { s.platform = p }

// liveTeacherAgent: lượt hỏi này của giảng viên phụ trách một buổi live và cổng tool đã nối.
func (s *StudyAssistService) liveTeacherAgent(role string, req StudyAskRequest) bool {
	return req.Teacher && req.SessionID != "" && s.platform != nil && normalizeHarnessRole(role) == "TEACHER"
}

// buildTeacherLivePrompt: lời nhắn của giảng viên kèm chỉ dẫn dùng tool của buổi live (không ép bám lời giảng như học sinh).
func buildTeacherLivePrompt(question, sessionID string, segCount int) string {
	return fmt.Sprintf("Bạn đang hỗ trợ GIÁO VIÊN trong buổi học trực tiếp (session_id=%s; đã có %d đoạn lời giảng trong ngữ cảnh).\n"+
		"Giáo viên nhắn: %s\n\n"+
		"- Hỏi về bài giảng: trả lời bám nội dung đã giảng, trích mốc [MM:SS] khi nhắc lại lời giảng.\n"+
		"- Nhờ soạn/giao bài tập: nếu chủ đề là phần vừa giảng thì gọi get_live_session_context trước; soạn rồi gọi draft_live_assignment "+
		"(bài code luôn kèm reference_solution); stored=false thì sửa theo mismatches và gọi lại; sau đó propose_action "+
		"kind=create_live_assignment target_id=<draft_id>. Không bao giờ nói đã giao: giáo viên phải bấm \"Giao ngay\" trên thẻ.\n"+
		"- Hỏi về lớp (ai đang mất tập trung, câu hỏi nhanh, chat): dùng get_livestream_room_overview / get_livestream_chat với session_id trên.",
		sessionID, segCount, question)
}

// teacherLiveRun gắn actor token + thẻ hành động cho run của giảng viên; trả hàm kiểm thẻ cho event cuối.
func (s *StudyAssistService) teacherLiveRun(ctx context.Context, body *aiharness.RunBody, secret string, userID uuid.UUID) func(map[string]interface{}) []dto.AIChatAction {
	runID := uuid.NewString()
	token := MintAIActorToken(secret, userID, "TEACHER", runID, studyAskTimeout, time.Now())
	if token == "" {
		return nil
	}
	body.RunID = runID
	if body.Bundle == nil {
		body.Bundle = map[string]any{}
	}
	body.Bundle["platform_actor"] = token
	actor := AIActor{UserID: userID, Role: "TEACHER"}
	return func(outputs map[string]interface{}) []dto.AIChatAction {
		if len(outputs) == 0 {
			return nil
		}
		if out := s.platform.ValidateActions(ctx, actor, outputs); len(out) > 0 {
			return out
		}
		return nil
	}
}

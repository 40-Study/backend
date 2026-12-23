package service

// Tool AI/MCP cho giảng viên ĐANG dạy live: đọc ngữ cảnh buổi (lời giảng gần đây, chương, bài đã giao) và soạn bản nháp
// bài tập (draft_live_assignment). Thẻ create_live_assignment chỉ hiện khi bản nháp còn và vẫn thuộc giảng viên; bài chỉ
// được tạo khi giảng viên bấm "Giao ngay" (POST /api/assignments/ai-drafts/:id/publish hoặc confirm_action qua MCP).

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
)

const (
	aiActionCreateLiveAssignment = "create_live_assignment"
	liveContextRecentSeconds     = 300
	liveContextMaxChars          = 6000
	liveContextMaxChapters       = 8
	liveContextMaxAssignments    = 30
)

// SetLiveTeaching nối service bản nháp bài live (gọi một lần lúc khởi tạo app; nil = hai tool trả "unavailable").
func (s *AIPlatformToolService) SetLiveTeaching(d *LiveAssignmentDraftService) { s.liveDrafts = d }

func init() {
	teacher := []string{"TEACHER"}
	aiPlatformTools["get_live_session_context"] = aiToolSpec{roles: teacher, run: (*AIPlatformToolService).toolLiveSessionContext}
	aiPlatformTools["draft_live_assignment"] = aiToolSpec{roles: teacher, run: (*AIPlatformToolService).toolDraftLiveAssignment}
}

func (s *AIPlatformToolService) toolLiveSessionContext(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	if s.liveDrafts == nil {
		return nil, errAIToolDependency
	}
	id, err := args.id("session_id", "buổi livestream")
	if err != nil {
		return nil, err
	}
	return s.liveDrafts.LiveContext(ctx, actor.UserID, id)
}

func (s *AIPlatformToolService) toolDraftLiveAssignment(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	if s.liveDrafts == nil {
		return nil, errAIToolDependency
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return nil, aiToolErr(AIToolInvalidArgs, "Tham số không hợp lệ.")
	}
	var in LiveDraftInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, aiToolErr(AIToolInvalidArgs, "Tham số không đúng kiểu (test_cases/questions phải là danh sách đối tượng, số phải là số).")
	}
	return s.liveDrafts.Draft(ctx, actor.UserID, in)
}

// validateLiveAssignmentAction dựng thẻ "Giao bài" từ bản nháp của chính giảng viên (AI không tự đặt nội dung thẻ).
func (s *AIPlatformToolService) validateLiveAssignmentAction(ctx context.Context, actor AIActor, target string) (dto.AIChatAction, bool) {
	draftID, err := uuid.Parse(target)
	if err != nil || actor.Role != "TEACHER" || s.liveDrafts == nil {
		return dto.AIChatAction{}, false
	}
	d, err := s.liveDrafts.Peek(ctx, actor.UserID, draftID)
	if err != nil {
		return dto.AIChatAction{}, false
	}
	return dto.AIChatAction{Kind: aiActionCreateLiveAssignment, TargetID: d.ID.String(), Label: "Giao bài: " + aiClip(d.Title, 120),
		Payload: map[string]interface{}{"kind": d.Kind, "title": d.Title, "session_id": d.SessionID.String(), "duration_minutes": d.DurationMinutes,
			"tests_total": len(d.TestCases), "tests_hidden": d.hiddenTests(), "questions": len(d.Questions),
			"languages": strings.Join(d.Languages, ", "), "verification": d.Verification}}, true
}

// LiveContext: ngữ cảnh buổi live cho AI của giảng viên quản trị buổi.
func (s *LiveAssignmentDraftService) LiveContext(ctx context.Context, actorID, sessionID uuid.UUID) (map[string]interface{}, error) {
	if err := s.requireManager(ctx, actorID, sessionID); err != nil {
		return nil, err
	}
	out := map[string]interface{}{"session_id": sessionID.String(), "has_transcript": false}
	if s.lecture != nil {
		if lec, err := s.lecture.LoadContext(ctx, "study:live:"+sessionID.String()); err == nil && lec != nil {
			recent := recentLiveSegments(lec.Segments)
			out["has_transcript"] = len(lec.Segments) > 0
			out["transcript_recent"] = recent
			chapters := make([]map[string]interface{}, 0, liveContextMaxChapters)
			for i := len(lec.Chapters) - 1; i >= 0 && len(chapters) < liveContextMaxChapters; i-- {
				c := lec.Chapters[i]
				chapters = append(chapters, map[string]interface{}{"title": c.Title, "summary": aiClip(strings.Join(c.KeyPoints, "; "), 600)})
			}
			out["chapters"] = chapters
		}
	}
	list, err := s.assignments.GetBySession(ctx, actorID, false, sessionID, 1, liveContextMaxAssignments)
	if err != nil {
		return nil, err
	}
	assignments := make([]map[string]interface{}, 0, len(list.Data))
	for _, a := range list.Data {
		row := map[string]interface{}{"id": a.ID.String(), "title": a.Title, "kind": assignmentKind(a.Language, a.StarterCode), "published": a.IsPublished}
		if a.EndTime != nil {
			row["end_time"] = *a.EndTime
		}
		assignments = append(assignments, row)
	}
	out["assignments"] = assignments
	return out, nil
}

// recentLiveSegments: các đoạn lời giảng trong ~5 phút cuối, giữ phần mới nhất trong giới hạn ký tự.
func recentLiveSegments(segments []StudySegment) []map[string]interface{} {
	from := lastSegmentEnd(segments) - liveContextRecentSeconds
	picked := []map[string]interface{}{}
	total := 0
	for i := len(segments) - 1; i >= 0; i-- {
		seg := segments[i]
		if seg.End < from || strings.TrimSpace(seg.Text) == "" {
			continue
		}
		total += len([]rune(seg.Text))
		if total > liveContextMaxChars {
			break
		}
		speaker := "GV"
		if seg.SpeakerRole == "student" {
			speaker = "HS"
		}
		picked = append(picked, map[string]interface{}{"start": seg.Start, "end": seg.End, "speaker": speaker, "text": seg.Text})
	}
	for i, j := 0, len(picked)-1; i < j; i, j = i+1, j-1 {
		picked[i], picked[j] = picked[j], picked[i]
	}
	return picked
}

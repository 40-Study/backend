package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"

	"study.com/v1/internal/config"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// sessionEvalLLM trừu tượng hoá lời gọi LLM để dễ test (mock trong unit test, Viettel AI thật ở runtime).
type sessionEvalLLM interface {
	Configured() bool
	ModelName() string
	Evaluate(ctx context.Context, payload sessionEvalPromptPayload) (*dto.SessionAIAnalysisDTO, error)
}

type sessionEvalPromptPayload struct {
	SourceType         string                          `json:"source_type"` // video | live
	StudentName        string                          `json:"student_name"`
	SessionTitle       string                          `json:"session_title"`
	ContextTitle       string                          `json:"context_title"`
	DurationSeconds    int                             `json:"duration_seconds"`
	ActiveSeconds      int                             `json:"active_seconds"`
	OverallScore       int                             `json:"overall_score"`
	FocusScore         *int                            `json:"focus_score"`
	EngagementScore    *int                            `json:"engagement_score"`
	ComprehensionScore *int                            `json:"comprehension_score"`
	DisciplineScore    *int                            `json:"discipline_score"`
	PerformanceBand    string                          `json:"performance_band"`
	RiskLevel          string                          `json:"risk_level"`
	FocusLabel         *string                         `json:"focus_label,omitempty"`
	ScoreDelta         *float64                        `json:"score_delta,omitempty"`
	Metrics            dto.SessionEvaluationMetricsDTO `json:"metrics"`
	Timeline           []dto.SessionTimelineSegmentDTO `json:"timeline"`
	// Attention bins, intervention quizzes, chapters and camera mode of the learner (study_session_analytics_evidence.go).
	*StudyEvidence
}

type viettelSessionEvalLLM struct {
	design *OpenDesignService
}

func newViettelSessionEvalLLM(cfg *config.Config) *viettelSessionEvalLLM {
	if cfg == nil {
		return nil
	}
	return &viettelSessionEvalLLM{design: NewOpenDesignService(cfg)}
}

func (v *viettelSessionEvalLLM) Configured() bool {
	return v != nil && v.design != nil && v.design.Configured()
}

func (v *viettelSessionEvalLLM) ModelName() string {
	if v == nil || v.design == nil || v.design.cfg == nil {
		return ""
	}
	return strings.TrimSpace(v.design.cfg.ViettelAIModel)
}

const sessionEvalSystemPrompt = `Bạn là chuyên gia cố vấn học tập AI của nền tảng giáo dục 40Study (ForteX).
Nhiệm vụ: Đánh giá hiệu suất một buổi học (video bài giảng hoặc buổi học trực tuyến) của học sinh dựa CHÍNH XÁC trên dữ liệu telemetry JSON được cung cấp, để gửi báo cáo cho phụ huynh và học sinh cùng xem.

Nguyên tắc sư phạm:
1. Chỉ dẫn chứng số liệu và mốc thời gian có trong JSON đầu vào; không bịa đặt sự kiện hay nội dung ngoài dữ liệu.
2. Giọng văn tiếng Việt chuẩn mực, ấm áp, khách quan, mang tính xây dựng và khích lệ (không phán xét nặng nề, không quy chụp tính cách).
3. Nếu có rewind_hotspots (đoạn tua lại nhiều lần), nêu rõ mốc thời gian (ví dụ 04:10–04:40) và gợi ý ôn lại.
4. Nếu là buổi học trực tuyến (source_type="live"), nhấn mạnh sự đúng giờ, tỷ lệ hiện diện, mức tương tác chat và kết quả câu hỏi nhanh (nếu có).
5. Trả về DUY NHẤT một JSON object hợp lệ (không markdown, không giải thích ngoài JSON) đúng schema:
{
  "headline": "1 câu tiêu đề súc tích nổi bật nhất (<= 140 ký tự)",
  "summary": "Đoạn tổng quan 2-4 câu sắc sảo dành cho phụ huynh và học sinh",
  "strengths": ["2-3 điểm mạnh cụ thể có số liệu"],
  "areas_to_improve": ["1-3 điểm cần cải thiện cụ thể"],
  "parent_action_items": ["2-3 gợi ý đồng hành tích cực cho phụ huynh tại nhà"],
  "student_next_steps": ["2-3 bước hành động cụ thể tiếp theo cho học sinh"],
  "topic_mastery": "1-2 câu nhận định mức độ nắm bắt nội dung bài học",
  "key_moments": [
    {"timestamp_label": "04:10–04:40", "from_seconds": 250, "to_seconds": 280, "kind": "struggle", "description": "Mô tả ngắn gọn"}
  ]
}
6. Mức hiểu bài CHỈ được kết luận từ comprehension_score (điểm câu hỏi kiểm tra học sinh đã trả lời). Nếu comprehension_score là null
   (metrics.comprehension_evidence = "none") thì KHÔNG được viết rằng học sinh đã hiểu/nắm vững/chưa hiểu bài; xem hết video hay tập trung
   tốt KHÔNG chứng minh đã hiểu. Khi đó topic_mastery nói rõ chưa có câu hỏi kiểm tra nên chưa đánh giá được, và student_next_steps
   gợi ý làm "Tổng kết & luyện tập".
Trong key_moments, kind chỉ thuộc ["strength","struggle","distraction"]; from_seconds/to_seconds có thể bỏ qua nếu không gắn mốc giây cụ thể.`

func (v *viettelSessionEvalLLM) Evaluate(ctx context.Context, payload sessionEvalPromptPayload) (*dto.SessionAIAnalysisDTO, error) {
	if !v.Configured() {
		return nil, fmt.Errorf("viettel ai not configured")
	}
	userJSON, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	reqBody, err := json.Marshal(map[string]interface{}{
		"model": v.ModelName(),
		"messages": []DesignMessage{
			{Role: "system", Content: sessionEvalSystemPrompt},
			{Role: "user", Content: string(userJSON)},
		},
		"stream":                   false,
		"temperature":              0.35,
		v.design.tokenLimitParam(): 1800,
	})
	if err != nil {
		return nil, err
	}

	callCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(callCtx, http.MethodPost, v.design.endpoint(), bytes.NewReader(reqBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+v.design.cfg.ViettelAIAPIKey)

	res, err := v.design.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("viettel ai http %d", res.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 256*1024+1))
	if err != nil || len(raw) > 256*1024 {
		return nil, fmt.Errorf("viettel ai response read error")
	}
	var envelope struct {
		Choices []struct {
			Message      DesignMessage `json:"message"`
			FinishReason string        `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil || len(envelope.Choices) == 0 {
		return nil, fmt.Errorf("viettel ai invalid envelope")
	}
	return parseSessionAIAnalysis(envelope.Choices[0].Message.Content)
}

func parseSessionAIAnalysis(raw string) (*dto.SessionAIAnalysisDTO, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	s = strings.TrimSpace(s)
	if start, end := strings.IndexByte(s, '{'), strings.LastIndexByte(s, '}'); start >= 0 && end > start {
		s = s[start : end+1]
	}
	var out dto.SessionAIAnalysisDTO
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return nil, fmt.Errorf("parse ai analysis json: %w", err)
	}
	out.Headline = strings.TrimSpace(out.Headline)
	out.Summary = strings.TrimSpace(out.Summary)
	out.TopicMastery = strings.TrimSpace(out.TopicMastery)
	if out.Headline == "" || out.Summary == "" {
		return nil, fmt.Errorf("ai analysis missing headline or summary")
	}
	out.Strengths = sanitizeTextList(out.Strengths, 5)
	out.AreasToImprove = sanitizeTextList(out.AreasToImprove, 5)
	out.ParentActionItems = sanitizeTextList(out.ParentActionItems, 5)
	out.StudentNextSteps = sanitizeTextList(out.StudentNextSteps, 5)
	if len(out.Strengths) == 0 || len(out.ParentActionItems) == 0 {
		return nil, fmt.Errorf("ai analysis missing strengths or parent_action_items")
	}
	validMoments := make([]dto.SessionKeyMomentDTO, 0, len(out.KeyMoments))
	for _, m := range out.KeyMoments {
		m.TimestampLabel = strings.TrimSpace(m.TimestampLabel)
		m.Description = strings.TrimSpace(m.Description)
		if m.TimestampLabel == "" || m.Description == "" {
			continue
		}
		switch m.Kind {
		case "strength", "struggle", "distraction":
		default:
			m.Kind = "strength"
		}
		validMoments = append(validMoments, m)
		if len(validMoments) >= 6 {
			break
		}
	}
	out.KeyMoments = validMoments
	return &out, nil
}

func sanitizeTextList(in []string, max int) []string {
	out := make([]string, 0, len(in))
	for _, item := range in {
		t := strings.TrimSpace(item)
		if t == "" {
			continue
		}
		out = append(out, t)
		if len(out) >= max {
			break
		}
	}
	return out
}

func runHybridAIEvaluation(ctx context.Context, llm sessionEvalLLM, payload sessionEvalPromptPayload, fallback dto.SessionAIAnalysisDTO) (dto.SessionAIAnalysisDTO, string, string) {
	if llm != nil && llm.Configured() {
		aiRes, err := llm.Evaluate(ctx, payload)
		if err == nil && aiRes != nil {
			// Bảo toàn các key moments có mốc giây từ fallback nếu LLM không xuất mốc nào
			if len(aiRes.KeyMoments) == 0 && len(fallback.KeyMoments) > 0 {
				aiRes.KeyMoments = fallback.KeyMoments
			}
			if aiRes.TopicMastery == "" {
				aiRes.TopicMastery = fallback.TopicMastery
			}
			// Không có câu hỏi kiểm tra thì AI không được kết luận con đã hiểu/chưa hiểu: mục "mức hiểu bài" lấy câu cố định
			// của luật và bỏ những câu khẳng định mức hiểu trong phần văn AI viết (prompt đã dặn, đây là chốt chặn).
			if payload.ComprehensionScore == nil {
				aiRes.TopicMastery = fallback.TopicMastery
				*aiRes = stripComprehensionClaims(*aiRes)
				if aiRes.Headline == "" {
					aiRes.Headline = fallback.Headline
				}
			}
			return *aiRes, model.EvaluationSourceAILLM, llm.ModelName()
		}
		log.Printf("[SessionEvaluation] AI LLM fallback to rule_based (%s %s): %v", payload.SourceType, payload.SessionTitle, err)
	}
	return fallback, model.EvaluationSourceRuleBased, "rule_based_v1"
}

// comprehensionClaim: câu khẳng định mức hiểu bài (đã hiểu, nắm vững, tiếp thu tốt...). Dùng để lọc khi không có bằng chứng quiz,
// hoặc khi phụ huynh không có quyền xem điểm (câu kiểu "trả lời đúng 4/5 câu" cũng bị lọc).
var comprehensionClaim = regexp.MustCompile(`(?i)(hiểu bài|hiểu rõ|đã hiểu|chưa hiểu|nắm vững|nắm bài|nắm bắt|nắm chắc|tiếp thu|hiểu được|hiểu nội dung|câu hỏi (ôn tập|kiểm tra)|trả lời đúng|điểm hiểu|quiz)`)

// splitSentences tách đoạn văn theo dấu kết câu, giữ dấu.
func splitSentences(text string) []string {
	out := []string{}
	start := 0
	runes := []rune(text)
	for i, r := range runes {
		if r == '.' || r == '!' || r == '?' {
			if i+1 == len(runes) || runes[i+1] == ' ' || runes[i+1] == '\n' {
				out = append(out, string(runes[start:i+1]))
				start = i + 1
			}
		}
	}
	if start < len(runes) {
		out = append(out, string(runes[start:]))
	}
	return out
}

func dropClaimSentences(text string) string {
	kept := []string{}
	for _, sentence := range splitSentences(text) {
		if strings.TrimSpace(sentence) != "" && !comprehensionClaim.MatchString(sentence) {
			kept = append(kept, strings.TrimSpace(sentence))
		}
	}
	return strings.Join(kept, " ")
}

func dropClaimItems(items []string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		if !comprehensionClaim.MatchString(item) {
			out = append(out, item)
		}
	}
	return out
}

// stripComprehensionClaims bỏ mọi câu/ý nói về mức hiểu bài hoặc kết quả câu hỏi kiểm tra. Headline bị trúng thì giữ nguyên
// phần trước dấu phẩy/“với” nếu còn ý, không thì để trống cho UI dùng tiêu đề mặc định.
func stripComprehensionClaims(a dto.SessionAIAnalysisDTO) dto.SessionAIAnalysisDTO {
	a.Summary = dropClaimSentences(a.Summary)
	if comprehensionClaim.MatchString(a.Headline) {
		a.Headline = ""
	}
	a.Strengths = dropClaimItems(a.Strengths)
	a.AreasToImprove = dropClaimItems(a.AreasToImprove)
	kept := make([]dto.SessionKeyMomentDTO, 0, len(a.KeyMoments))
	for _, m := range a.KeyMoments {
		if !comprehensionClaim.MatchString(m.Description) {
			kept = append(kept, m)
		}
	}
	a.KeyMoments = kept
	return a
}

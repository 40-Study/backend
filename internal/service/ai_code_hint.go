package service

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/grpc/ai"
)

const (
	aiHintSourceMaxRunes  = 20000
	aiHintLanguageMaxLen  = 50
	aiHintAssistantTokens = 512
)

// CodeHintProblem: ngữ cảnh ĐÃ kiểm quyền cho một yêu cầu gợi ý. SampleTests chỉ nên chứa test công khai; prompt
// vẫn lọc Hidden lần nữa (phòng thủ hai lớp: test ẩn không bao giờ tới AI dù nguồn trả nhầm).
type CodeHintProblem struct {
	Title       string
	Description string
	SampleTests []CodeHintSample
	// LastVerdict: verdict của bài nộp cuối ĐÃ chấm (bảng submissions hoặc exercise_submissions); "" nếu chưa có.
	LastVerdict string
}

type CodeHintSample struct {
	Input          string
	ExpectedOutput string
	Hidden         bool
}

// CodeHintContextSource: tra đề + bài nộp cuối, kiểm người gọi được làm bài (không thấy -> 404, khoá -> 403).
// submissionID != nil: bài nộp đó phải của chính người gọi và đúng bài tập, không thì 404.
type CodeHintContextSource interface {
	AssignmentProblem(ctx context.Context, assignmentID, userID uuid.UUID, isAdmin bool, submissionID *uuid.UUID) (*CodeHintProblem, error)
	LessonExerciseProblem(ctx context.Context, contentID, userID uuid.UUID, isAdmin bool, submissionID *uuid.UUID) (*CodeHintProblem, error)
}

// AIHintUnavailableError: AI tắt khi xin gợi ý. Contract C2: vẫn trả 503 ai_unavailable NHƯNG kèm error_category
// (rule-based, không cần AI) để web hiện ít nhất loại lỗi.
type AIHintUnavailableError struct {
	ErrorCategory *string
	HintLevel     int
}

func (e *AIHintUnavailableError) Error() string { return ErrAIUnavailable.Message }
func (e *AIHintUnavailableError) Unwrap() error { return ErrAIUnavailable }

// ErrorCategoryFromVerdict (rule-based) đổi verdict chấm bài sang error_category của contract. Hai bảng dùng hai
// bộ tên: submissions (model.Verdict*: time_limit_exceeded, memory_limit_exceeded) và exercise_submissions
// (trạng thái judge viết thường: time_limit, memory_limit). accepted/pending/không rõ -> nil.
func ErrorCategoryFromVerdict(verdict string) *string {
	var c string
	switch strings.ToLower(strings.TrimSpace(verdict)) {
	case "compilation_error":
		c = "syntax"
	case "runtime_error":
		c = "runtime"
	case "memory_limit_exceeded", "memory_limit":
		c = "mle"
	case "time_limit_exceeded", "time_limit":
		c = "tle"
	case "wrong_answer":
		c = "wrong_answer"
	default:
		return nil
	}
	return &c
}

func parseOptionalUUID(raw *string, field string) (*uuid.UUID, error) {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil, nil
	}
	id, err := uuid.Parse(strings.TrimSpace(*raw))
	if err != nil {
		return nil, aiInvalid(field + " không hợp lệ.")
	}
	return &id, nil
}

type codeHintTarget struct {
	assignmentID, contentID, submissionID *uuid.UUID
}

func validateCodeHint(req *dto.AICodeHintRequest) (codeHintTarget, error) {
	var t codeHintTarget
	if req.HintLevel < 1 || req.HintLevel > 3 {
		return t, aiInvalid("hint_level phải là 1, 2 hoặc 3.")
	}
	req.Language = strings.TrimSpace(req.Language)
	if req.Language == "" || len(req.Language) > aiHintLanguageMaxLen {
		return t, aiInvalid("Ngôn ngữ lập trình không hợp lệ.")
	}
	if strings.TrimSpace(req.SourceCode) == "" || utf8.RuneCountInString(req.SourceCode) > aiHintSourceMaxRunes {
		return t, aiInvalid("Mã nguồn phải từ 1 đến 20000 ký tự.")
	}
	var err error
	if t.assignmentID, err = parseOptionalUUID(req.AssignmentID, "assignment_id"); err != nil {
		return t, err
	}
	if t.contentID, err = parseOptionalUUID(req.LessonContentID, "lesson_content_id"); err != nil {
		return t, err
	}
	if (t.assignmentID == nil) == (t.contentID == nil) {
		return t, aiInvalid("Cần đúng một trong assignment_id hoặc lesson_content_id.")
	}
	t.submissionID, err = parseOptionalUUID(req.LastSubmissionID, "last_submission_id")
	return t, err
}

// CodeHint: gợi ý theo hint_level, không bao giờ đưa lời giải hoàn chỉnh (aiHintSystemPrompt). Không trừ xu.
func (s *AIAssistantService) CodeHint(ctx context.Context, userID uuid.UUID, isAdmin bool, req dto.AICodeHintRequest) (*dto.AICodeHintResponse, error) {
	target, err := validateCodeHint(&req)
	if err != nil {
		return nil, err
	}
	if s.hints == nil {
		return nil, &AIHintUnavailableError{HintLevel: req.HintLevel}
	}
	var problem *CodeHintProblem
	if target.assignmentID != nil {
		problem, err = s.hints.AssignmentProblem(ctx, *target.assignmentID, userID, isAdmin, target.submissionID)
	} else {
		problem, err = s.hints.LessonExerciseProblem(ctx, *target.contentID, userID, isAdmin, target.submissionID)
	}
	if err != nil {
		return nil, err
	}
	category := ErrorCategoryFromVerdict(problem.LastVerdict)
	unavailable := &AIHintUnavailableError{ErrorCategory: category, HintLevel: req.HintLevel}
	// AI harness (TutorAgent + Socratic gate) khi cờ "code-hint" bật; assignment được chấm điểm = exam_mode.
	if hint, ok := harnessCodeHint(ctx, userID, isAdmin, problem, req, target.assignmentID != nil); ok {
		return &dto.AICodeHintResponse{Hint: hint, ErrorCategory: category, HintLevel: req.HintLevel}, nil
	}
	if s.backend == nil {
		return nil, unavailable
	}
	ctx, cancel := context.WithTimeout(ctx, aiChatTimeout)
	defer cancel()
	resp, err := s.backend.Chat(ctx, &ai.ChatRequest{
		// Mỗi lần xin gợi ý là một phiên mới: gợi ý không được nối vào lịch sử chat thường của học viên.
		SessionId:    "code-hint-" + uuid.NewString(),
		UserId:       userID.String(),
		Message:      buildCodeHintMessage(problem, req, category),
		SystemPrompt: aiHintSystemPrompt(req.HintLevel),
		MaxTokens:    aiHintAssistantTokens,
	})
	if err != nil {
		_ = logAIError("code hint", err)
		return nil, unavailable
	}
	if !resp.GetSuccess() {
		_ = logAIError("code hint", errString(resp.GetError()))
		return nil, unavailable
	}
	return &dto.AICodeHintResponse{Hint: strings.TrimSpace(resp.GetResponse()), ErrorCategory: category, HintLevel: req.HintLevel}, nil
}

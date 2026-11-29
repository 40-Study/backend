package service

import (
	"context"
	"strings"
	"unicode/utf8"

	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/grpc/ai"
)

// aiInvalid: lỗi validate body (400 ERR_VALIDATION, cùng mã với fieldValidationFailed ở handler).
func aiInvalid(msg string) error {
	return apperr.BadRequestCode("ERR_VALIDATION", msg)
}

func validateQuizGenerate(req *dto.AIQuizGenerateRequest) error {
	req.Content = strings.TrimSpace(req.Content)
	if n := utf8.RuneCountInString(req.Content); n == 0 || n > aiQuizContentMax {
		return aiInvalid("Nội dung phải từ 1 đến 20000 ký tự.")
	}
	if req.NumQuestions < 1 || req.NumQuestions > 20 {
		return aiInvalid("Số câu hỏi phải từ 1 đến 20.")
	}
	switch req.Difficulty {
	case "easy", "medium", "hard":
	default:
		return aiInvalid("Độ khó phải là easy, medium hoặc hard.")
	}
	switch req.Language {
	case "vi", "en":
	default:
		return aiInvalid("Ngôn ngữ phải là vi hoặc en.")
	}
	return nil
}

// GenerateQuiz: tạo câu hỏi nháp cho giảng viên (route gác COURSES_CREATE). Không lưu gì: giảng viên tự
// chọn câu nào đưa vào quiz qua API quiz hiện có.
func (s *AIAssistantService) GenerateQuiz(ctx context.Context, req dto.AIQuizGenerateRequest) (*dto.AIQuizGenerateResponse, error) {
	if err := validateQuizGenerate(&req); err != nil {
		return nil, err
	}
	if s.backend == nil {
		return nil, ErrAIUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, aiQuizTimeout)
	defer cancel()
	resp, err := s.backend.GenerateQuiz(ctx, &ai.GenerateQuizRequest{
		Content: req.Content, NumQuestions: int32(req.NumQuestions), Difficulty: req.Difficulty, Language: req.Language,
	})
	if err != nil {
		return nil, logAIError("generate quiz", err)
	}
	if !resp.GetSuccess() {
		return nil, logAIError("generate quiz", errString(resp.GetError()))
	}
	out := &dto.AIQuizGenerateResponse{Questions: make([]dto.AIQuizQuestion, 0, len(resp.GetQuestions()))}
	for _, q := range resp.GetQuestions() {
		choices := q.GetChoices()
		if choices == nil {
			choices = []string{} // contract: luôn là mảng (fill_blank không có lựa chọn)
		}
		out.Questions = append(out.Questions, dto.AIQuizQuestion{
			Type: q.GetType(), Question: q.GetQuestion(), Choices: choices, CorrectAnswer: q.GetCorrectAnswer(), Explanation: q.GetExplanation(),
		})
	}
	return out, nil
}

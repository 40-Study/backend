package service

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// Mã lỗi ổn định cho web. Thông điệp tiếng Việt vì web hiển thị nguyên văn lỗi 4xx.
var (
	errLivePollNotFound         = apperr.NotFound("Không tìm thấy câu hỏi nhanh.")
	errLivePollClosed           = apperr.ConflictCode("POLL_CLOSED", "Câu hỏi đã đóng, không thể bình chọn nữa.")
	errLivePollSessionNotLive   = apperr.ConflictCode("POLL_SESSION_NOT_LIVE", "Buổi học không đang diễn ra.")
	errLivePollLimit            = apperr.ConflictCode("POLL_LIMIT_REACHED", "Buổi học đã đạt số câu hỏi nhanh tối đa.")
	errLivePollInvalidOption    = apperr.BadRequestCode("POLL_INVALID_OPTION", "Lựa chọn không hợp lệ.")
	errLivePollManagerCantVote  = apperr.ForbiddenCode("POLL_MANAGER_CANNOT_VOTE", "Người dạy không bình chọn trong câu hỏi nhanh.")
	errLivePollResultsHidden    = apperr.ForbiddenCode("POLL_RESULTS_HIDDEN", "Giáo viên chưa công bố kết quả.")
	errLivePollCorrectNotChoice = apperr.BadRequestCode("POLL_INVALID", "Chỉ câu hỏi lựa chọn mới có đáp án đúng.")
)

// maxLivePollsPerSession chặn tạo câu hỏi tràn lan trong một buổi.
const maxLivePollsPerSession = 50

func errLivePollInvalid(format string, args ...any) error {
	return apperr.BadRequestCode("POLL_INVALID", fmt.Sprintf(format, args...))
}

// validLivePollInput chuẩn hoá và kiểm đầu vào tạo câu hỏi. kind=understanding luôn dùng bộ lựa chọn cố định.
func validLivePollInput(req dto.CreateLivePollDTO) (question string, options []string, kind string, err error) {
	kind = strings.TrimSpace(req.Kind)
	if kind == "" {
		kind = model.LivePollKindChoice
	}
	question = strings.TrimSpace(req.Question)
	switch kind {
	case model.LivePollKindUnderstanding:
		if req.CorrectOption != nil {
			return "", nil, "", errLivePollCorrectNotChoice
		}
		if question == "" {
			question = "Các em đã hiểu phần vừa rồi chưa?"
		}
		options = append([]string(nil), model.LivePollUnderstandingOptions...)
	case model.LivePollKindChoice:
		if options, err = cleanLivePollOptions(req.Options); err != nil {
			return "", nil, "", err
		}
		if question == "" {
			return "", nil, "", errLivePollInvalid("Câu hỏi không được để trống.")
		}
		if req.CorrectOption != nil && !livePollOptionInRange(*req.CorrectOption, len(options)) {
			return "", nil, "", errLivePollInvalidOption
		}
	default:
		return "", nil, "", errLivePollInvalid("Loại câu hỏi không hợp lệ.")
	}
	if utf8.RuneCountInString(question) > model.LivePollMaxQuestionRune {
		return "", nil, "", errLivePollInvalid("Câu hỏi tối đa %d ký tự.", model.LivePollMaxQuestionRune)
	}
	return question, options, kind, nil
}

func cleanLivePollOptions(raw []string) ([]string, error) {
	out := make([]string, 0, len(raw))
	seen := map[string]bool{}
	for _, o := range raw {
		o = strings.TrimSpace(o)
		if o == "" {
			return nil, errLivePollInvalid("Lựa chọn không được để trống.")
		}
		if utf8.RuneCountInString(o) > model.LivePollMaxOptionRunes {
			return nil, errLivePollInvalid("Mỗi lựa chọn tối đa %d ký tự.", model.LivePollMaxOptionRunes)
		}
		key := strings.ToLower(o)
		if seen[key] {
			return nil, errLivePollInvalid("Các lựa chọn không được trùng nhau.")
		}
		seen[key] = true
		out = append(out, o)
	}
	if len(out) < model.LivePollMinOptions || len(out) > model.LivePollMaxOptions {
		return nil, errLivePollInvalid("Cần từ %d đến %d lựa chọn.", model.LivePollMinOptions, model.LivePollMaxOptions)
	}
	return out, nil
}

func livePollOptionInRange(idx, n int) bool { return idx >= 0 && idx < n }

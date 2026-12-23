package service

// Bản nháp bài tập do AI soạn cho buổi live. Tool draft_live_assignment kiểm tham số, chạy thử lời giải mẫu (bài code)
// rồi lưu bản nháp vào Redis 30 phút, gắn với giảng viên + buổi live. Bản nháp chưa phải bài tập: chỉ khi giảng viên bấm
// "Giao ngay" (thẻ create_live_assignment, hoặc confirm_action qua MCP) thì PublishDraft mới tạo và công bố bài.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/apperr"
)

const (
	liveDraftTTL            = 30 * time.Minute
	liveDraftKeyPrefix      = "ai_live_assignment_draft:"
	liveDraftMaxTests       = 20
	liveDraftMaxQuestions   = 20
	liveDraftMaxFieldRunes  = 2000
	liveDraftMaxStatement   = 8000
	liveDraftMaxStarterCode = 4000
	liveDraftMaxSolution    = 8000

	LiveDraftKindCode     = "code"
	LiveDraftKindMC       = "multiple_choice"
	LiveDraftKindEssay    = "essay"
	LiveDraftVerifyPassed = "passed"
	LiveDraftVerifySkip   = "skipped"
	LiveDraftVerifyJudge  = "judge_unavailable"
	LiveDraftVerifyFailed = "failed"
)

// ErrLiveDraftNotFound: bản nháp hết hạn, đã được giao, hoặc không thuộc người gọi (không phân biệt để khỏi lộ mã của người khác).
var ErrLiveDraftNotFound = &apperr.KnownError{Status: http.StatusNotFound, Code: "AI_DRAFT_NOT_FOUND", Message: "Bản nháp đã hết hạn hoặc đã được giao. Hãy nhờ AI soạn lại."}

// liveDraftLanguages: ngôn ngữ cho phép trong bài AI soạn — đúng các ngôn ngữ máy chấm chạy được lời giải mẫu.
var liveDraftLanguages = map[string]bool{"python": true, "cpp": true, "c": true, "java": true, "javascript": true, "go": true}

type LiveDraftTest struct {
	Input          string `json:"input"`
	ExpectedOutput string `json:"expected_output"`
	IsHidden       bool   `json:"is_hidden"`
}

type LiveDraftQuestion struct {
	Question     string   `json:"question"`
	Answers      []string `json:"answers"`
	CorrectIndex int      `json:"correct_index"`
}

type LiveDraftSolution struct {
	Language   string `json:"language"`
	SourceCode string `json:"source_code"`
}

// LiveDraftInput: tham số tool draft_live_assignment (đã đọc từ JSON của AI / MCP).
type LiveDraftInput struct {
	SessionID         string              `json:"session_id"`
	Kind              string              `json:"kind"`
	Title             string              `json:"title"`
	Description       string              `json:"description"`
	Difficulty        string              `json:"difficulty"`
	DurationMinutes   int                 `json:"duration_minutes"`
	Languages         []string            `json:"languages"`
	StarterCode       string              `json:"starter_code"`
	TimeLimitMs       int                 `json:"time_limit_ms"`
	MemoryLimitMB     int                 `json:"memory_limit_mb"`
	TestCases         []LiveDraftTest     `json:"test_cases"`
	ReferenceSolution *LiveDraftSolution  `json:"reference_solution"`
	Questions         []LiveDraftQuestion `json:"questions"`
	MinWords          int                 `json:"min_words"`
	MaxWords          int                 `json:"max_words"`
}

// LiveAssignmentDraft: bản nháp đã chuẩn hoá, lưu trong Redis. Lời giải mẫu không được lưu.
type LiveAssignmentDraft struct {
	ID              uuid.UUID           `json:"id"`
	OwnerID         uuid.UUID           `json:"owner_id"`
	SessionID       uuid.UUID           `json:"session_id"`
	Kind            string              `json:"kind"`
	Title           string              `json:"title"`
	Description     string              `json:"description"`
	Difficulty      string              `json:"difficulty"`
	DurationMinutes int                 `json:"duration_minutes"`
	Languages       []string            `json:"languages,omitempty"`
	StarterCode     string              `json:"starter_code,omitempty"`
	TimeLimitSec    int                 `json:"time_limit_sec,omitempty"`
	MemoryLimitMB   int                 `json:"memory_limit_mb,omitempty"`
	TestCases       []LiveDraftTest     `json:"test_cases,omitempty"`
	Questions       []LiveDraftQuestion `json:"questions,omitempty"`
	MinWords        int                 `json:"min_words,omitempty"`
	MaxWords        int                 `json:"max_words,omitempty"`
	Verification    string              `json:"verification"`
	CreatedAt       time.Time           `json:"created_at"`
}

func (d *LiveAssignmentDraft) hiddenTests() int {
	n := 0
	for _, t := range d.TestCases {
		if t.IsHidden {
			n++
		}
	}
	return n
}

func liveDraftKey(id uuid.UUID) string { return liveDraftKeyPrefix + id.String() }

func liveDraftInvalid(msg string) error { return aiToolErr(AIToolInvalidArgs, msg) }

func clampInt(v, def, lo, hi int) int {
	if v == 0 {
		v = def
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// normalizeLiveDraft kiểm và chuẩn hoá tham số thành bản nháp (chưa có ID/owner/verification).
func normalizeLiveDraft(in LiveDraftInput) (*LiveAssignmentDraft, error) {
	sessionID, err := uuid.Parse(strings.TrimSpace(in.SessionID))
	if err != nil {
		return nil, liveDraftInvalid("Thiếu hoặc sai session_id của buổi livestream.")
	}
	d := &LiveAssignmentDraft{SessionID: sessionID, Kind: strings.TrimSpace(in.Kind), Title: strings.TrimSpace(in.Title),
		Description: strings.TrimSpace(in.Description), Difficulty: strings.TrimSpace(in.Difficulty),
		DurationMinutes: clampInt(in.DurationMinutes, 15, 5, 240)}
	if d.Kind == "" {
		d.Kind = LiveDraftKindCode
	}
	if n := len([]rune(d.Title)); n < 3 || n > 200 {
		return nil, liveDraftInvalid("Tiêu đề bài cần từ 3 đến 200 ký tự.")
	}
	if len([]rune(d.Description)) > liveDraftMaxStatement {
		return nil, liveDraftInvalid("Đề bài tối đa 8000 ký tự.")
	}
	switch d.Difficulty {
	case "easy", "medium", "hard":
	case "":
		d.Difficulty = "medium"
	default:
		return nil, liveDraftInvalid("difficulty chỉ nhận easy, medium hoặc hard.")
	}
	switch d.Kind {
	case LiveDraftKindCode:
		return d, normalizeLiveDraftCode(d, in)
	case LiveDraftKindMC:
		return d, normalizeLiveDraftMC(d, in)
	case LiveDraftKindEssay:
		if d.Description == "" {
			return nil, liveDraftInvalid("Bài tự luận cần đề bài (description).")
		}
		d.MinWords, d.MaxWords = clampInt(in.MinWords, 0, 0, 5000), clampInt(in.MaxWords, 0, 0, 5000)
		if d.MaxWords > 0 && d.MinWords > d.MaxWords {
			return nil, liveDraftInvalid("min_words không được lớn hơn max_words.")
		}
		return d, nil
	}
	return nil, liveDraftInvalid("kind chỉ nhận code, multiple_choice hoặc essay.")
}

func normalizeLiveDraftCode(d *LiveAssignmentDraft, in LiveDraftInput) error {
	if d.Description == "" {
		return liveDraftInvalid("Bài code cần đề bài (description) nêu rõ định dạng input/output.")
	}
	seen := map[string]bool{}
	for _, l := range in.Languages {
		l = strings.ToLower(strings.TrimSpace(l))
		if !liveDraftLanguages[l] {
			return liveDraftInvalid("Ngôn ngữ chỉ nhận python, cpp, c, java, javascript, go.")
		}
		if !seen[l] {
			seen[l] = true
			d.Languages = append(d.Languages, l)
		}
	}
	if len(d.Languages) == 0 {
		d.Languages = []string{"python"}
	}
	if len(d.Languages) > 5 {
		return liveDraftInvalid("Tối đa 5 ngôn ngữ.")
	}
	if len([]rune(in.StarterCode)) > liveDraftMaxStarterCode {
		return liveDraftInvalid("Code mẫu ban đầu tối đa 4000 ký tự.")
	}
	d.StarterCode = in.StarterCode
	d.TimeLimitSec = (clampInt(in.TimeLimitMs, 2000, 100, 10000) + 999) / 1000
	d.MemoryLimitMB = clampInt(in.MemoryLimitMB, 256, minJudgeMemoryMB, 256)
	if len(in.TestCases) < 1 || len(in.TestCases) > liveDraftMaxTests {
		return liveDraftInvalid("Bài code cần từ 1 đến 20 test case.")
	}
	visible := 0
	for _, t := range in.TestCases {
		if strings.TrimSpace(t.ExpectedOutput) == "" || len([]rune(t.Input)) > liveDraftMaxFieldRunes || len([]rune(t.ExpectedOutput)) > liveDraftMaxFieldRunes {
			return liveDraftInvalid("Mỗi test cần expected_output không rỗng; input và expected_output tối đa 2000 ký tự.")
		}
		if !t.IsHidden {
			visible++
		}
		d.TestCases = append(d.TestCases, t)
	}
	if visible == 0 {
		return liveDraftInvalid("Cần ít nhất một test không ẩn làm ví dụ cho học sinh.")
	}
	return nil
}

func normalizeLiveDraftMC(d *LiveAssignmentDraft, in LiveDraftInput) error {
	if len(in.Questions) < 1 || len(in.Questions) > liveDraftMaxQuestions {
		return liveDraftInvalid("Bài trắc nghiệm cần từ 1 đến 20 câu hỏi.")
	}
	for i, q := range in.Questions {
		q.Question = strings.TrimSpace(q.Question)
		if q.Question == "" || len([]rune(q.Question)) > liveDraftMaxFieldRunes || len(q.Answers) != 4 || q.CorrectIndex < 0 || q.CorrectIndex > 3 {
			return liveDraftInvalid("Mỗi câu trắc nghiệm cần nội dung, đúng 4 đáp án và correct_index từ 0 đến 3 (câu " + strconv.Itoa(i+1) + ").")
		}
		for j, a := range q.Answers {
			q.Answers[j] = strings.TrimSpace(a)
			if q.Answers[j] == "" || len([]rune(a)) > 500 {
				return liveDraftInvalid("Đáp án không được rỗng và tối đa 500 ký tự (câu " + strconv.Itoa(i+1) + ").")
			}
		}
		d.Questions = append(d.Questions, q)
	}
	return nil
}

// liveDraftStore: kho bản nháp trên Redis.
type liveDraftStore struct{ rdb *redis.Client }

func (s liveDraftStore) save(ctx context.Context, d *LiveAssignmentDraft) error {
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return s.rdb.Set(ctx, liveDraftKey(d.ID), raw, liveDraftTTL).Err()
}

// load đọc bản nháp của đúng người gọi; consume=true thì lấy ra và xoá (dùng một lần, chống bấm Giao hai lần).
func (s liveDraftStore) load(ctx context.Context, id, owner uuid.UUID, consume bool) (*LiveAssignmentDraft, error) {
	var raw []byte
	var err error
	if consume {
		raw, err = s.rdb.GetDel(ctx, liveDraftKey(id)).Bytes()
	} else {
		raw, err = s.rdb.Get(ctx, liveDraftKey(id)).Bytes()
	}
	if errors.Is(err, redis.Nil) {
		return nil, ErrLiveDraftNotFound
	}
	if err != nil {
		return nil, err
	}
	var d LiveAssignmentDraft
	if json.Unmarshal(raw, &d) != nil || d.OwnerID != owner {
		if consume && d.OwnerID != owner && d.OwnerID != uuid.Nil {
			// Người khác cầm mã: trả lại bản nháp cho chủ của nó.
			_ = s.rdb.Set(ctx, liveDraftKey(id), raw, liveDraftTTL).Err()
		}
		return nil, ErrLiveDraftNotFound
	}
	return &d, nil
}

// assignmentKindFields: cách web/phòng live mã hoá từng loại bài vào cột language + starter_code.
func (d *LiveAssignmentDraft) assignmentFields() (languages []string, starter string, timeLimit, memory int) {
	// "type" phải đứng đầu JSON: loại bài được nhận ra bằng tiền tố {"type":"multiple_choice"|"essay" (StarterType*Pattern),
	// giống JSON.stringify ở phòng live. Dùng struct để giữ thứ tự trường.
	switch d.Kind {
	case LiveDraftKindMC:
		type mcQuestion struct {
			Question     string   `json:"question"`
			Answers      []string `json:"answers"`
			CorrectIndex int      `json:"correctIndex"`
		}
		qs := make([]mcQuestion, 0, len(d.Questions))
		for _, q := range d.Questions {
			qs = append(qs, mcQuestion{q.Question, q.Answers, q.CorrectIndex})
		}
		raw, _ := json.Marshal(struct {
			Type      string       `json:"type"`
			Questions []mcQuestion `json:"questions"`
		}{"multiple_choice", qs})
		return []string{}, string(raw), d.DurationMinutes, 0
	case LiveDraftKindEssay:
		raw, _ := json.Marshal(struct {
			Type     string `json:"type"`
			MinWords int    `json:"minWords"`
			MaxWords int    `json:"maxWords"`
		}{"essay", d.MinWords, d.MaxWords})
		return []string{}, string(raw), d.DurationMinutes, 0
	}
	return d.Languages, d.StarterCode, d.TimeLimitSec, d.MemoryLimitMB
}

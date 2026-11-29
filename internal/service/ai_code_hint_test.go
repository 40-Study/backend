package service

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/grpc/ai"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

const hiddenSecret = "HIDDEN-INPUT-9F3A"

type fakeHintSource struct {
	problem *CodeHintProblem
	err     error
	gotSub  *uuid.UUID
}

func (f *fakeHintSource) AssignmentProblem(_ context.Context, _, _ uuid.UUID, _ bool, sub *uuid.UUID) (*CodeHintProblem, error) {
	f.gotSub = sub
	return f.problem, f.err
}
func (f *fakeHintSource) LessonExerciseProblem(_ context.Context, _, _ uuid.UUID, _ bool, sub *uuid.UUID) (*CodeHintProblem, error) {
	f.gotSub = sub
	return f.problem, f.err
}

func hintReq(level int) dto.AICodeHintRequest {
	return dto.AICodeHintRequest{AssignmentID: strPtr(uuid.NewString()), Language: "python", SourceCode: "print(1)", HintLevel: level}
}

func TestErrorCategoryFromVerdict(t *testing.T) {
	cases := map[string]string{
		"compilation_error": "syntax", "COMPILATION_ERROR": "syntax", "runtime_error": "runtime",
		"memory_limit_exceeded": "mle", "memory_limit": "mle", "time_limit_exceeded": "tle", "time_limit": "tle",
		"wrong_answer": "wrong_answer",
	}
	for verdict, want := range cases {
		if got := ErrorCategoryFromVerdict(verdict); got == nil || *got != want {
			t.Fatalf("%s -> %v, muốn %s", verdict, got, want)
		}
	}
	for _, v := range []string{"", "accepted", "pending", "system_error"} {
		if got := ErrorCategoryFromVerdict(v); got != nil {
			t.Fatalf("%q -> %s, muốn nil", v, *got)
		}
	}
}

func TestCodeHint_PromptNeverContainsHiddenTests(t *testing.T) {
	src := &fakeHintSource{problem: &CodeHintProblem{
		Title: "Tổng hai số", Description: "Đọc a b, in a+b", LastVerdict: "wrong_answer",
		SampleTests: []CodeHintSample{{Input: "1 2", ExpectedOutput: "3"}, {Input: hiddenSecret, ExpectedOutput: hiddenSecret, Hidden: true}},
	}}
	b := &fakeAIBackend{chat: &ai.ChatResponse{Success: true, Response: " Thử kiểm tra kiểu dữ liệu. "}}
	out, err := NewAIAssistantService(b, src).CodeHint(context.Background(), uuid.New(), false, hintReq(2))
	if err != nil {
		t.Fatalf("CodeHint: %v", err)
	}
	if out.Hint != "Thử kiểm tra kiểu dữ liệu." || out.HintLevel != 2 || out.ErrorCategory == nil || *out.ErrorCategory != "wrong_answer" {
		t.Fatalf("out = %+v", out)
	}
	sent := b.lastChat.Message + b.lastChat.SystemPrompt + b.lastChat.Context
	if strings.Contains(sent, hiddenSecret) {
		t.Fatal("test ẩn lọt vào prompt gửi AI")
	}
	if !strings.Contains(b.lastChat.Message, "1 2") || !strings.Contains(b.lastChat.Message, "print(1)") {
		t.Fatalf("prompt thiếu test công khai hoặc mã nguồn: %s", b.lastChat.Message)
	}
	if !strings.Contains(b.lastChat.SystemPrompt, "KHÔNG đưa lời giải hoàn chỉnh") || !strings.Contains(b.lastChat.SystemPrompt, "Mức gợi ý 2") {
		t.Fatalf("system prompt thiếu luật cấm lời giải / mức gợi ý: %s", b.lastChat.SystemPrompt)
	}
}

func TestCodeHint_AIDown_503KeepsErrorCategory(t *testing.T) {
	src := &fakeHintSource{problem: &CodeHintProblem{Title: "x", LastVerdict: "time_limit_exceeded"}}
	for name, b := range map[string]AIBackend{"chưa cấu hình": nil, "AI tắt": &fakeAIBackend{err: errors.New("unavailable")}} {
		_, err := NewAIAssistantService(b, src).CodeHint(context.Background(), uuid.New(), false, hintReq(1))
		var hint *AIHintUnavailableError
		if !errors.As(err, &hint) || !errors.Is(err, ErrAIUnavailable) {
			t.Fatalf("%s: err = %v", name, err)
		}
		if hint.ErrorCategory == nil || *hint.ErrorCategory != "tle" || hint.HintLevel != 1 {
			t.Fatalf("%s: hint error = %+v", name, hint)
		}
	}
}

func TestCodeHint_ValidationAndAccess(t *testing.T) {
	b := &fakeAIBackend{chat: &ai.ChatResponse{Success: true}}
	src := &fakeHintSource{problem: &CodeHintProblem{}}
	svc := NewAIAssistantService(b, src)
	bad := map[string]func(r *dto.AICodeHintRequest){
		"hint_level 0":      func(r *dto.AICodeHintRequest) { r.HintLevel = 0 },
		"hint_level 4":      func(r *dto.AICodeHintRequest) { r.HintLevel = 4 },
		"không có bài tập":  func(r *dto.AICodeHintRequest) { r.AssignmentID = nil },
		"cả hai bài tập":    func(r *dto.AICodeHintRequest) { r.LessonContentID = strPtr(uuid.NewString()) },
		"assignment_id sai": func(r *dto.AICodeHintRequest) { r.AssignmentID = strPtr("abc") },
		"submission id sai": func(r *dto.AICodeHintRequest) { r.LastSubmissionID = strPtr("abc") },
		"code rỗng":         func(r *dto.AICodeHintRequest) { r.SourceCode = "  " },
		"thiếu ngôn ngữ":    func(r *dto.AICodeHintRequest) { r.Language = "" },
	}
	for name, mut := range bad {
		r := hintReq(1)
		mut(&r)
		_, err := svc.CodeHint(context.Background(), uuid.New(), false, r)
		if err == nil {
			t.Fatalf("%s: không bị từ chối", name)
		}
		assertKnownStatus(t, err, http.StatusBadRequest, "ERR_VALIDATION")
	}
	if b.chatCalls != 0 {
		t.Fatalf("request sai vẫn gọi AI %d lần", b.chatCalls)
	}

	// Lỗi quyền từ nguồn (404/403) đi thẳng ra, không gọi AI.
	src.err = errHintExerciseNotFound
	_, err := svc.CodeHint(context.Background(), uuid.New(), false, hintReq(1))
	assertKnownStatus(t, err, http.StatusNotFound, "ERR_NOT_FOUND")
	if b.chatCalls != 0 {
		t.Fatal("không có quyền vẫn gọi AI")
	}

	// last_submission_id được chuyển xuống nguồn để kiểm chủ sở hữu.
	src.err = nil
	sub := uuid.New()
	r := hintReq(3)
	r.LastSubmissionID = strPtr(sub.String())
	if _, err := svc.CodeHint(context.Background(), uuid.New(), false, r); err != nil {
		t.Fatalf("CodeHint: %v", err)
	}
	if src.gotSub == nil || *src.gotSub != sub {
		t.Fatalf("submission id tới nguồn = %v, muốn %s", src.gotSub, sub)
	}
}

// ---- CodeHintSource trên fake service/repo ----

type fakeHintAssignments struct {
	canView     bool
	assignment  *model.Assignment
	tests       []model.TestCase
	askedHidden bool
}

func (f *fakeHintAssignments) CanView(context.Context, uuid.UUID, uuid.UUID, bool) (bool, error) {
	return f.canView, nil
}
func (f *fakeHintAssignments) GetByID(context.Context, uuid.UUID, bool) (*model.Assignment, error) {
	return f.assignment, nil
}
func (f *fakeHintAssignments) GetTestCases(_ context.Context, _ uuid.UUID, includeHidden bool) ([]model.TestCase, error) {
	f.askedHidden = includeHidden
	return f.tests, nil
}

type fakeHintLessons struct {
	contents []dto.LessonContentResponseDTO
	err      error
}

func (f *fakeHintLessons) GetContentsByLessonID(context.Context, uuid.UUID, uuid.UUID, bool) ([]dto.LessonContentResponseDTO, error) {
	return f.contents, f.err
}

type fakeHintExercises struct{ detail *dto.ExerciseDetailDTO }

func (f *fakeHintExercises) GetExerciseByID(context.Context, uuid.UUID, bool) (*dto.ExerciseDetailDTO, error) {
	return f.detail, nil
}

type fakeHintStore struct {
	content *repository.HintLessonContent
	verdict string
	found   bool
}

func (f *fakeHintStore) LessonContent(context.Context, uuid.UUID) (*repository.HintLessonContent, error) {
	return f.content, nil
}
func (f *fakeHintStore) AssignmentVerdict(context.Context, uuid.UUID, uuid.UUID, *uuid.UUID) (string, bool, error) {
	return f.verdict, f.found, nil
}
func (f *fakeHintStore) ExerciseVerdict(context.Context, uuid.UUID, uuid.UUID, *uuid.UUID) (string, bool, error) {
	return f.verdict, f.found, nil
}

func TestCodeHintSource_Assignment(t *testing.T) {
	a := &fakeHintAssignments{canView: false, assignment: &model.Assignment{Title: "A"}}
	store := &fakeHintStore{verdict: "runtime_error", found: true}
	src := NewCodeHintSource(a, nil, nil, store)
	_, err := src.AssignmentProblem(context.Background(), uuid.New(), uuid.New(), false, nil)
	assertKnownStatus(t, err, http.StatusNotFound, "ERR_NOT_FOUND")

	a.canView = true
	store.found = false // bài nộp không phải của người gọi
	_, err = src.AssignmentProblem(context.Background(), uuid.New(), uuid.New(), false, nil)
	assertKnownStatus(t, err, http.StatusNotFound, "ERR_NOT_FOUND")

	store.found = true
	p, err := src.AssignmentProblem(context.Background(), uuid.New(), uuid.New(), false, nil)
	if err != nil || p.LastVerdict != "runtime_error" || p.Title != "A" {
		t.Fatalf("problem = %+v, err = %v", p, err)
	}
	if a.askedHidden {
		t.Fatal("nguồn gợi ý đã xin cả test ẩn")
	}
}

func TestCodeHintSource_LessonExercise(t *testing.T) {
	contentID, exerciseID := uuid.New(), uuid.New()
	store := &fakeHintStore{content: &repository.HintLessonContent{LessonID: uuid.New(), Type: "exercise", ExerciseID: &exerciseID}, found: true}
	lessons := &fakeHintLessons{err: ErrLessonLocked}
	ex := &fakeHintExercises{detail: &dto.ExerciseDetailDTO{ExerciseResponseDTO: dto.ExerciseResponseDTO{Title: "E"}}}
	src := NewCodeHintSource(nil, lessons, ex, store)

	_, err := src.LessonExerciseProblem(context.Background(), contentID, uuid.New(), false, nil)
	assertKnownStatus(t, err, http.StatusForbidden, "LESSON_LOCKED")

	lessons.err = ErrCourseHidden
	_, err = src.LessonExerciseProblem(context.Background(), contentID, uuid.New(), false, nil)
	assertKnownStatus(t, err, http.StatusNotFound, "ERR_NOT_FOUND")

	lessons.err = nil
	lessons.contents = []dto.LessonContentResponseDTO{{ID: uuid.New()}} // bài khác, không phải nội dung đang hỏi
	_, err = src.LessonExerciseProblem(context.Background(), contentID, uuid.New(), false, nil)
	assertKnownStatus(t, err, http.StatusNotFound, "ERR_NOT_FOUND")

	lessons.contents = []dto.LessonContentResponseDTO{{ID: contentID}}
	p, err := src.LessonExerciseProblem(context.Background(), contentID, uuid.New(), false, nil)
	if err != nil || p.Title != "E" {
		t.Fatalf("problem = %+v, err = %v", p, err)
	}

	store.content.Type = "video"
	_, err = src.LessonExerciseProblem(context.Background(), contentID, uuid.New(), false, nil)
	assertKnownStatus(t, err, http.StatusNotFound, "ERR_NOT_FOUND")
}

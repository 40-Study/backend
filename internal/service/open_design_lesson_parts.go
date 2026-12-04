package service

// Các phần còn lại của một bài học hoàn chỉnh trong AI Studio: dàn ý, bài đọc, bài tập lập trình.
// Cấu trúc khớp ai_harness/agents/studio/schema.py; Go luôn kiểm lại khi nhận từ harness và trước khi lưu.

import (
	"context"
	"errors"
	"fmt"
	"html"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

type TeachingOutlineSection struct {
	Title    string   `json:"title"`
	Minutes  int      `json:"minutes"`
	Points   []string `json:"points"`
	Activity string   `json:"activity,omitempty"`
}

type TeachingOutline struct {
	Summary    string                   `json:"summary,omitempty"`
	Objectives []string                 `json:"objectives"`
	Sections   []TeachingOutlineSection `json:"sections"`
}

type TeachingReadingSection struct {
	Heading    string             `json:"heading"`
	Paragraphs []string           `json:"paragraphs,omitempty"`
	Bullets    []string           `json:"bullets,omitempty"`
	Code       *TeachingSlideCode `json:"code,omitempty"`
}

type TeachingReading struct {
	Summary      string                   `json:"summary,omitempty"`
	Sections     []TeachingReadingSection `json:"sections"`
	KeyTakeaways []string                 `json:"key_takeaways,omitempty"`
}

type TeachingExerciseTest struct {
	Input          string `json:"input"`
	ExpectedOutput string `json:"expected_output"`
	IsHidden       bool   `json:"is_hidden"`
}

type TeachingExercise struct {
	Description string                 `json:"description"`
	Difficulty  string                 `json:"difficulty"`
	Languages   []string               `json:"languages"`
	StarterCode string                 `json:"starter_code,omitempty"`
	TestCases   []TeachingExerciseTest `json:"test_cases"`
}

// designCountedOutput: loại học liệu mà "số lượng" trên thanh công cụ có nghĩa (số slide / số câu).
func designCountedOutput(kind string) bool { return kind == "slides" || kind == "quiz" }

// designAutoOutput: không gắn skill nên không có loại đầu ra; harness tự suy loại và số lượng từ yêu cầu.
func designAutoOutput(kind string) bool { return kind == "" || kind == "auto" }

// designOutputKinds: mọi loại học liệu AI Studio soạn được.
var designOutputKinds = map[string]bool{"slides": true, "quiz": true, "outline": true, "reading": true, "exercise": true}

func boundedList(items []string, minItems, maxItems, maxRunes int) bool {
	if len(items) < minItems || len(items) > maxItems {
		return false
	}
	for _, it := range items {
		if !boundedText(it, 1, maxRunes) {
			return false
		}
	}
	return true
}

func validSlideCode(c *TeachingSlideCode) bool {
	return c == nil || (boundedText(c.Language, 0, 32) && boundedText(c.Content, 1, 2400) && boundedText(c.Caption, 0, 160))
}

func validTeachingOutline(o *TeachingOutline) bool {
	if o == nil || !boundedText(o.Summary, 0, 600) || !boundedList(o.Objectives, 1, 8, 300) || len(o.Sections) < 1 || len(o.Sections) > 12 {
		return false
	}
	for _, s := range o.Sections {
		if !boundedText(s.Title, 1, 160) || s.Minutes < 0 || s.Minutes > 300 || !boundedList(s.Points, 1, 8, 300) || !boundedText(s.Activity, 0, 400) {
			return false
		}
	}
	return true
}

func validTeachingReading(r *TeachingReading) bool {
	if r == nil || !boundedText(r.Summary, 0, 600) || !boundedList(r.KeyTakeaways, 0, 8, 300) || len(r.Sections) < 1 || len(r.Sections) > 15 {
		return false
	}
	for _, s := range r.Sections {
		if !boundedText(s.Heading, 1, 160) || !boundedList(s.Paragraphs, 0, 8, 2000) || !boundedList(s.Bullets, 0, 8, 300) || !validSlideCode(s.Code) {
			return false
		}
		if len(s.Paragraphs) == 0 && len(s.Bullets) == 0 && s.Code == nil {
			return false
		}
	}
	return true
}

// designExerciseLanguages: tên chuẩn của các ngôn ngữ AI Studio soạn bài tập (cùng danh sách với harness và web).
var designExerciseLanguages = map[string]bool{"python": true, "javascript": true, "typescript": true, "c": true, "cpp": true,
	"java": true, "go": true, "rust": true, "ruby": true, "php": true, "kotlin": true, "swift": true, "sql": true}

var designLanguageAliases = map[string]string{"python3": "python", "js": "javascript", "ts": "typescript", "c++": "cpp"}

// designExerciseLanguage đưa tên ngôn ngữ về dạng chuẩn (bỏ khoảng trắng, chữ thường, bí danh máy chấm như js, c++).
func designExerciseLanguage(raw string) (string, bool) {
	name := strings.ToLower(strings.TrimSpace(raw))
	if canonical, ok := designLanguageAliases[name]; ok {
		name = canonical
	}
	return name, designExerciseLanguages[name]
}

// validTeachingExercise: ngôn ngữ phải là ngôn ngữ máy chấm chạy được; 1..20 test, có ít nhất một test mẫu
// công khai (cùng quy tắc với form tạo bài tập của giáo viên). Dữ liệu test giữ nguyên khoảng trắng.
func validTeachingExercise(e *TeachingExercise) bool {
	if e == nil || !boundedText(e.Description, 1, 6000) || utf8.RuneCountInString(e.StarterCode) > 4000 {
		return false
	}
	if e.Difficulty != "easy" && e.Difficulty != "medium" && e.Difficulty != "hard" {
		return false
	}
	if len(e.Languages) < 1 || len(e.Languages) > 5 || len(e.TestCases) < 1 || len(e.TestCases) > 20 {
		return false
	}
	seen := map[string]bool{}
	for _, l := range e.Languages {
		name, ok := designExerciseLanguage(l)
		if !ok || seen[name] {
			return false
		}
		seen[name] = true
	}
	public := false
	for _, t := range e.TestCases {
		in, out := utf8.RuneCountInString(t.Input), utf8.RuneCountInString(t.ExpectedOutput)
		if in < 1 || in > 2000 || out < 1 || out > 2000 {
			return false
		}
		public = public || !t.IsHidden
	}
	return public
}

// validLessonPart kiểm phần nội dung của ba loại mới; artifact chỉ được mang đúng trường của loại mình.
func validLessonPart(a *TeachingArtifact) bool {
	if len(a.Slides) > 0 || len(a.Questions) > 0 {
		return false
	}
	switch a.Kind {
	case "outline":
		return a.Reading == nil && a.Exercise == nil && validTeachingOutline(a.Outline)
	case "reading":
		return a.Outline == nil && a.Exercise == nil && validTeachingReading(a.Reading)
	case "exercise":
		return a.Outline == nil && a.Reading == nil && validTeachingExercise(a.Exercise)
	}
	return false
}

func writeHTMLList(b *strings.Builder, tag string, items []string) {
	if len(items) == 0 {
		return
	}
	fmt.Fprintf(b, "<%s>", tag)
	for _, it := range items {
		fmt.Fprintf(b, "<li>%s</li>", html.EscapeString(it))
	}
	fmt.Fprintf(b, "</%s>", tag)
}

// renderOutlineArticle / renderReadingArticle: HTML đơn giản cho nội dung bài loại article (web render qua sanitize-html).
func renderOutlineArticle(o *TeachingOutline) string {
	e := html.EscapeString
	var b strings.Builder
	if o.Summary != "" {
		fmt.Fprintf(&b, "<p><em>%s</em></p>", e(o.Summary))
	}
	b.WriteString("<h2>Mục tiêu bài học</h2>")
	writeHTMLList(&b, "ul", o.Objectives)
	for i, s := range o.Sections {
		title := e(s.Title)
		if s.Minutes > 0 {
			title += fmt.Sprintf(" (%d phút)", s.Minutes)
		}
		fmt.Fprintf(&b, "<h2>%d. %s</h2>", i+1, title)
		writeHTMLList(&b, "ul", s.Points)
		if s.Activity != "" {
			fmt.Fprintf(&b, "<p><strong>Hoạt động:</strong> %s</p>", e(s.Activity))
		}
	}
	return b.String()
}

func renderReadingArticle(r *TeachingReading) string {
	e := html.EscapeString
	var b strings.Builder
	if r.Summary != "" {
		fmt.Fprintf(&b, "<p><em>%s</em></p>", e(r.Summary))
	}
	for _, s := range r.Sections {
		fmt.Fprintf(&b, "<h2>%s</h2>", e(s.Heading))
		for _, p := range s.Paragraphs {
			fmt.Fprintf(&b, "<p>%s</p>", e(p))
		}
		writeHTMLList(&b, "ul", s.Bullets)
		if s.Code != nil {
			if s.Code.Caption != "" {
				fmt.Fprintf(&b, "<p><strong>%s</strong></p>", e(s.Code.Caption))
			}
			fmt.Fprintf(&b, "<pre><code>%s</code></pre>", e(s.Code.Content))
		}
	}
	if len(r.KeyTakeaways) > 0 {
		b.WriteString("<h2>Ghi nhớ</h2>")
		writeHTMLList(&b, "ul", r.KeyTakeaways)
	}
	return b.String()
}

// ErrDesignNeedsAgent: dàn ý / bài đọc / bài tập lập trình chỉ do trợ lý AI đầy đủ soạn; không có đường soạn dự phòng.
var ErrDesignNeedsAgent = errors.New("Trợ lý AI soạn dàn ý, bài đọc và bài tập lập trình đang tạm gián đoạn. Bản nháp trước được giữ nguyên; vui lòng thử lại sau.")

// ErrDesignAutoNeedsAgent: chế độ không gắn skill (hỏi đáp tự do, tự suy loại học liệu) chỉ chạy trên trợ lý AI đầy đủ.
var ErrDesignAutoNeedsAgent = errors.New("Trợ lý AI đang tạm gián đoạn. Hãy thử lại sau, hoặc gắn skill (slide, trắc nghiệm) để soạn bằng chế độ dự phòng.")

// ErrDesignExerciseSaveUnavailable: máy chủ chưa gắn dịch vụ bài tập cho AI Studio.
var ErrDesignExerciseSaveUnavailable = errors.New("Chưa bật lưu bài tập lập trình vào bài giảng.")

// saveExercise tạo bài tập + test rồi gắn vào bài giảng. Người gọi (Save) đã kiểm bài giảng thuộc khoá của giáo
// viên; CreateContent kiểm lại quyền chủ khoá. Lỗi giữa chừng thì xoá bài tập vừa tạo để không để lại bài mồ côi.
func (w *OpenDesignWorkspace) saveExercise(ctx context.Context, teacher, lessonID uuid.UUID, title string, ex *TeachingExercise, result *DesignSaveResult) (*DesignSaveResult, error) {
	if w.exercises == nil {
		return nil, ErrDesignExerciseSaveUnavailable
	}
	if len([]rune(title)) < 3 {
		title = "Bài tập: " + title
	}
	languages := make([]string, 0, len(ex.Languages))
	for _, l := range ex.Languages {
		name, _ := designExerciseLanguage(l) // Save đã kiểm hợp lệ trước khi tới đây
		languages = append(languages, name)
	}
	created, err := w.exercises.CreateExercise(ctx, teacher, dto.CreateExerciseDTO{Title: title, Description: ex.Description,
		Difficulty: ex.Difficulty, Language: languages, StarterCode: ex.StarterCode})
	if err != nil {
		return nil, err
	}
	cleanup := func() { _ = w.exercises.DeleteExercise(context.WithoutCancel(ctx), created.ID) }
	tests := make([]dto.CreateExerciseTestCaseDTO, 0, len(ex.TestCases))
	for i, t := range ex.TestCases {
		tests = append(tests, dto.CreateExerciseTestCaseDTO{Input: t.Input, ExpectedOutput: t.ExpectedOutput, IsHidden: t.IsHidden, DisplayOrder: i + 1})
	}
	if _, err := w.exercises.ImportTestCases(ctx, created.ID, dto.ImportExerciseTestCasesDTO{TestCases: tests}); err != nil {
		cleanup()
		return nil, err
	}
	exerciseID := created.ID
	content, err := w.content.CreateContent(ctx, lessonID, teacher, w.admin, dto.CreateLessonContentDTO{Type: model.LessonContentTypeExercise, Title: &title, ExerciseID: &exerciseID})
	if err != nil {
		cleanup()
		return nil, err
	}
	result.ContentID, result.ExerciseID = content.ID.String(), created.ID.String()
	return result, nil
}

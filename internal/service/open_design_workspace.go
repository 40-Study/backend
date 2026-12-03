package service

// Bối cảnh giảng dạy cho AI Studio: đọc khoá học/bài giảng của CHÍNH giáo viên (agent tool) và lưu bản nháp
// vào bài giảng (giáo viên bấm xác nhận). Ghi đi qua QuizService / LessonContentService để giữ nguyên mọi
// kiểm tra quyền và khoá chỉnh sửa hiện có.

import (
	"context"
	"errors"
	"fmt"
	"html"
	"regexp"
	"strings"
	"sync"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

var ErrDesignLessonNotFound = errors.New("Không tìm thấy bài giảng trong các khoá học bạn phụ trách.")

type OpenDesignWorkspace struct {
	db      *gorm.DB
	quiz    *QuizService
	content *LessonContentService
	// Tuỳ chọn, gắn qua WithLessonSources (open_design_lesson_sources.go).
	exercises *ExerciseService
	subtitles designSubtitleStore
	tables    *sync.Map // tên bảng đã xác nhận tồn tại (chỉ lưu kết quả "có")
	// admin: người dùng là quản trị hệ thống, được coi như chủ của mọi khoá học và lớp. Chỉ bật qua AsAdmin.
	admin bool
}

func NewOpenDesignWorkspace(db *gorm.DB, quiz *QuizService, content *LessonContentService) *OpenDesignWorkspace {
	return &OpenDesignWorkspace{db: db, quiz: quiz, content: content, tables: &sync.Map{}}
}

// AsAdmin trả bản workspace cho quản trị hệ thống: đọc và lưu được ở mọi khoá học, lớp. Handler chỉ gọi khi vai
// đang dùng trong phiên đã xác thực là SYSTEM_ADMIN; workspace gốc (giáo viên) không đổi.
func (w *OpenDesignWorkspace) AsAdmin() *OpenDesignWorkspace {
	scoped := *w
	scoped.admin = true
	return &scoped
}

func (w *OpenDesignWorkspace) Outline(ctx context.Context, teacher uuid.UUID) ([]DesignCourseOutline, error) {
	var courses []model.Course
	query := w.db.WithContext(ctx).Select("id, title, status, updated_at")
	if !w.admin {
		query = query.Where("instructor_id = ?", teacher)
	}
	if err := query.Order("updated_at DESC").Limit(30).Find(&courses).Error; err != nil {
		return nil, err
	}
	if len(courses) == 0 {
		return []DesignCourseOutline{}, nil
	}
	courseIDs := make([]uuid.UUID, len(courses))
	for i, c := range courses {
		courseIDs[i] = c.ID
	}
	var sections []model.Section
	if err := w.db.WithContext(ctx).Select("id, course_id, title, display_order").Where("course_id IN ?", courseIDs).Order("display_order").Find(&sections).Error; err != nil {
		return nil, err
	}
	sectionIDs := make([]uuid.UUID, len(sections))
	for i, s := range sections {
		sectionIDs[i] = s.ID
	}
	var lessons []model.Lesson
	if len(sectionIDs) > 0 {
		if err := w.db.WithContext(ctx).Select("id, section_id, title, display_order").Where("section_id IN ?", sectionIDs).Order("display_order").Limit(600).Find(&lessons).Error; err != nil {
			return nil, err
		}
	}
	lessonIDs := make([]uuid.UUID, len(lessons))
	for i, l := range lessons {
		lessonIDs[i] = l.ID
	}
	types := map[uuid.UUID][]string{}
	if len(lessonIDs) > 0 {
		var rows []struct {
			LessonID uuid.UUID
			Type     string
		}
		if err := w.db.WithContext(ctx).Model(&model.LessonContent{}).Select("DISTINCT lesson_id, type").Where("lesson_id IN ?", lessonIDs).Scan(&rows).Error; err != nil {
			return nil, err
		}
		for _, r := range rows {
			types[r.LessonID] = append(types[r.LessonID], r.Type)
		}
	}
	bySection := map[uuid.UUID][]DesignLessonRef{}
	for _, l := range lessons {
		bySection[l.SectionID] = append(bySection[l.SectionID], DesignLessonRef{ID: l.ID.String(), Title: l.Title, ContentTypes: types[l.ID]})
	}
	byCourse := map[uuid.UUID][]DesignSectionOutline{}
	for _, s := range sections {
		byCourse[s.CourseID] = append(byCourse[s.CourseID], DesignSectionOutline{ID: s.ID.String(), Title: s.Title, Lessons: bySection[s.ID]})
	}
	out := make([]DesignCourseOutline, 0, len(courses))
	for _, c := range courses {
		out = append(out, DesignCourseOutline{ID: c.ID.String(), Title: c.Title, Status: c.Status, Sections: byCourse[c.ID]})
	}
	return out, nil
}

var designTagRE = regexp.MustCompile(`(?s)<[^>]*>`)
var designSpaceRE = regexp.MustCompile(`[ \t]+`)
var designBlankRE = regexp.MustCompile(`\n{3,}`)

func designPlainText(body string) string {
	body = regexp.MustCompile(`(?i)</(p|h[1-6]|li|div|br|tr|blockquote)>|<br\s*/?>`).ReplaceAllString(body, "\n")
	body = html.UnescapeString(designTagRE.ReplaceAllString(body, " "))
	body = designSpaceRE.ReplaceAllString(body, " ")
	return strings.TrimSpace(designBlankRE.ReplaceAllString(body, "\n\n"))
}

func (w *OpenDesignWorkspace) lessonOwned(ctx context.Context, teacher, lessonID uuid.UUID) (*model.Lesson, *model.Section, *model.Course, error) {
	var lesson model.Lesson
	if err := w.db.WithContext(ctx).Where("id = ?", lessonID).First(&lesson).Error; err != nil {
		return nil, nil, nil, ErrDesignLessonNotFound
	}
	var section model.Section
	if err := w.db.WithContext(ctx).Where("id = ?", lesson.SectionID).First(&section).Error; err != nil {
		return nil, nil, nil, ErrDesignLessonNotFound
	}
	var course model.Course
	owned := w.db.WithContext(ctx).Where("id = ?", section.CourseID)
	if !w.admin {
		owned = owned.Where("instructor_id = ?", teacher)
	}
	if err := owned.First(&course).Error; err != nil {
		return nil, nil, nil, ErrDesignLessonNotFound
	}
	return &lesson, &section, &course, nil
}

func (w *OpenDesignWorkspace) Lesson(ctx context.Context, teacher, lessonID uuid.UUID) (*DesignLessonBrief, error) {
	lesson, section, course, err := w.lessonOwned(ctx, teacher, lessonID)
	if err != nil {
		return nil, err
	}
	brief := &DesignLessonBrief{ID: lesson.ID.String(), Title: lesson.Title, SectionTitle: section.Title, CourseID: course.ID.String(), CourseTitle: course.Title}
	if lesson.Description != nil {
		brief.Description = designPlainText(*lesson.Description)
	}
	var contents []model.LessonContent
	if err := w.db.WithContext(ctx).Where("lesson_id = ?", lesson.ID).Order("display_order").Limit(20).Find(&contents).Error; err != nil {
		return nil, err
	}
	var attachments []model.LessonAttachment
	if err := w.db.WithContext(ctx).Where("lesson_id = ?", lesson.ID).Order("created_at").Limit(10).Find(&attachments).Error; err == nil {
		for _, a := range attachments {
			brief.Attachments = append(brief.Attachments, DesignLessonAttachmentBrief{FileName: clip(a.FileName, 120), FileType: deref(a.FileType)})
		}
	}
	budget := designToolOutputLimit
	lessonTranscriptUsed := false // lời thoại lưu theo bài giảng chỉ gắn vào video đầu tiên
	for _, c := range contents {
		item := DesignLessonContentBrief{Type: c.Type}
		if c.Title != nil {
			item.Title = *c.Title
		}
		switch {
		case c.Type == model.LessonContentTypeArticle && c.ArticleBody != nil:
			item.Text = clip(designPlainText(*c.ArticleBody), max(budget, 0))
		case c.Type == model.LessonContentTypeQuiz && c.QuizID != nil:
			item.Text = w.quizDigest(ctx, *c.QuizID)
		case c.Type == model.LessonContentTypeVideo:
			item.Text = w.videoTranscript(ctx, lesson.ID, c, max(budget, 0), !lessonTranscriptUsed)
			lessonTranscriptUsed = true
		case c.Type == model.LessonContentTypeExercise && c.ExerciseID != nil:
			item.Text = w.exerciseDigest(ctx, *c.ExerciseID, max(budget, 0))
		}
		budget -= len([]rune(item.Text))
		brief.Contents = append(brief.Contents, item)
	}
	return brief, nil
}

// quizDigest: câu hỏi + đáp án đúng của quiz đã có, để AI tránh trùng câu và bám mức độ cũ.
func (w *OpenDesignWorkspace) quizDigest(ctx context.Context, quizID uuid.UUID) string {
	var questions []model.Question
	if w.db.WithContext(ctx).Preload("Answers").Where("quiz_id = ?", quizID).Order("display_order").Limit(30).Find(&questions).Error != nil {
		return ""
	}
	var b strings.Builder
	for i, q := range questions {
		fmt.Fprintf(&b, "Câu %d: %s", i+1, clip(designPlainText(q.QuestionText), 300))
		for _, a := range q.Answers {
			if a.IsCorrect {
				fmt.Fprintf(&b, " → Đáp án: %s", clip(a.AnswerText, 120))
			}
		}
		b.WriteString("\n")
	}
	return b.String()
}

type DesignSaveResult struct {
	Kind        string `json:"kind"`
	LessonID    string `json:"lesson_id"`
	LessonTitle string `json:"lesson_title"`
	CourseID    string `json:"course_id"`
	CourseTitle string `json:"course_title"`
	ContentID   string `json:"content_id"`
	QuizID      string `json:"quiz_id,omitempty"`
	ExerciseID  string `json:"exercise_id,omitempty"`
}

// Save ghi bản nháp vào bài giảng: quiz -> Quiz + câu hỏi + nội dung bài loại quiz; slides / dàn ý / bài đọc ->
// nội dung bài loại article (HTML đơn giản, render qua sanitize-html phía web); bài tập lập trình -> bài tập + test
// + nội dung bài loại exercise. Chỉ handler Save gọi hàm này, sau khi giáo viên bấm xác nhận lưu.
func (w *OpenDesignWorkspace) Save(ctx context.Context, teacher, lessonID uuid.UUID, artifact *TeachingArtifact) (*DesignSaveResult, error) {
	if err := ValidateTeachingArtifact(artifact); err != nil {
		return nil, err
	}
	lesson, _, course, err := w.lessonOwned(ctx, teacher, lessonID)
	if err != nil {
		return nil, err
	}
	// Khoá đang chờ duyệt (hoặc bị khoá vì phí sàn) không nhận nội dung mới: từ chối trước khi ghi bất cứ bản ghi nào.
	if err := ensureCourseEditable(ctx, course, w.admin); err != nil {
		return nil, err
	}
	result := &DesignSaveResult{Kind: artifact.Kind, LessonID: lesson.ID.String(), LessonTitle: lesson.Title, CourseID: course.ID.String(), CourseTitle: course.Title}
	title := clip(strings.TrimSpace(artifact.Title), 250)
	if artifact.Kind == "quiz" {
		if len([]rune(title)) < 3 {
			title = "Trắc nghiệm: " + title
		}
		quiz, err := w.quiz.CreateQuiz(ctx, teacher, dto.CreateQuizDTO{LessonID: lesson.ID.String(), Title: title, Description: "Tạo bằng ForteX AI Studio"})
		if err != nil {
			return nil, err
		}
		questions := make([]dto.CreateQuestionDTO, 0, len(artifact.Questions))
		for i, q := range artifact.Questions {
			answers := make([]dto.CreateAnswerDTO, 0, 4)
			for j, option := range q.Options {
				answers = append(answers, dto.CreateAnswerDTO{AnswerText: option, IsCorrect: q.CorrectAnswer != nil && *q.CorrectAnswer == j, DisplayOrder: j + 1})
			}
			questions = append(questions, dto.CreateQuestionDTO{QuestionText: q.Question, QuestionType: "single_choice", Explanation: q.Explanation, DisplayOrder: i + 1, Answers: answers})
		}
		cleanup := func() { _ = w.quiz.DeleteQuiz(context.WithoutCancel(ctx), quiz.ID, teacher, w.admin) }
		if _, err := w.quiz.BulkCreateQuestions(ctx, quiz.ID, teacher, w.admin, dto.BulkCreateQuestionsDTO{Questions: questions}); err != nil {
			cleanup()
			return nil, err
		}
		quizID := quiz.ID
		content, err := w.content.CreateContent(ctx, lesson.ID, teacher, w.admin, dto.CreateLessonContentDTO{Type: model.LessonContentTypeQuiz, Title: &title, QuizID: &quizID})
		if err != nil {
			cleanup()
			return nil, err
		}
		result.ContentID, result.QuizID = content.ID.String(), quiz.ID.String()
		return result, nil
	}
	if artifact.Kind == "exercise" {
		return w.saveExercise(ctx, teacher, lesson.ID, title, artifact.Exercise, result)
	}
	body := renderSlidesArticle(artifact)
	switch artifact.Kind {
	case "outline":
		body = renderOutlineArticle(artifact.Outline)
	case "reading":
		body = renderReadingArticle(artifact.Reading)
	}
	content, err := w.content.CreateContent(ctx, lesson.ID, teacher, w.admin, dto.CreateLessonContentDTO{Type: model.LessonContentTypeArticle, Title: &title, ArticleBody: &body})
	if err != nil {
		return nil, err
	}
	result.ContentID = content.ID.String()
	return result, nil
}

func renderSlidesArticle(a *TeachingArtifact) string {
	e := html.EscapeString
	var b strings.Builder
	for i, s := range a.Slides {
		fmt.Fprintf(&b, "<h2>%d. %s</h2>", i+1, e(s.Title))
		if s.Subtitle != "" {
			fmt.Fprintf(&b, "<p><em>%s</em></p>", e(s.Subtitle))
		}
		if len(s.Items) > 0 {
			b.WriteString("<ul>")
			for _, it := range s.Items {
				head := strings.TrimSpace(strings.Join([]string{it.Value, it.Label, it.Title}, " "))
				detail := strings.TrimSpace(strings.Join([]string{it.Text, it.Note}, " — "))
				switch {
				case head != "" && detail != "":
					fmt.Fprintf(&b, "<li><strong>%s:</strong> %s</li>", e(head), e(detail))
				case head != "":
					fmt.Fprintf(&b, "<li><strong>%s</strong></li>", e(head))
				case detail != "":
					fmt.Fprintf(&b, "<li>%s</li>", e(detail))
				}
			}
			b.WriteString("</ul>")
		}
		if len(s.Bullets) > 0 {
			b.WriteString("<ul>")
			for _, bullet := range s.Bullets {
				fmt.Fprintf(&b, "<li>%s</li>", e(bullet))
			}
			b.WriteString("</ul>")
		}
		if s.Code != nil && strings.TrimSpace(s.Code.Content) != "" {
			if s.Code.Caption != "" {
				fmt.Fprintf(&b, "<p><strong>%s</strong></p>", e(s.Code.Caption))
			}
			fmt.Fprintf(&b, "<pre><code>%s</code></pre>", e(s.Code.Content))
		}
		if s.Highlight != "" {
			fmt.Fprintf(&b, "<blockquote><strong>%s</strong></blockquote>", e(s.Highlight))
		}
		if s.Notes != "" {
			fmt.Fprintf(&b, "<p><strong>Ghi chú giảng viên:</strong> %s</p>", e(s.Notes))
		}
	}
	return b.String()
}

package service

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/utils"
)

// get_lesson_content: nội dung một bài học cho người ĐƯỢC HỌC bài đó. Cổng quyền là LessonService.GetLessonByID (đã
// ghi danh, bài học thử miễn phí, chủ khoá, admin); người chưa ghi danh nhận not_enrolled và không có chữ nào của
// bài, lời thoại video, tài liệu hay câu hỏi.

const (
	aiLessonContentMaxRunes = 6000
	aiLessonQueryMaxRunes   = 3500
	aiLessonVideoMaxRunes   = 4000
)

// teachesClassOfLesson: giảng viên đang phụ trách một lớp gắn với khoá chứa bài này (không phải chủ khoá).
func (s *AIPlatformToolService) teachesClassOfLesson(ctx context.Context, teacherID, lessonID uuid.UUID) bool {
	if s.d.DB == nil || s.d.Class == nil {
		return false
	}
	var row struct{ CourseID uuid.UUID }
	err := s.d.DB.WithContext(ctx).Raw(`SELECT s.course_id FROM lessons l JOIN sections s ON s.id = l.section_id WHERE l.id = ?`, lessonID).
		Scan(&row).Error
	if err != nil || row.CourseID == uuid.Nil {
		return false
	}
	courseID := row.CourseID
	classes, err := s.d.Class.GetMyClasses(ctx, teacherID)
	if err != nil {
		return false
	}
	for _, c := range classes {
		if c.CourseID != nil && *c.CourseID == courseID {
			return true
		}
	}
	return false
}

func (s *AIPlatformToolService) toolLessonContent(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	if s.d.Lesson == nil {
		return nil, errAIToolDependency
	}
	lessonID, err := args.id("lesson_id", "bài học")
	if err != nil {
		return nil, err
	}
	lesson, err := s.d.Lesson.GetLessonByID(ctx, lessonID, actor.UserID, actor.IsAdmin())
	if err != nil {
		return nil, err
	}
	if lesson.Locked && actor.Role == "TEACHER" && s.teachesClassOfLesson(ctx, actor.UserID, lessonID) {
		// Giảng viên của lớp thuộc khoá này đọc bài như người quản lý khoá (không cần ghi danh).
		if lesson, err = s.d.Lesson.GetLessonByID(ctx, lessonID, actor.UserID, true); err != nil {
			return nil, err
		}
	}
	if lesson.Locked {
		if aiStrPtr(lesson.LockReason) == LockReasonPreviousIncomplete {
			return nil, aiToolErr(AIToolPermissionDenied, "Bài học này đang khoá vì bạn chưa hoàn thành bài học trước đó.")
		}
		return nil, aiToolErr(AIToolNotEnrolled, "Bạn chưa đăng ký khoá học này nên chỉ xem được thông tin tổng quan và bài học thử miễn phí.")
	}

	items, body := s.lessonText(ctx, lesson)
	out := map[string]interface{}{"lesson_id": lesson.ID, "title": lesson.Title, "is_free_preview": lesson.IsPreview,
		"duration_minutes": lesson.DurationMins, "items": items}
	if desc := aiStrPtr(lesson.Description); desc != "" {
		out["description"] = aiClip(aiPlainText(desc), 600)
	}
	if query := args.str("query"); query != "" && body != "" {
		out["query"] = aiClip(query, 200)
		out["content"], out["matched_paragraphs"] = aiBestParagraphs(body, query, aiLessonQueryMaxRunes)
	} else {
		out["content"] = aiClip(body, aiLessonContentMaxRunes)
	}
	out["truncated"] = utf8.RuneCountInString(body) > utf8.RuneCountInString(out["content"].(string))
	return out, nil
}

// lessonText ghép phần đọc được của bài: bài viết, lời thoại video (nếu có phụ đề). Bài tập và trắc nghiệm chỉ góp
// tiêu đề: đề chi tiết, test và đáp án không đi qua tool này.
func (s *AIPlatformToolService) lessonText(ctx context.Context, lesson *dto.LessonResponseDTO) ([]map[string]interface{}, string) {
	items := make([]map[string]interface{}, 0, len(lesson.Contents))
	var body strings.Builder
	for _, c := range lesson.Contents {
		title := aiStrPtr(c.Title)
		item := map[string]interface{}{"type": c.Type}
		if title != "" {
			item["title"] = title
		}
		switch c.Type {
		case "article":
			if text := aiPlainText(aiStrPtr(c.ArticleBody)); text != "" {
				fmt.Fprintf(&body, "## %s\n%s\n\n", aiOr(title, "Bài đọc"), text)
			}
		case "video":
			if c.Duration > 0 {
				item["duration_seconds"] = c.Duration
			}
			transcript := ""
			if s.d.SubtitleText != nil && aiStrPtr(c.SubtitleURL) != "" {
				if text, err := s.d.SubtitleText(ctx, *c.SubtitleURL); err == nil {
					transcript = aiClip(text, aiLessonVideoMaxRunes)
				}
			}
			item["has_transcript"] = transcript != ""
			if transcript != "" {
				fmt.Fprintf(&body, "## Lời giảng video: %s\n%s\n\n", aiOr(title, lesson.Title), transcript)
			}
		}
		items = append(items, item)
	}
	return items, strings.TrimSpace(body.String())
}

func aiOr(s, fallback string) string {
	if s != "" {
		return s
	}
	return fallback
}

// aiBestParagraphs chọn các đoạn khớp câu hỏi nhất (đếm từ khoá không dấu), giữ thứ tự xuất hiện trong bài, tối đa
// maxRunes. Không đoạn nào khớp thì trả phần đầu bài.
func aiBestParagraphs(body, query string, maxRunes int) (string, int) {
	tokens := aiFoldTokens(query)
	paragraphs := aiSplitParagraphs(body, 600)
	type scored struct{ idx, score, size int }
	var hits []scored
	for i, p := range paragraphs {
		folded := utils.FoldVietnamese(p)
		score := 0
		for _, tok := range tokens {
			score += strings.Count(folded, tok)
		}
		if score > 0 {
			hits = append(hits, scored{i, score, utf8.RuneCountInString(p)})
		}
	}
	if len(hits) == 0 {
		return aiClip(body, maxRunes), 0
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	picked, used := []int{}, 0
	for _, h := range hits {
		if used+h.size > maxRunes && len(picked) > 0 {
			continue
		}
		picked = append(picked, h.idx)
		used += h.size
	}
	sort.Ints(picked)
	parts := make([]string, 0, len(picked))
	for _, idx := range picked {
		parts = append(parts, paragraphs[idx])
	}
	return aiClip(strings.Join(parts, "\n"), maxRunes), len(picked)
}

// aiSplitParagraphs: mỗi dòng không rỗng là một đoạn (aiPlainText đã xuống dòng sau từng thẻ khối). Dòng dài hơn
// maxRunes (lời thoại video dính liền) được cắt theo câu để vẫn chọn được phần liên quan.
func aiSplitParagraphs(body string, maxRunes int) []string {
	var out []string
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if utf8.RuneCountInString(line) <= maxRunes {
			out = append(out, line)
			continue
		}
		var cur strings.Builder
		for _, sentence := range strings.SplitAfter(line, ". ") {
			if cur.Len() > 0 && utf8.RuneCountInString(cur.String())+utf8.RuneCountInString(sentence) > maxRunes {
				out = append(out, strings.TrimSpace(cur.String()))
				cur.Reset()
			}
			cur.WriteString(sentence)
		}
		if rest := strings.TrimSpace(cur.String()); rest != "" {
			out = append(out, rest)
		}
	}
	return out
}

// aiVTTText bỏ phần khung của tệp WebVTT (tiêu đề, số thứ tự, mốc thời gian, thẻ) và nối lời thoại thành văn bản.
func aiVTTText(vtt string) string {
	var lines []string
	last := ""
	for _, line := range strings.Split(strings.ReplaceAll(vtt, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(aiHTMLTagRE.ReplaceAllString(line, ""))
		if line == "" || strings.HasPrefix(line, "WEBVTT") || strings.HasPrefix(line, "NOTE") || strings.Contains(line, "-->") {
			continue
		}
		if strings.Trim(line, "0123456789") == "" || line == last {
			continue
		}
		lines = append(lines, line)
		last = line
	}
	return strings.Join(lines, " ")
}

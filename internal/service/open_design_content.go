package service

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"
)

var forbiddenVisualHTML = regexp.MustCompile(`(?i)(<\s*(script|iframe|object|embed|applet|form|link|meta|base)\b|\bon[a-z]+\s*=|javascript\s*:|vbscript\s*:|https?://)`)

type TeachingSlideItem struct {
	Title string `json:"title,omitempty"`
	Text  string `json:"text,omitempty"`
	Label string `json:"label,omitempty"`
	Value string `json:"value,omitempty"`
	Note  string `json:"note,omitempty"`
}

type TeachingSlideCode struct {
	Language string `json:"language,omitempty"`
	Content  string `json:"content"`
	Caption  string `json:"caption,omitempty"`
}

type TeachingSlide struct {
	Title    string   `json:"title"`
	Subtitle string   `json:"subtitle"`
	Bullets  []string `json:"bullets"`
	Notes    string   `json:"notes"`
	Layout   string   `json:"layout"`
	// Highlight: ý cốt lõi / công thức / ví dụ nổi bật của slide (tuỳ chọn), hiển thị thành khối nhấn.
	Highlight string `json:"highlight,omitempty"`
	// Items: dữ liệu có cấu trúc cho layout cards / kpi / split (kiểu FileZ slide families).
	Items []TeachingSlideItem `json:"items,omitempty"`
	// Code: khối mã nguồn minh hoạ (ngôn ngữ lập trình, công thức, cú pháp).
	Code *TeachingSlideCode `json:"code,omitempty"`
	// VisualHTML: mã HTML/CSS/SVG nội tuyến an toàn do AI tự viết cho slide trực quan 16:9.
	VisualHTML string `json:"visual_html,omitempty"`
}
type TeachingQuestion struct {
	Question      string   `json:"question"`
	Options       []string `json:"options"`
	CorrectAnswer *int     `json:"correct_answer"`
	Explanation   string   `json:"explanation"`
	// Difficulty / Topic (tuỳ chọn): mức độ (easy|medium|hard) và chủ đề con, giúp giáo viên rà đề nhanh.
	Difficulty string `json:"difficulty,omitempty"`
	Topic      string `json:"topic,omitempty"`
}
type TeachingArtifact struct {
	Kind      string             `json:"kind"`
	Title     string             `json:"title"`
	Slides    []TeachingSlide    `json:"slides,omitempty"`
	Questions []TeachingQuestion `json:"questions,omitempty"`
	// Dàn ý / bài đọc / bài tập lập trình (open_design_lesson_parts.go): mỗi artifact chỉ mang trường của loại mình.
	Outline  *TeachingOutline  `json:"outline,omitempty"`
	Reading  *TeachingReading  `json:"reading,omitempty"`
	Exercise *TeachingExercise `json:"exercise,omitempty"`
}
type TeachingDocument struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

func boundedText(s string, min, max int) bool {
	n := utf8.RuneCountInString(strings.TrimSpace(s))
	return n >= min && n <= max
}

func ValidateTeachingArtifact(a *TeachingArtifact) error {
	invalid := errors.New("Kết quả AI chưa đúng cấu trúc. Bản nháp trước được giữ nguyên; hãy thử lại với yêu cầu cụ thể hơn.")
	if a == nil || !boundedText(a.Title, 1, 160) {
		return invalid
	}
	if (a.Kind == "slides" || a.Kind == "quiz") && (a.Outline != nil || a.Reading != nil || a.Exercise != nil) {
		return invalid
	}
	switch a.Kind {
	case "outline", "reading", "exercise":
		if !validLessonPart(a) {
			return invalid
		}
	case "slides":
		if len(a.Slides) < 1 || len(a.Slides) > 20 || len(a.Questions) > 0 {
			return invalid
		}
		for _, s := range a.Slides {
			if !boundedText(s.Title, 1, 140) || !boundedText(s.Subtitle, 0, 320) || !boundedText(s.Notes, 0, 3000) || len(s.Bullets) > 6 || len(s.Items) > 6 {
				return invalid
			}
			switch s.Layout {
			case "cover", "section", "content", "split", "cards", "kpi", "statement", "visual", "summary":
			default:
				return invalid
			}
			if !boundedText(s.Highlight, 0, 300) || !boundedText(s.VisualHTML, 0, 16000) {
				return invalid
			}
			if s.VisualHTML != "" && forbiddenVisualHTML.MatchString(s.VisualHTML) {
				return invalid
			}
			if s.Code != nil {
				if !boundedText(s.Code.Language, 0, 32) || !boundedText(s.Code.Content, 1, 2400) || !boundedText(s.Code.Caption, 0, 160) {
					return invalid
				}
			}
			for _, it := range s.Items {
				if !boundedText(it.Title, 0, 120) || !boundedText(it.Text, 0, 320) || !boundedText(it.Label, 0, 60) || !boundedText(it.Value, 0, 40) || !boundedText(it.Note, 0, 160) {
					return invalid
				}
			}
			for _, b := range s.Bullets {
				if !boundedText(b, 1, 240) {
					return invalid
				}
			}
		}
	case "quiz":
		if len(a.Questions) < 1 || len(a.Questions) > 30 || len(a.Slides) > 0 {
			return invalid
		}
		for _, q := range a.Questions {
			if !boundedText(q.Question, 1, 1000) || len(q.Options) != 4 || q.CorrectAnswer == nil || *q.CorrectAnswer < 0 || *q.CorrectAnswer > 3 || !boundedText(q.Explanation, 1, 1600) {
				return invalid
			}
			if q.Difficulty != "" && q.Difficulty != "easy" && q.Difficulty != "medium" && q.Difficulty != "hard" {
				return invalid
			}
			if !boundedText(q.Topic, 0, 80) {
				return invalid
			}
			seen := map[string]bool{}
			for _, option := range q.Options {
				key := strings.ToLower(strings.TrimSpace(option))
				if !boundedText(option, 1, 500) || seen[key] {
					return invalid
				}
				seen[key] = true
			}
		}
	default:
		return invalid
	}
	return nil
}

func parseTeachingArtifact(content, kind string) (*TeachingArtifact, error) {
	content = strings.TrimSpace(content)
	if strings.HasPrefix(content, "```") {
		if pos := strings.Index(content, "\n"); pos >= 0 {
			content = content[pos+1:]
		}
		content = strings.TrimSpace(strings.TrimSuffix(content, "```"))
	}
	var artifact TeachingArtifact
	if json.Unmarshal([]byte(content), &artifact) != nil || artifact.Kind != kind {
		return nil, ErrDesignTruncated
	}
	if err := ValidateTeachingArtifact(&artifact); err != nil {
		return nil, err
	}
	return &artifact, nil
}

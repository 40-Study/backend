package service

// Nguồn nội dung của từng bài giảng mà AI Studio đọc thêm ngoài bài đọc và quiz: lời thoại video (phụ đề .vtt
// giáo viên tải lên, lời thoại đã lưu của phiên học video, hoặc bản chép lời cũ) và đề bài tập lập trình đã có.
// Chỉ được gọi sau khi lessonOwned đã xác nhận bài giảng thuộc khoá của giáo viên.

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/hlsauth"
	"study.com/v1/internal/model"
)

const designSubtitleMaxBytes = 2 << 20

// designSubtitleStore: phần của kho object dùng để đọc file phụ đề trong bucket video.
type designSubtitleStore interface {
	GetDefaultBucket() string
	GetObject(ctx context.Context, bucket, objectKey string) (io.ReadCloser, error)
}

// WithLessonSources gắn dịch vụ bài tập (đọc đề + lưu bài tập mới) và kho phụ đề. Cả hai đều tuỳ chọn.
func (w *OpenDesignWorkspace) WithLessonSources(exercises *ExerciseService, subtitles designSubtitleStore) *OpenDesignWorkspace {
	w.exercises, w.subtitles = exercises, subtitles
	return w
}

var (
	vttTimingRE = regexp.MustCompile(`^(?:(\d+):)?(\d{2}):(\d{2})[.,]\d{3}\s+-->`)
	vttTagRE    = regexp.MustCompile(`<[^>]*>`)
)

// designVTTText đổi file WebVTT thành các dòng "[MM:SS] lời thoại"; bỏ tiêu đề, ghi chú, số thứ tự cue và thẻ định dạng.
func designVTTText(raw string) string {
	var b strings.Builder
	stamp, skipping := "", false
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(line, "\xef\xbb\xbf"))
		if line == "" {
			stamp, skipping = "", false
			continue
		}
		if m := vttTimingRE.FindStringSubmatch(line); m != nil {
			h, _ := strconv.Atoi(m[1])
			mm, _ := strconv.Atoi(m[2])
			ss, _ := strconv.Atoi(m[3])
			stamp = "[" + designClock(float64(h*3600+mm*60+ss)) + "] "
			continue
		}
		if strings.HasPrefix(line, "WEBVTT") || strings.HasPrefix(line, "NOTE") || strings.HasPrefix(line, "STYLE") || strings.HasPrefix(line, "REGION") {
			skipping = true
		}
		if skipping || stamp == "" {
			continue // dòng ngoài cue (tiêu đề, khối ghi chú, số thứ tự cue)
		}
		if text := strings.TrimSpace(vttTagRE.ReplaceAllString(line, "")); text != "" {
			b.WriteString(stamp + text + "\n")
		}
	}
	return strings.TrimSpace(b.String())
}

func (w *OpenDesignWorkspace) subtitleText(ctx context.Context, storedURL string) string {
	if w.subtitles == nil {
		return ""
	}
	key, ok := hlsauth.ObjectKey(storedURL)
	if !ok {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	reader, err := w.subtitles.GetObject(ctx, w.subtitles.GetDefaultBucket(), key)
	if err != nil {
		return ""
	}
	defer reader.Close()
	raw, err := io.ReadAll(io.LimitReader(reader, designSubtitleMaxBytes))
	if err != nil {
		return ""
	}
	return designVTTText(string(raw))
}

// videoTranscript: lời thoại của video trong bài giảng, theo thứ tự ưu tiên phụ đề giáo viên tải lên, lời thoại
// đã lưu của phiên học video, rồi bản chép lời cũ. Hai nguồn sau lưu theo bài giảng chứ không theo từng video, nên
// chỉ dùng khi lessonLevel = true. Không có nguồn nào thì trả chuỗi rỗng.
func (w *OpenDesignWorkspace) videoTranscript(ctx context.Context, lessonID uuid.UUID, content model.LessonContent, budget int, lessonLevel bool) string {
	text := ""
	if content.SubtitleURL != nil && *content.SubtitleURL != "" {
		text = w.subtitleText(ctx, *content.SubtitleURL)
	}
	if text != "" || !lessonLevel {
		return clip(text, budget)
	}
	if w.hasTable(ctx, tableSessionTranscripts) {
		text, _ = w.transcriptLines(ctx, "vod", lessonID, budget)
	}
	if text == "" {
		var legacy *string
		w.db.WithContext(ctx).Model(&model.LessonVideo{}).Select("transcription").Where("lesson_id = ?", lessonID).Limit(1).Scan(&legacy)
		if legacy != nil {
			text = strings.TrimSpace(*legacy)
		}
	}
	return clip(text, budget)
}

// exerciseDigest: đề bài tập lập trình đã có trong bài giảng. Test ẩn chỉ được đếm, không đưa nội dung cho AI.
func (w *OpenDesignWorkspace) exerciseDigest(ctx context.Context, exerciseID uuid.UUID, budget int) string {
	var ex model.CourseExercise
	if w.db.WithContext(ctx).Preload("TestCases").Where("id = ?", exerciseID).First(&ex).Error != nil {
		return ""
	}
	hidden := 0
	var b strings.Builder
	fmt.Fprintf(&b, "Bài tập lập trình: %s (độ khó %s; ngôn ngữ %s)\n%s\n", ex.Title, ex.Difficulty, strings.Join(ex.Language, ", "), designPlainText(ex.Description))
	for _, t := range ex.TestCases {
		if t.IsHidden {
			hidden++
			continue
		}
		fmt.Fprintf(&b, "Test mẫu: %q → %q\n", clip(t.Input, 200), clip(t.ExpectedOutput, 200))
	}
	fmt.Fprintf(&b, "Tổng %d test, trong đó %d test ẩn.", len(ex.TestCases), hidden)
	return clip(b.String(), budget)
}

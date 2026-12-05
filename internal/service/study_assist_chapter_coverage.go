package service

// Dấu vết "chương đã tóm tắt phần nào của bản chép lời". Mỗi chương lưu kèm mốc cuối, số đoạn và mã băm của cửa sổ đã
// đưa cho model, để biết khi nào cần tạo lại: đoạn tới muộn (STT chạy song song nên đoạn dài có thể về sau đoạn ngắn),
// lời được chỉnh lại, hoặc giáo viên thay hẳn bản chép lời khác. Kèm bộ đếm lỗi để chương hỏng mãi không bị gọi LLM dồn dập.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	// Thời gian chờ sau ranh giới 300 s trước khi tóm tắt chương cuộn: dài hơn một đoạn STT tối đa (20 s) cộng một
	// nhịp gom lô của note-taker (5 s), để đoạn kết thúc ngay trước ranh giới kịp về.
	studyChapterGraceSeconds = 30.0

	studyChapterFailureLimit   = 3 // sau từng này lần lỗi liên tiếp, chương bị hoãn lâu hơn
	studyChapterFailureBackoff = 30 * time.Minute
)

// studyChaptersCoveredKey: hash chương -> chapterCoverage của lần tóm tắt gần nhất.
func studyChaptersCoveredKey(key string) string { return studyChaptersKey(key) + ":covered" }

func studyChapterFailuresKey(key string, idx int) string {
	return studyChaptersKey(key) + ":failures:" + strconv.Itoa(idx)
}

type chapterCoverage struct {
	End    float64 `json:"end"`    // mốc cuối đã yêu cầu tóm tắt (chương final có thể kết thúc sớm hơn mốc này)
	Count  int     `json:"count"`  // số đoạn trong cửa sổ
	Digest string  `json:"digest"` // băm (người nói, start, end, text) của các đoạn trong cửa sổ
}

func coverageOf(window []StudySegment, end float64) chapterCoverage {
	h := sha256.New()
	for _, seg := range window {
		fmt.Fprintf(h, "%s|%.2f|%.2f|%s\n", seg.SpeakerID, seg.Start, seg.End, seg.Text)
	}
	return chapterCoverage{End: end, Count: len(window), Digest: hex.EncodeToString(h.Sum(nil))}
}

// covers: lần tóm tắt cũ còn dùng được cho cửa sổ hiện tại. Cửa sổ dài thêm, có thêm đoạn, hoặc cùng số đoạn nhưng nội
// dung khác thì phải tạo lại. Cửa sổ ÍT đoạn hơn là do phần cũ nhất của bản chép lời bị cắt theo trần lưu trữ: giữ chương
// cũ (nó được tóm tắt từ nhiều dữ liệu hơn).
func (c chapterCoverage) covers(now chapterCoverage) bool {
	if now.End > c.End || now.Count > c.Count {
		return false
	}
	return now.Count < c.Count || now.Digest == c.Digest
}

// chapterCovered báo chương idx đã được tóm tắt đủ cho cửa sổ hiện tại. Lỗi Redis trả error để bên gọi bỏ qua lượt này.
func (s *StudyAssistService) chapterCovered(ctx context.Context, key, field string, now chapterCoverage) (bool, error) {
	raw, err := s.rdb.HGet(ctx, studyChaptersCoveredKey(key), field).Bytes()
	if err == redis.Nil {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var have chapterCoverage
	if json.Unmarshal(raw, &have) != nil {
		return false, nil
	}
	return have.covers(now), nil
}

// dropStaleChapters chạy khi bản chép lời bị THAY (không phải nối thêm): xoá các chương không còn khớp nội dung mới.
// Chương mà cửa sổ của nó vẫn y nguyên (giáo viên tải lại đúng tệp cũ) được giữ, không tốn thêm lượt gọi model.
func (s *StudyAssistService) dropStaleChapters(ctx context.Context, key string, segments []StudySegment) error {
	hkey, ckey := studyChaptersKey(key), studyChaptersCoveredKey(key)
	fields, err := s.rdb.HKeys(ctx, hkey).Result()
	if err != nil || len(fields) == 0 {
		return err
	}
	covered, err := s.rdb.HGetAll(ctx, ckey).Result()
	if err != nil {
		return err
	}
	stale := []string{}
	for _, field := range fields {
		idx, convErr := strconv.Atoi(field)
		var have chapterCoverage
		if convErr != nil || json.Unmarshal([]byte(covered[field]), &have) != nil {
			stale = append(stale, field)
			continue
		}
		window := chapterWindowSegments(segments, float64(idx)*studyChapterSeconds, have.End)
		if now := coverageOf(window, have.End); now.Count != have.Count || now.Digest != have.Digest {
			stale = append(stale, field)
		}
	}
	if len(stale) == 0 {
		return nil
	}
	pipe := s.rdb.TxPipeline()
	pipe.HDel(ctx, hkey, stale...)
	pipe.HDel(ctx, ckey, stale...)
	for _, field := range stale {
		if idx, convErr := strconv.Atoi(field); convErr == nil {
			pipe.Del(ctx, studyChapterFailuresKey(key, idx))
		}
	}
	_, err = pipe.Exec(ctx)
	return err
}

// noteChapterFailure đếm lỗi liên tiếp của một chương cuộn; tới ngưỡng thì kéo dài lock để chương đó nghỉ lâu hơn thay vì
// gọi lại harness + Viettel sau mỗi lần lock hết hạn.
func (s *StudyAssistService) noteChapterFailure(key string, idx int, lock string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	fkey := studyChapterFailuresKey(key, idx)
	n, err := s.rdb.Incr(ctx, fkey).Result()
	if err != nil {
		return
	}
	s.rdb.Expire(ctx, fkey, studyChapterTTL)
	if n >= studyChapterFailureLimit {
		s.rdb.Expire(ctx, lock, studyChapterFailureBackoff)
	}
}

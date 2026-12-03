package service

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/minio/minio-go/v7"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/hlsauth"
)

// aiMemorySubtitleStore: kho tệp trong bộ nhớ, ghi lại (bucket, khoá) đã được đọc.
type aiMemorySubtitleStore struct {
	bucket  string
	objects map[string]string
	reads   []string
}

func (m *aiMemorySubtitleStore) GetDefaultBucket() string { return m.bucket }
func (m *aiMemorySubtitleStore) StatObject(_ context.Context, bucket, key string) (minio.ObjectInfo, error) {
	body, ok := m.objects[bucket+"/"+key]
	if !ok {
		return minio.ObjectInfo{}, errors.New("not found")
	}
	return minio.ObjectInfo{Key: key, Size: int64(len(body))}, nil
}
func (m *aiMemorySubtitleStore) GetObject(_ context.Context, bucket, key string) (io.ReadCloser, error) {
	m.reads = append(m.reads, bucket+"/"+key)
	return io.NopCloser(strings.NewReader(m.objects[bucket+"/"+key])), nil
}

// Phụ đề chỉ được đọc từ đúng bucket video đã cấu hình và chỉ tệp .vtt: URL ngoài, bucket khác, tệp khác đều bị từ
// chối trước khi chạm vào kho tệp.
func TestAISubtitleFetcher_OnlyVTTInConfiguredBucket(t *testing.T) {
	hlsauth.ConfigureObjectBucket("videos")
	defer hlsauth.ConfigureObjectBucket("")
	vtt := "WEBVTT\n\n1\n00:00:01.000 --> 00:00:03.000\nXin chào các em\n\n2\n00:00:03.000 --> 00:00:05.000\nHôm nay học đệ quy\n"
	store := &aiMemorySubtitleStore{bucket: "videos", objects: map[string]string{
		"videos/subs/lesson-1.vtt":  vtt,
		"videos/raw/lesson-1.mp4":   "VIDEO-GOC",
		"private/subs/lesson-1.vtt": "WEBVTT\n\nTEP-CUA-BUCKET-KHAC",
		"videos/subs/huge.vtt":      strings.Repeat("a", aiSubtitleMaxBytes+1),
	}}
	fetch := NewAISubtitleFetcher(store)

	for _, url := range []string{
		"http://minio:9000/videos/subs/lesson-1.vtt",
		"https://cdn.example.test/videos/subs/lesson-1.vtt",
		"/api/hls/object?key=subs%2Flesson-1.vtt&exp=1&uid=u&sig=s",
	} {
		text, err := fetch(context.Background(), url)
		if err != nil || text != "Xin chào các em Hôm nay học đệ quy" {
			t.Fatalf("%s: phải đọc được lời thoại, nhận %q err=%v", url, text, err)
		}
	}
	before := len(store.reads)
	for name, url := range map[string]string{
		"bucket khác":              "http://minio:9000/private/subs/lesson-1.vtt",
		"tệp không phải phụ đề":    "http://minio:9000/videos/raw/lesson-1.mp4",
		"khoá ký trỏ tệp video":    "/api/hls/object?key=raw%2Flesson-1.mp4",
		"khoá có ..":               "/api/hls/object?key=subs%2F..%2F..%2Fprivate%2Fsubs%2Flesson-1.vtt",
		"đường dẫn API khác":       "/api/internal/secret.vtt",
		"máy chủ ngoài, bucket lạ": "https://evil.example.test/other/x.vtt",
		"phụ đề quá lớn":           "http://minio:9000/videos/subs/huge.vtt",
		"rỗng":                     "",
	} {
		if text, err := fetch(context.Background(), url); err == nil || text != "" {
			t.Errorf("%s: phải bị từ chối, nhận %q", name, text)
		}
	}
	if len(store.reads) != before {
		t.Fatalf("yêu cầu bị từ chối không được đọc object nào, đã đọc %v", store.reads[before:])
	}
	if NewAISubtitleFetcher(nil) != nil {
		t.Fatalf("không có kho tệp thì không có bộ đọc phụ đề")
	}
}

// Bài có nhiều video: chỉ đọc phụ đề của 3 video đầu, và khi hết quỹ thời gian chung thì dừng hẳn, các video còn lại
// chỉ góp tiêu đề.
func TestAITools_LessonText_CapsSubtitleFetches(t *testing.T) {
	sub := "s.vtt"
	lesson := &dto.LessonResponseDTO{Title: "Bài nhiều video"}
	for i := 0; i < 5; i++ {
		lesson.Contents = append(lesson.Contents, dto.LessonContentResponseDTO{Type: "video", SubtitleURL: &sub})
	}
	calls := 0
	svc := &AIPlatformToolService{d: AIPlatformToolDeps{SubtitleText: func(ctx context.Context, _ string) (string, error) {
		calls++
		if _, hasDeadline := ctx.Deadline(); !hasDeadline {
			t.Errorf("lời gọi đọc phụ đề phải mang hạn thời gian chung")
		}
		return "lời giảng", nil
	}}}
	items, body := svc.lessonText(context.Background(), lesson)
	if calls != aiLessonMaxSubtitles || len(items) != 5 || strings.Count(body, "lời giảng") != aiLessonMaxSubtitles ||
		items[2]["has_transcript"] != true || items[3]["has_transcript"] != false {
		t.Fatalf("chỉ 3 video đầu được đọc phụ đề, nhận %d lời gọi, items=%s", calls, aiToolJSON(items))
	}

	// Ngữ cảnh đã bị huỷ (hết quỹ thời gian): không gọi kho tệp nữa.
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	calls = 0
	if items, body = svc.lessonText(cancelled, lesson); calls != 0 || body != "" || len(items) != 5 {
		t.Fatalf("hết thời gian thì không đọc phụ đề nào, nhận %d lời gọi", calls)
	}
}

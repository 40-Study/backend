package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/aiharness"
	"study.com/v1/internal/config"
)

// chapterHarness: harness giả có khóa (gọi nền từ nhiều goroutine), ghi payload theo chapter_index.
type chapterHarness struct {
	mu       sync.Mutex
	payloads map[int]map[string]interface{}
	profiles []string
	calls    map[int]int
	delay    time.Duration
	reply    func(idx int) interface{}
}

func startChapterHarness(t *testing.T, delay time.Duration, reply func(idx int) interface{}) *chapterHarness {
	t.Helper()
	h := &chapterHarness{payloads: map[int]map[string]interface{}{}, calls: map[int]int{}, delay: delay, reply: reply}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var sec int64
		fmt.Sscan(r.Header.Get("X-Harness-Timestamp"), &sec)
		if _, sig := aiharness.Sign("secret", body, time.Unix(sec, 0)); sig != r.Header.Get("X-Harness-Signature") || r.URL.Path != "/v1/flows/lecture-chapter" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var in struct {
			Payload          map[string]interface{} `json:"payload"`
			ReasoningProfile string                 `json:"reasoning_profile"`
		}
		_ = json.Unmarshal(body, &in)
		idx := int(in.Payload["chapter_index"].(float64))
		h.mu.Lock()
		h.calls[idx]++
		h.payloads[idx] = in.Payload
		h.profiles = append(h.profiles, in.ReasoningProfile)
		h.mu.Unlock()
		time.Sleep(h.delay)
		_ = json.NewEncoder(w).Encode(h.reply(idx))
	}))
	t.Cleanup(srv.Close)
	restore := aiharness.SetDefault(aiharness.Config{Enabled: true, URL: srv.URL, Secret: "secret", Flows: map[string]bool{"lecture-chapter": true}, Timeout: 5 * time.Second})
	t.Cleanup(restore)
	return h
}

func okChapter(idx int) interface{} {
	return map[string]interface{}{"chapter": map[string]interface{}{
		"index": idx, "start": 0, "end": 0, "title": fmt.Sprintf("Chương %d", idx),
		"key_points": []string{"Ý một", "Ý hai", "Ý ba"},
		"student_qas": []map[string]interface{}{
			{"question": "Base case là gì?", "answer": "Điều kiện dừng.", "ts": float64(idx)*300 + 10},
			{"question": "Ngoài cửa sổ", "answer": "Bị loại.", "ts": 99999},
		},
		"concepts": []string{"đệ quy"},
	}}
}

func (h *chapterHarness) callCount(idx int) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.calls[idx]
}

func (h *chapterHarness) totalCalls() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, c := range h.calls {
		n += c
	}
	return n
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func liveKey(t *testing.T) (string, StudyScope) {
	t.Helper()
	scope := StudyScope{SessionID: uuid.NewString()}
	key, err := StudyScopeKey(scope, uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	return key, scope
}

func TestStudyAssist_SaveContextKeepsSpeakerFieldsAndOldPayloads(t *testing.T) {
	svc, _ := studyTestService(t)
	key, scope := liveKey(t)
	_, err := svc.SaveContext(context.Background(), key, StudyContextUpdate{StudyScope: scope, Append: true, Segments: []StudySegment{
		{Start: 0, End: 10, Text: "Chào cả lớp.", SpeakerID: " t-1 ", SpeakerName: " Cô Lan ", SpeakerRole: "Teacher"},
		{Start: 10, End: 20, Text: "Em hỏi base case ạ?", SpeakerID: "s-9", SpeakerName: "Minh", SpeakerRole: "student"},
		{Start: 20, End: 30, Text: "Đoạn kiểu cũ không có người nói."},
	}})
	if err != nil {
		t.Fatal(err)
	}
	lec, _ := svc.LoadContext(context.Background(), key)
	if len(lec.Segments) != 3 {
		t.Fatalf("segments: %+v", lec.Segments)
	}
	if g := lec.Segments[0]; g.SpeakerRole != "teacher" || g.SpeakerName != "Cô Lan" || g.SpeakerID != "t-1" {
		t.Fatalf("speaker fields not kept/normalized: %+v", g)
	}
	if g := lec.Segments[1]; g.SpeakerRole != "student" || g.SpeakerName != "Minh" {
		t.Fatalf("student speaker lost: %+v", g)
	}
	if g := lec.Segments[2]; g.SpeakerID != "" || g.SpeakerRole != "" {
		t.Fatalf("old payload gained speaker data: %+v", g)
	}
	raw, _ := json.Marshal(lec.Segments[2])
	if strings.Contains(string(raw), "speaker") {
		t.Fatalf("empty speaker fields must be omitted: %s", raw)
	}
	for _, bad := range []StudySegment{
		{Start: 0, End: 5, Text: "x", SpeakerRole: "admin"},
		{Start: 0, End: 5, Text: "x", SpeakerName: strings.Repeat("a", 101)},
	} {
		if _, err := svc.SaveContext(context.Background(), key, StudyContextUpdate{StudyScope: scope, Append: true, Segments: []StudySegment{bad}}); err == nil {
			t.Fatalf("accepted invalid speaker: %+v", bad)
		}
	}
}

func TestStudyAssist_ConcurrentSaveContextLosesNoSegments(t *testing.T) {
	svc, _ := studyTestService(t)
	key, scope := liveKey(t)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := svc.SaveContext(context.Background(), key, StudyContextUpdate{StudyScope: scope, Append: true, Segments: []StudySegment{
				{Start: float64(i * 10), End: float64(i*10 + 10), Text: fmt.Sprintf("đoạn %d", i)},
			}})
			if err != nil {
				t.Errorf("save %d: %v", i, err)
			}
		}(i)
	}
	wg.Wait()
	if lec, _ := svc.LoadContext(context.Background(), key); len(lec.Segments) != 20 {
		t.Fatalf("lost updates: %d/20 segments", len(lec.Segments))
	}
}

func TestStudyAssist_ChaptersTriggerAtEachFiveMinuteBoundary(t *testing.T) {
	h := startChapterHarness(t, 0, okChapter)
	svc, _ := studyTestService(t)
	key, scope := liveKey(t)
	save := func(from, to float64) {
		t.Helper()
		_, err := svc.SaveContext(context.Background(), key, StudyContextUpdate{StudyScope: scope, Append: true, Materials: "Slide đệ quy", Segments: []StudySegment{
			{Start: from, End: to, Text: fmt.Sprintf("lời giảng %.0f-%.0f", from, to), SpeakerID: "t-1", SpeakerName: "Cô Lan", SpeakerRole: "teacher"},
		}})
		if err != nil {
			t.Fatal(err)
		}
	}
	chapters := func() []StudyChapterSummary {
		lec, _ := svc.LoadContext(context.Background(), key)
		return lec.Chapters
	}

	save(0, 299)
	time.Sleep(150 * time.Millisecond)
	if h.totalCalls() != 0 {
		t.Fatalf("chapter triggered before the 300 s boundary")
	}
	for step, boundary := range []float64{300, 600, 900} {
		// Vừa chạm ranh giới chưa đủ: chương chỉ chạy sau khoảng chờ đoạn tới muộn.
		save(boundary-1, boundary)
		time.Sleep(150 * time.Millisecond)
		if h.totalCalls() != step {
			t.Fatalf("at %.0f s: chapter %d summarized inside the grace period", boundary, step)
		}
		save(boundary+studyChapterGraceSeconds-1, boundary+studyChapterGraceSeconds)
		want := step + 1
		waitFor(t, fmt.Sprintf("%d chapters", want), func() bool { return len(chapters()) == want })
		if h.totalCalls() != want {
			t.Fatalf("at %.0f s: %d harness calls, want %d", boundary, h.totalCalls(), want)
		}
	}
	got := chapters()
	for i, c := range got {
		if c.Index != i || c.Start != float64(i)*300 || c.End != float64(i+1)*300 || c.Title != fmt.Sprintf("Chương %d", i) {
			t.Fatalf("chapter %d: %+v", i, c)
		}
		if len(c.KeyPoints) != 3 || len(c.StudentQAs) != 1 || c.StudentQAs[0].Question != "Base case là gì?" || c.Concepts[0] != "đệ quy" {
			t.Fatalf("chapter %d content not normalized: %+v", i, c)
		}
	}
	// Payload đúng contract: đúng 6 khóa (kèm is_final=false cho chương cuộn), materials là chuỗi, segments mang trường người nói.
	p := h.payloads[1]
	h.mu.Lock()
	for _, profile := range h.profiles {
		if profile != "FAST" {
			t.Fatalf("reasoning_profile = %q, want FAST", profile)
		}
	}
	h.mu.Unlock()
	if len(p) != 6 || p["is_final"] != false || p["chapter_index"].(float64) != 1 || p["window_start"].(float64) != 300 || p["window_end"].(float64) != 600 || p["materials"] != "Slide đệ quy" {
		t.Fatalf("payload: %+v", p)
	}
	segs := p["segments"].([]interface{})
	first := segs[0].(map[string]interface{})
	if first["speaker_role"] != "teacher" || first["speaker_name"] != "Cô Lan" || first["speaker_id"] != "t-1" {
		t.Fatalf("segment speaker fields missing in payload: %+v", first)
	}
	// Lưu lại cùng nội dung không chạy lại chương đã có.
	save(929, 930)
	time.Sleep(150 * time.Millisecond)
	if h.totalCalls() != 3 {
		t.Fatalf("finished chapters were summarized again: %d calls", h.totalCalls())
	}
}

func TestStudyAssist_ChapterNoDuplicateRunUnderConcurrency(t *testing.T) {
	h := startChapterHarness(t, 150*time.Millisecond, okChapter)
	svc, _ := studyTestService(t)
	key, scope := liveKey(t)
	segs := []StudySegment{{Start: 0, End: 300, Text: "a"}, {Start: 300, End: 630, Text: "b"}}
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := svc.SaveContext(context.Background(), key, StudyContextUpdate{StudyScope: scope, Append: true, Segments: segs}); err != nil {
				t.Errorf("save: %v", err)
			}
		}()
		wg.Add(1)
		go func() { // và gọi thẳng từ nhiều request cùng lúc
			defer wg.Done()
			svc.triggerChapters(key, StudyLectureContext{Segments: segs})
		}()
	}
	wg.Wait()
	waitFor(t, "2 chapters", func() bool { lec, _ := svc.LoadContext(context.Background(), key); return len(lec.Chapters) == 2 })
	time.Sleep(300 * time.Millisecond)
	if h.callCount(0) != 1 || h.callCount(1) != 1 {
		t.Fatalf("duplicate harness runs: chapter0=%d chapter1=%d", h.callCount(0), h.callCount(1))
	}
}

func TestStudyAssist_ChapterInvalidHarnessOutputIsNotStored(t *testing.T) {
	startChapterHarness(t, 0, func(int) interface{} {
		return map[string]interface{}{"chapter": map[string]interface{}{"title": "", "key_points": []string{}}}
	})
	svc, _ := studyTestService(t)
	key, scope := liveKey(t)
	if _, err := svc.SaveContext(context.Background(), key, StudyContextUpdate{StudyScope: scope, Append: true, Segments: []StudySegment{{Start: 0, End: 330, Text: "a"}}}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if lec, _ := svc.LoadContext(context.Background(), key); len(lec.Chapters) != 0 {
		t.Fatalf("invalid chapter stored: %+v", lec.Chapters)
	}
}

func TestStudyAssist_ChapterFallsBackToViettelWhenHarnessOff(t *testing.T) {
	restore := aiharness.SetDefault(aiharness.Config{})
	defer restore()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		content := "```json\n" + `{"chapter":{"title":"Đệ quy cơ bản","key_points":["Base case","Gọi lại chính nó"],"student_qas":[],"concepts":["đệ quy"]}}` + "\n```"
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"choices": []interface{}{map[string]interface{}{"message": map[string]string{"content": content}, "finish_reason": "stop"}}})
	}))
	defer server.Close()
	svc, _ := studyTestService(t)
	svc.llm = NewOpenDesignService(&config.Config{ViettelAIBaseURL: server.URL + "/v1", ViettelAIAPIKey: "k", ViettelAIModel: "m"})
	key, scope := liveKey(t)
	if _, err := svc.SaveContext(context.Background(), key, StudyContextUpdate{StudyScope: scope, Append: true, Segments: []StudySegment{{Start: 0, End: 330, Text: "Đệ quy cần base case."}}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "viettel chapter", func() bool { lec, _ := svc.LoadContext(context.Background(), key); return len(lec.Chapters) == 1 })
	lec, _ := svc.LoadContext(context.Background(), key)
	if c := lec.Chapters[0]; c.Title != "Đệ quy cơ bản" || c.Index != 0 || c.End != 300 || len(c.KeyPoints) != 2 || c.StudentQAs == nil {
		t.Fatalf("chapter: %+v", c)
	}
	if calls.Load() != 1 {
		t.Fatalf("viettel calls: %d", calls.Load())
	}
}

func TestStudyAssist_ChapterSkippedCleanlyWithoutAnySummarizer(t *testing.T) {
	restore := aiharness.SetDefault(aiharness.Config{})
	defer restore()
	svc, _ := studyTestService(t)
	key, scope := liveKey(t)
	info, err := svc.SaveContext(context.Background(), key, StudyContextUpdate{StudyScope: scope, Append: true, Segments: []StudySegment{{Start: 0, End: 900, Text: "a"}}})
	if err != nil || info.SegmentCount != 1 {
		t.Fatalf("save must succeed without summarizer: %+v %v", info, err)
	}
	time.Sleep(100 * time.Millisecond)
	if lec, _ := svc.LoadContext(context.Background(), key); len(lec.Chapters) != 0 {
		t.Fatalf("chapters appeared with no summarizer: %+v", lec.Chapters)
	}
}

func TestDueChapterIndexes(t *testing.T) {
	// Chốt buổi (grace 0): chương đến hạn ngay tại ranh giới.
	for end, want := range map[float64]int{0: 0, 299.9: 0, 300: 1, 600: 2, 900: 3, 1199: 3, 1200: 4} {
		if got := dueChapterIndexes(end, 0); len(got) != want {
			t.Fatalf("lastEnd %.1f: %v want %d chapters", end, got, want)
		}
	}
	// Buổi còn chạy: phải vượt ranh giới đủ khoảng chờ. Mốc nhỏ hơn khoảng chờ không được làm chỉ số âm.
	for end, want := range map[float64]int{0: 0, 10: 0, 300: 0, 329.9: 0, 330: 1, 629: 1, 630: 2} {
		if got := dueChapterIndexes(end, studyChapterGraceSeconds); len(got) != want {
			t.Fatalf("with grace, lastEnd %.1f: %v want %d chapters", end, got, want)
		}
	}
	if got := dueChapterIndexes(300*100, 0); len(got) != studyChapterMaxPerTrigger || got[len(got)-1] != 99 {
		t.Fatalf("cap/newest: %v", got)
	}
}

func TestStudyAssist_FinalizeLectureChaptersClosesThePartialWindow(t *testing.T) {
	h := startChapterHarness(t, 0, okChapter)
	svc, _ := studyTestService(t)
	key, scope := liveKey(t)
	save := func(from, to float64) {
		t.Helper()
		if _, err := svc.SaveContext(context.Background(), key, StudyContextUpdate{StudyScope: scope, Append: true, Segments: []StudySegment{{Start: from, End: to, Text: fmt.Sprintf("lời %.0f", from)}}}); err != nil {
			t.Fatal(err)
		}
	}
	chapters := func() []StudyChapterSummary {
		lec, _ := svc.LoadContext(context.Background(), key)
		return lec.Chapters
	}

	save(0, 300)
	save(300, 450) // chương 0 khép, còn đoạn dở dang [300, 450]
	waitFor(t, "rolling chapter 0", func() bool { return len(chapters()) == 1 })
	if h.callCount(1) != 0 {
		t.Fatal("partial window summarized before finalize")
	}
	if err := svc.FinalizeLectureChapters(context.Background(), scope); err != nil {
		t.Fatal(err)
	}
	got := chapters()
	if len(got) != 2 || got[1].Index != 1 || got[1].Start != 300 || got[1].End != 450 {
		t.Fatalf("final chapter must end where the transcript ends: %+v", got)
	}
	p := h.payloads[1]
	if p["is_final"] != true || p["window_start"].(float64) != 300 || p["window_end"].(float64) != 450 || h.payloads[0]["is_final"] != false {
		t.Fatalf("final payload: %+v / rolling: %+v", p, h.payloads[0])
	}
	// Gọi lại không tạo thêm; transcript dài thêm thì chương cuối được tạo lại tới mốc mới.
	if err := svc.FinalizeLectureChapters(context.Background(), scope); err != nil || h.callCount(1) != 1 {
		t.Fatalf("repeat finalize: err=%v calls=%d", err, h.callCount(1))
	}
	save(450, 520)
	if err := svc.FinalizeLectureChapters(context.Background(), scope); err != nil || h.callCount(1) != 2 || chapters()[1].End != 520 {
		t.Fatalf("extended finalize: err=%v calls=%d chapters=%+v", err, h.callCount(1), chapters())
	}
}

func TestStudyAssist_FinalizeOnBoundaryHasNoPartialAndCatchesUpMissingChapters(t *testing.T) {
	h := startChapterHarness(t, 0, okChapter)
	svc, _ := studyTestService(t)
	key, scope := liveKey(t)
	// Một lần lưu duy nhất (như VOD): 600 s, chưa chương nào chạy xong vì finalize chạy đồng bộ ngay.
	raw, _ := json.Marshal(StudyLectureContext{Segments: []StudySegment{{Start: 0, End: 300, Text: "a"}, {Start: 300, End: 600, Text: "b"}}})
	if err := svc.rdb.Set(context.Background(), studyContextKey(key), raw, time.Hour).Err(); err != nil { // ghi thẳng: không kích hoạt chương cuộn
		t.Fatal(err)
	}
	if err := svc.FinalizeLectureChapters(context.Background(), scope); err != nil {
		t.Fatal(err)
	}
	lec, _ := svc.LoadContext(context.Background(), key)
	if len(lec.Chapters) != 2 || h.totalCalls() != 2 {
		t.Fatalf("chapters=%d calls=%d", len(lec.Chapters), h.totalCalls())
	}
	for _, p := range h.payloads {
		if p["is_final"] != false {
			t.Fatalf("no partial window exists, nothing may be final: %+v", p)
		}
	}
}

func TestStudyAssist_FinalizeWithoutTranscriptOrSummarizerIsANoop(t *testing.T) {
	restore := aiharness.SetDefault(aiharness.Config{})
	defer restore()
	svc, _ := studyTestService(t)
	_, scope := liveKey(t)
	if err := svc.FinalizeLectureChapters(context.Background(), scope); err != nil {
		t.Fatalf("empty session: %v", err)
	}
	scope2 := StudyScope{SessionID: uuid.NewString()}
	k2, _ := StudyScopeKey(scope2, uuid.Nil)
	if _, err := svc.SaveContext(context.Background(), k2, StudyContextUpdate{StudyScope: scope2, Append: true, Segments: []StudySegment{{Start: 0, End: 450, Text: "a"}}}); err != nil {
		t.Fatal(err)
	}
	if err := svc.FinalizeLectureChapters(context.Background(), scope2); err != nil {
		t.Fatalf("no summarizer: %v", err)
	}
}

func TestStudyAssist_FinalChapterKeepsHarnessEndButRollingDoesNot(t *testing.T) {
	startChapterHarness(t, 0, func(idx int) interface{} {
		r := okChapter(idx).(map[string]interface{})
		c := r["chapter"].(map[string]interface{})
		c["end"] = 440.0 // harness kết thúc chương ở đoạn cuối thật; với chương cuộn giá trị này phải bị bỏ qua
		if idx == 0 {
			c["end"] = 123.0
		}
		return r
	})
	svc, _ := studyTestService(t)
	key, scope := liveKey(t)
	if _, err := svc.SaveContext(context.Background(), key, StudyContextUpdate{StudyScope: scope, Append: true, Segments: []StudySegment{{Start: 0, End: 300, Text: "a"}, {Start: 300, End: 450, Text: "b"}}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "rolling chapter", func() bool { lec, _ := svc.LoadContext(context.Background(), key); return len(lec.Chapters) == 1 })
	if err := svc.FinalizeLectureChapters(context.Background(), scope); err != nil {
		t.Fatal(err)
	}
	lec, _ := svc.LoadContext(context.Background(), key)
	if len(lec.Chapters) != 2 || lec.Chapters[0].End != 300 || lec.Chapters[1].End != 440 {
		t.Fatalf("rolling must keep the window end, final must keep the harness end: %+v", lec.Chapters)
	}
	// Chương final kết thúc sớm hơn mốc cuối không bị tạo lại ở lần finalize sau.
	h := startChapterHarness(t, 0, okChapter)
	if err := svc.FinalizeLectureChapters(context.Background(), scope); err != nil || h.totalCalls() != 0 {
		t.Fatalf("repeat finalize regenerated: err=%v calls=%d", err, h.totalCalls())
	}
	// Giá trị end không hợp lệ (ngoài cửa sổ) quay về window_end.
	bad, _ := normalizeChapter(StudyChapterSummary{Title: "t", KeyPoints: []string{"k"}, End: 9999}, 1, 300, 450, true)
	if bad.End != 450 {
		t.Fatalf("out-of-window end: %+v", bad)
	}
}

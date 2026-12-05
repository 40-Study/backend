package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func seedChapter(t *testing.T, svc *StudyAssistService, key string, idx int, title string) {
	t.Helper()
	c := StudyChapterSummary{Index: idx, Start: float64(idx) * 300, End: float64(idx+1) * 300, Title: title, KeyPoints: []string{"ý " + title}, StudentQAs: []StudyChapterQA{}, Concepts: []string{}}
	raw, _ := json.Marshal(c)
	if err := svc.rdb.HSet(context.Background(), studyChaptersKey(key), fmt.Sprint(idx), raw).Err(); err != nil {
		t.Fatal(err)
	}
}

func TestStudyAssist_AskBundleCarriesAllFourLayers(t *testing.T) {
	svc, _ := studyTestService(t)
	key, scope := liveKey(t)
	segs := []StudySegment{}
	for m := 0; m < 20; m++ { // 20 phút, mỗi phút một đoạn
		seg := StudySegment{Start: float64(m * 60), End: float64(m*60 + 60), Text: fmt.Sprintf("nội dung phút %d chung chung", m), SpeakerID: "t-1", SpeakerName: "Cô Lan", SpeakerRole: "teacher"}
		switch m {
		case 2:
			seg.Text = "Con trỏ lưu địa chỉ ô nhớ và cần giải phóng bộ nhớ."
		case 5:
			seg.Text = "Bạn Minh hỏi về con trỏ và địa chỉ."
			seg.SpeakerID, seg.SpeakerName, seg.SpeakerRole = "s-9", "Minh", "student"
		case 19:
			seg.Text = "Cuối buổi nhắc lại bài tập về nhà."
		}
		segs = append(segs, seg)
	}
	if _, err := svc.SaveContext(context.Background(), key, StudyContextUpdate{StudyScope: scope, Append: true, Segments: segs, Materials: "Slide bài 7: con trỏ"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		seedChapter(t, svc, key, i, fmt.Sprintf("Chương số %d", i))
	}
	h := startHarness(t, "chat", map[string]func(http.ResponseWriter){"runs": func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: ai.result\ndata: {\"ok\":true,\"result\":{\"status\":\"completed\",\"answer\":\"ok\"}}\n\n")
	}})

	stream, _, cancel, err := svc.OpenAskStream(key, uuid.New(), "STUDENT", StudyAskRequest{StudyScope: scope, Question: "Con trỏ và địa chỉ là gì, ai hỏi?"})
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	for {
		if _, err := stream.RecvEvent(); err != nil {
			break
		}
	}
	bundle := h.payloads["runs"]["bundle"].(map[string]interface{})
	chapters := bundle["chapters"].([]interface{})
	if len(chapters) != 4 || chapters[0].(map[string]interface{})["start"].(float64) != 0 {
		t.Fatalf("layer 1 chapters from 00:00: %+v", chapters)
	}
	if bundle["transcript_materials"] != "Slide bài 7: con trỏ" {
		t.Fatalf("layer 4 materials: %v", bundle["transcript_materials"])
	}
	byText := map[string]map[string]interface{}{}
	for _, raw := range bundle["segments"].([]interface{}) {
		seg := raw.(map[string]interface{})
		byText[seg["text"].(string)] = seg
	}
	if _, ok := byText["Cuối buổi nhắc lại bài tập về nhà."]; !ok { // layer 2: phút 19 nguyên văn
		t.Fatalf("recent verbatim segment missing: %v", byText)
	}
	if _, ok := byText["nội dung phút 1 chung chung"]; ok {
		t.Fatalf("old non-matching segment leaked into bundle")
	}
	m2 := byText["Con trỏ lưu địa chỉ ô nhớ và cần giải phóng bộ nhớ."]
	m5 := byText["Bạn Minh hỏi về con trỏ và địa chỉ."]
	if m2 == nil || m2["speaker_name"] != "Cô Lan" || m2["speaker_role"] != "teacher" || m5 == nil || m5["speaker_role"] != "student" || m5["speaker_name"] != "Minh" {
		t.Fatalf("layer 3 keyword matches need speaker name+role: m2=%v m5=%v", m2, m5)
	}
	rt := h.payloads["runs"]["runtime_inputs"].(map[string]interface{})["workspace_items"].(string)
	for _, want := range []string{"[00:00 - 05:00] Chương số 0", "[15:00 - 20:00] Chương số 3", "Cô Lan (giáo viên): Con trỏ lưu địa chỉ", "Minh (học sinh): Bạn Minh hỏi", "Cô Lan (giáo viên): Cuối buổi", "Slide bài 7"} {
		if !strings.Contains(rt, want) {
			t.Fatalf("workspace text missing %q:\n%s", want, rt)
		}
	}
}

func TestBuildAskLayersRespectsCaps(t *testing.T) {
	segs := []StudySegment{}
	for i := 0; i < 200; i++ {
		segs = append(segs, StudySegment{Start: float64(i * 10), End: float64(i*10 + 10), Text: "từ khoá chung " + strings.Repeat("x", 80)})
	}
	layers := buildAskLayers(&StudyLectureContext{Segments: segs}, "từ khoá chung")
	if len(layers.Matched) != studyAskKeywordTopK {
		t.Fatalf("top-K: %d", len(layers.Matched))
	}
	if len(layers.Recent) != 24 || layers.Recent[0].Start != 1760 { // 240 s / 10 s + đoạn mới nhất
		t.Fatalf("recent window: %d from %.0f", len(layers.Recent), layers.Recent[0].Start)
	}
	total := 0
	for _, s := range layers.Segments() {
		total += segmentCost(s)
	}
	if total > studyAskContextBudget {
		t.Fatalf("segment budget exceeded: %d", total)
	}
	// Mọi lớp chỉ còn đoạn mới nhất khi một đoạn vượt cả ngân sách lớp gần nhất.
	if got := buildAskLayers(&StudyLectureContext{Segments: segs[:1]}, "x").Recent; len(got) != 1 {
		t.Fatalf("latest segment must always be kept: %d", len(got))
	}
}

func TestFormatChaptersFitsBudget(t *testing.T) {
	chapters := []StudyChapterSummary{}
	for i := 0; i < 200; i++ {
		chapters = append(chapters, StudyChapterSummary{Index: i, Start: float64(i) * 300, End: float64(i+1) * 300, Title: fmt.Sprintf("Chương %d", i), KeyPoints: []string{strings.Repeat("y", 150)}})
	}
	out := formatChapters(chapters)
	if n := len([]rune(out)); n > studyAskChapterBudget {
		t.Fatalf("over budget: %d", n)
	}
	if !strings.Contains(out, "Chương 199") || strings.Contains(out, "Chương 0\n") {
		t.Fatalf("newest chapters must survive, oldest dropped first")
	}
}

func TestSpeakerLabel(t *testing.T) {
	cases := map[string]StudySegment{
		"Cô Lan (giáo viên): ": {SpeakerName: "Cô Lan", SpeakerRole: "teacher"},
		"Minh: ":               {SpeakerName: "Minh"},
		"Học sinh: ":           {SpeakerRole: "student"},
		"":                     {},
	}
	for want, seg := range cases {
		if got := speakerLabel(seg); got != want {
			t.Fatalf("speakerLabel(%+v) = %q want %q", seg, got, want)
		}
	}
}

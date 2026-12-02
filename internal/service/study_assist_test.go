package service

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"net/http"
	"net/http/httptest"
	"strings"
	"study.com/v1/internal/config"
	"sync/atomic"
	"testing"
	"time"
)

const studyValidJSON = `{"is_teachable":true,"summary":["Vòng lặp for duyệt phần tử."],"questions":[{"question":"Vòng lặp for dùng để làm gì?","options":["Duyệt từng phần tử","Chỉ tạo biến","Xóa máy tính","Chỉ ghi tệp"],"correct_answer":0,"explanation":"for duyệt lần lượt từng phần tử của tập hợp.","difficulty":"medium","source_start":0,"source_end":20}]}`

func studyTestService(t *testing.T) (*StudyAssistService, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { rdb.Close() })
	return NewStudyAssistService(&config.Config{}, rdb), mr
}
func studyTestPool(t *testing.T, s *StudyAssistService, key string) {
	t.Helper()
	in := StudyGenerate{Count: 1, Segments: []StudySegment{{Start: 0, End: 20, Text: "Vòng lặp for duyệt phần tử."}}}
	pool, err := parseStudyPool(studyValidJSON, in)
	if err != nil {
		t.Fatal(err)
	}
	pool.CreatedAt = time.Now()
	raw, _ := json.Marshal(pool)
	if err = s.rdb.Set(context.Background(), key+":pool", raw, 20*time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
}
func TestStudyGenerateViettelCacheAndValidation(t *testing.T) {
	s, _ := studyTestService(t)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer secret-test" {
			t.Error("wrong provider endpoint or auth")
		}
		var body map[string]interface{}
		json.NewDecoder(r.Body).Decode(&body)
		if body["model"] != "DeepSeek-V4-Flash" {
			t.Error("configured model was not used")
		}
		json.NewEncoder(w).Encode(map[string]interface{}{"choices": []interface{}{map[string]interface{}{"message": map[string]string{"content": studyValidJSON}, "finish_reason": "stop"}}})
	}))
	defer server.Close()
	s.llm = NewOpenDesignService(&config.Config{ViettelAIBaseURL: server.URL + "/v1", ViettelAIAPIKey: "secret-test", ViettelAIModel: "DeepSeek-V4-Flash"})
	in := StudyGenerate{Count: 1, Segments: []StudySegment{{Start: 0, End: 20, Text: "Vòng lặp for duyệt phần tử."}}}
	a, err := s.Generate(context.Background(), "study:live:test", in)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Generate(context.Background(), "study:live:test", in)
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 || a.Questions[0].ID != b.Questions[0].ID {
		t.Fatal("shared cache did not preserve questions")
	}
	for _, bad := range []string{strings.Replace(studyValidJSON, `"correct_answer":0,`, "", 1), strings.Replace(studyValidJSON, `"source_end":20`, `"source_end":21`, 1), strings.Replace(studyValidJSON, `"Chỉ tạo biến"`, `"Duyệt từng phần tử"`, 1)} {
		if _, err := parseStudyPool(bad, in); err == nil {
			t.Fatal("accepted invalid answer/options/source")
		}
	}
	p, err := parseStudyPool(`{"is_teachable":false,"summary":[],"questions":[]}`, in)
	if err != nil || len(p.Questions) != 0 {
		t.Fatal("greetings should not create quiz")
	}
	multiSeg := StudyGenerate{
		Count: 1,
		Segments: []StudySegment{
			{Start: 0, End: 20, Text: "Vòng lặp for duyệt từng phần tử."},
			{Start: 20, End: 40, Text: "Có thể kết hợp với range để đếm chỉ số."},
		},
	}
	spanning := strings.Replace(studyValidJSON, `"source_end":20`, `"source_end":35`, 1)
	if parsed, err := parseStudyPool("```json\n"+spanning+"\n```", multiSeg); err != nil || len(parsed.Questions) != 1 {
		t.Fatalf("multi-segment source span should be accepted: %v", err)
	}
	if _, err := parseStudyPool(strings.Replace(studyValidJSON, `"source_end":20`, `"source_end":45`, 1), multiSeg); err == nil {
		t.Fatal("out-of-range source span should be rejected")
	}
}
func TestStudyPoolExtraQuestionsAreValidatedAndTrimmed(t *testing.T) {
	var pool StudyPool
	if err := json.Unmarshal([]byte(studyValidJSON), &pool); err != nil {
		t.Fatal(err)
	}
	extra := pool.Questions[0]
	extra.Question = "Câu hỏi bổ sung?"
	pool.Questions = append(pool.Questions, extra)
	in := StudyGenerate{Count: 1, Segments: []StudySegment{{Start: 0, End: 20, Text: "Vòng lặp for."}}}
	raw, _ := json.Marshal(pool)
	parsed, err := parseStudyPool(string(raw), in)
	if err != nil || len(parsed.Questions) != 1 {
		t.Fatalf("extra valid question: %v", err)
	}
	pool.Questions[1].Correct = nil
	raw, _ = json.Marshal(pool)
	if _, err := parseStudyPool(string(raw), in); err == nil {
		t.Fatal("accepted malformed extra answer")
	}
	in.Count = 3
	if _, err := parseStudyPool(studyValidJSON, in); err == nil {
		t.Fatal("accepted too few questions")
	}
}

func TestStudyIssueAnswerDeadlineCooldownAndPrivacy(t *testing.T) {
	s, _ := studyTestService(t)
	ctx := context.Background()
	key := "study:live:" + uuid.NewString()
	user := uuid.NewString()
	studyTestPool(t, s, key)
	ticket, err := s.Next(ctx, key, user, true)
	if err != nil || ticket == nil {
		t.Fatalf("issue: %v", err)
	}
	if ticket.Question.Correct != nil || ticket.Question.Explanation != "" {
		t.Fatal("leaked answers before submission")
	}
	again, _ := s.Next(ctx, key, user, true)
	if again.ID != ticket.ID {
		t.Fatal("reload should resume same deadline")
	}
	choice := 1
	answer, err := s.Answer(ctx, key, user, ticket.ID, &choice)
	if err != nil || answer.Correct || answer.TimedOut {
		t.Fatal("wrong response must still be timely")
	}
	changed := 0
	repeat, _ := s.Answer(ctx, key, user, ticket.ID, &changed)
	if repeat.Correct || *repeat.Choice != 1 {
		t.Fatal("second submission changed first result")
	}
	studyTestPool(t, s, key)
	next, _ := s.Next(ctx, key, user, true)
	if next != nil {
		t.Fatal("ignored 5 minute cooldown")
	}
	reports, _ := s.Report(ctx, key, user, false)
	if *reports[0].ResponseScore != 100 || *reports[0].ComprehensionScore != 0 {
		t.Fatal("conflated response and comprehension")
	}
	other := uuid.NewString()
	late, _ := s.Next(ctx, key, other, true)
	l, _ := s.learner(ctx, key, other)
	l.Tickets[0].Deadline = time.Now().Add(-time.Second)
	s.saveLearner(ctx, key, other, l)
	expired, err := s.Answer(ctx, key, other, late.ID, &changed)
	if err != nil || !expired.TimedOut || expired.Correct {
		t.Fatal("accepted late answer")
	}
	if _, err = s.Answer(ctx, key, user, late.ID, &changed); err == nil {
		t.Fatal("accepted another learner's ticket")
	}
}
func TestStudyUnansweredExpiryAndObservationReport(t *testing.T) {
	s, _ := studyTestService(t)
	ctx := context.Background()
	lesson := uuid.NewString()
	user := uuid.NewString()
	key := "study:vod:" + lesson + ":" + user
	studyTestPool(t, s, key)
	ticket, _ := s.Next(ctx, key, user, false)
	l, _ := s.learner(ctx, key, user)
	l.Tickets[0].Deadline = time.Now().Add(-time.Minute)
	s.saveLearner(ctx, key, user, l)
	reports, _ := s.Report(ctx, key, user, false)
	if reports[0].TimedOut != 1 || reports[0].Results[0].ID != ticket.ID {
		t.Fatal("abandoned question was not counted")
	}
	obs := StudyObservation{ID: uuid.NewString(), Position: 30, StudyObservationBin: StudyObservationBin{Seconds: 60, OnTab: 30, Pauses: 2, Rewinds: 1}}
	if err := s.Observe(ctx, key, user, obs); err != nil {
		t.Fatal(err)
	}
	s.Observe(ctx, key, user, obs)
	report, _ := s.Report(ctx, key, user, false)
	if report[0].ObservedSeconds != 60 || *report[0].OnTabPercentage != 50 || report[0].Timeline[30].Rewinds != 1 {
		t.Fatal("telemetry not idempotent")
	}
	obs.ID = uuid.NewString()
	obs.OnTab = 61
	if err := s.Observe(ctx, key, user, obs); err == nil {
		t.Fatal("accepted inconsistent observation")
	}
	teacherKey := "study:vod:" + lesson + ":" + uuid.NewString()
	all, _ := s.Report(ctx, teacherKey, "teacher", true)
	if len(all) != 1 {
		t.Fatal("teacher did not see lesson learners")
	}
	own, _ := s.Report(ctx, teacherKey, "teacher", false)
	if len(own) != 1 || own[0].Answered != 0 {
		t.Fatal("student report exposed others")
	}
}
func TestStudyWeightedComprehension(t *testing.T) {
	zero := 0
	one := 1
	l := studyLearner{Tickets: []StudyTicket{{Answered: true, Correct: true, Choice: &zero, Question: StudyQuestion{Difficulty: "hard"}}, {Answered: true, Choice: &one, Question: StudyQuestion{Difficulty: "easy"}}}}
	report := studyReport("student", l)
	if *report.ComprehensionScore != 75 || *report.ResponseScore != 100 {
		t.Fatal(fmt.Sprint(report))
	}
}

func TestStudyTranscribeUsesInternalWorkerAndCache(t *testing.T) {
	s, _ := studyTestService(t)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer internal-test" {
			t.Error("missing worker auth")
		}
		file, _, err := r.FormFile("audio")
		if err != nil {
			t.Error("missing audio multipart")
		} else {
			file.Close()
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"segments":[{"start":0,"end":20,"text":"Vòng lặp for"}]}`)
	}))
	defer server.Close()
	s.llm.cfg.StudySTTURL = server.URL
	s.llm.cfg.StudySTTToken = "internal-test"
	for i := 0; i < 2; i++ {
		segments, err := s.Transcribe(context.Background(), strings.NewReader("audio-sample"))
		if err != nil || len(segments) != 1 {
			t.Fatalf("transcribe: %v", err)
		}
	}
	if calls.Load() != 1 {
		t.Fatal("repeated audio was not cached")
	}
}

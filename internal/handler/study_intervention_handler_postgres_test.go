package handler_test

// Intervention quiz and session analytics over HTTP: Postgres on a temp schema, miniredis for the lecture
// context, a stub harness at the HTTP boundary.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/aiharness"
	"study.com/v1/internal/config"
	"study.com/v1/internal/database"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
	"study.com/v1/internal/testutil/pgtest"
)

func TestStudyIntervention_HTTP_Postgres(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	mk := func(name string) model.User {
		s := uuid.NewString()
		u := model.User{Email: "si-http-" + name + "-" + s + "@40study.test", PasswordHash: "x", UserName: "si-http-" + name + "-" + s[:8]}
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		return u
	}
	teacher, learner := mk("teacher"), mk("learner")
	course := model.Course{InstructorID: teacher.ID, Title: "Khoá", Slug: "si-http-" + uuid.NewString(), Price: decimal.Zero, Status: model.CourseStatusPublished}
	section := model.Section{CourseID: course.ID, Title: "C1", DisplayOrder: 1}
	if err := db.Create(&course).Error; err != nil {
		t.Fatal(err)
	}
	section.CourseID = course.ID
	lesson := model.Lesson{Title: "Đệ quy", DisplayOrder: 1}
	if err := db.Create(&section).Error; err != nil {
		t.Fatal(err)
	}
	lesson.SectionID = section.ID
	if err := db.Create(&lesson).Error; err != nil {
		t.Fatal(err)
	}

	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	scope := service.StudyScope{LessonID: lesson.ID.String()}
	key, _ := service.StudyScopeKey(scope, learner.ID)
	lecture, _ := json.Marshal(map[string]interface{}{"segments": []map[string]interface{}{
		{"start": 320, "end": 360, "text": "Đệ quy cần điều kiện dừng.", "speaker_role": "teacher"}}, "materials": "Slide"})
	if err := rdb.Set(context.Background(), key[:strings.LastIndex(key, ":")]+":context", lecture, time.Hour).Err(); err != nil {
		t.Fatal(err)
	}

	harness := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"is_teachable": true, "questions": []map[string]interface{}{{
			"question": "Đệ quy cần gì?", "options": []string{"Điều kiện dừng", "Vòng for", "Biến toàn cục", "Con trỏ"}, "correct_answer": 0,
			"explanation": "Cần base case.", "concept_tag": "base case", "source_start": 320, "source_end": 350}}})
	}))
	defer harness.Close()
	restore := aiharness.SetDefault(aiharness.Config{Enabled: true, URL: harness.URL, Secret: "s", Flows: map[string]bool{"*": true}, Timeout: 5 * time.Second})
	defer restore()

	access := func(_ context.Context, _ service.StudyScope, user uuid.UUID, _, _ bool) (bool, error) {
		return user == teacher.ID, nil
	}
	svc := service.NewStudySessionAnalyticsService(db, service.NewStudyAssistService(&config.Config{}, rdb), access, repository.NewParentStudentRepository(db))
	h := handler.NewStudyInterventionHandler(svc, nil)
	var actor uuid.UUID
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		if actor != uuid.Nil {
			c.Locals("user_id", actor)
		}
		return c.Next()
	})
	app.Post("/intervention/trigger", h.Trigger)
	app.Post("/intervention/submit", h.Submit)
	app.Get("/session-analytics", h.Analytics)
	call := func(method, path, body string) (int, map[string]json.RawMessage, string) {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res, err := app.Test(req, 10000)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(res.Body)
		var out map[string]json.RawMessage
		_ = json.Unmarshal(raw, &out)
		return res.StatusCode, out, string(raw)
	}

	if status, _, _ := call("POST", "/intervention/trigger", `{}`); status != 401 {
		t.Fatalf("unauthenticated: %d", status)
	}
	actor = learner.ID
	if status, _, _ := call("POST", "/intervention/trigger", `not json`); status != 400 {
		t.Fatalf("bad body: %d", status)
	}
	triggerBody := `{"lesson_id":"` + lesson.ID.String() + `","trigger_sec":600,"reason":"distracted"}`
	status, body, raw := call("POST", "/intervention/trigger", triggerBody)
	if status != 200 || body["quiz_set"] == nil || body["data"] == nil || strings.Contains(raw, "correct_answer") || strings.Contains(raw, "Cần base case") {
		t.Fatalf("trigger: %d %s", status, raw)
	}
	var set struct {
		ID        string `json:"id"`
		Questions []struct {
			ID string `json:"id"`
		} `json:"questions"`
	}
	_ = json.Unmarshal(body["quiz_set"], &set)
	if status, _, _ = call("POST", "/intervention/trigger", triggerBody); status != 409 {
		t.Fatalf("open set must be 409: %d", status)
	}
	submit := `{"quiz_set_id":"` + set.ID + `","answers":[{"question_id":"` + set.Questions[0].ID + `","choice":0}]}`
	status, body, raw = call("POST", "/intervention/submit", submit)
	if status != 200 || string(body["correct"]) != "1" || string(body["total"]) != "1" || body["data"] == nil || !strings.Contains(raw, `"correct_answer":0`) {
		t.Fatalf("submit: %d %s", status, raw)
	}
	if status, _, _ = call("POST", "/intervention/trigger", triggerBody); status != 204 {
		t.Fatalf("cooldown must be 204: %d", status)
	}
	status, body, raw = call("GET", "/session-analytics?lesson_id="+lesson.ID.String(), "")
	for _, k := range []string{"kpis", "attention_bins", "quiz_interventions", "chapters", "data"} {
		if body[k] == nil {
			t.Fatalf("analytics lacks %q: %d %s", k, status, raw)
		}
	}
	if status != 200 || !strings.Contains(string(body["kpis"]), `"quiz_correct":1`) {
		t.Fatalf("analytics: %d %s", status, raw)
	}
	if status, _, _ = call("GET", "/session-analytics?lesson_id="+lesson.ID.String()+"&user_id=nope", ""); status != 400 {
		t.Fatalf("bad user_id: %d", status)
	}
	// A stranger asking for the learner's analytics is refused; the course teacher is allowed.
	actor = uuid.New()
	if status, _, _ = call("GET", "/session-analytics?lesson_id="+lesson.ID.String()+"&user_id="+learner.ID.String(), ""); status == 200 {
		t.Fatalf("stranger must be refused: %d", status)
	}
	actor = teacher.ID
	if status, _, _ = call("GET", "/session-analytics?lesson_id="+lesson.ID.String()+"&user_id="+learner.ID.String(), ""); status != 200 {
		t.Fatalf("teacher: %d", status)
	}
}

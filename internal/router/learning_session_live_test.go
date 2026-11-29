package router

// Lane BE-TRACK (contract C1): route THẬT /learning-sessions trên Postgres THẬT, mô phỏng đúng navigator.sendBeacon —
// Content-Type text/plain, xác thực bằng cookie accessToken, Origin của web. Origin lạ + cookie bị SameOriginRequired chặn.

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
	"gorm.io/gorm"
	"study.com/v1/internal/config"
	"study.com/v1/internal/constants"
	"study.com/v1/internal/database"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
	"study.com/v1/internal/testutil/pgtest"
	"study.com/v1/internal/utils"
)

// learningRouteEnv: route THẬT trên schema Postgres tạm + miniredis; send mô phỏng sendBeacon (text/plain + cookie + Origin).
type learningRouteEnv struct {
	db     *gorm.DB
	lesson model.Lesson
	send   func(who, origin, path, body string) (int, string)
}

func newLearningRouteEnv(t *testing.T) *learningRouteEnv {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	cfg := &config.Config{JWTSecret: "learning-session-route-secret", JWTAccessExpiration: 15 * time.Minute,
		JWTRefreshExpiration: 7 * 24 * time.Hour, AllowedOrigins: testAllowedOrigin}

	tokens := map[string]string{}
	mkUser := func(name string) model.User {
		u := model.User{Email: name + "-" + uuid.NewString()[:6] + "@40study.test", PasswordHash: "x", UserName: name + uuid.NewString()[:6], IsActive: true}
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		if err := rdb.Set(context.Background(), constants.KeyUserVersion(u.ID.String()), 1, 0).Err(); err != nil {
			t.Fatal(err)
		}
		tok, _, err := utils.GenerateTokens(cfg, u.ID, uuid.New(), "STUDENT", nil, 1)
		if err != nil {
			t.Fatal(err)
		}
		tokens[name] = tok
		return u
	}
	teacher, student := mkUser("teacher"), mkUser("student")
	mkUser("stranger")
	course := model.Course{InstructorID: teacher.ID, Title: "Track", Slug: "track-" + uuid.NewString()[:8], Price: decimal.Zero, Status: model.CourseStatusPublished}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.Create(&course).Error)
	sec := model.Section{CourseID: course.ID, Title: "C1", DisplayOrder: 1}
	must(db.Create(&sec).Error)
	lesson := model.Lesson{SectionID: sec.ID, Title: "B1", DisplayOrder: 1}
	must(db.Create(&lesson).Error)
	must(db.Create(&model.Enrollment{UserID: student.ID, CourseID: course.ID, EnrolledAt: time.Now()}).Error)

	svc := service.NewLearningSessionService(repository.NewLearningSessionRepository(db), repository.NewLessonRepository(db),
		repository.NewEnrollmentRepository(db), repository.NewCourseRepository(db), nil, nil)
	app := fiber.New()
	SetupLearningSessionRoutes(app.Group("/api"), cfg, handler.NewLearningSessionHandler(svc, nil), nil, rdb)

	// beacon: text/plain + cookie + Origin hợp lệ (đúng thứ trình duyệt gửi qua navigator.sendBeacon).
	send := func(who, origin, path, body string) (int, string) {
		t.Helper()
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("Content-Type", "text/plain;charset=UTF-8")
		req.Header.Set("Origin", origin)
		req.AddCookie(&http.Cookie{Name: "accessToken", Value: tokens[who]})
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	return &learningRouteEnv{db: db, lesson: lesson, send: send}
}

func TestLearningSessionRoutes_BeaconFlow(t *testing.T) {
	env := newLearningRouteEnv(t)
	db, lesson, send := env.db, env.lesson, env.send
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	code, body := send("student", testAllowedOrigin, "/api/learning-sessions",
		`{"lesson_id":"`+lesson.ID.String()+`","client_started_at":"`+time.Now().UTC().Format(time.RFC3339)+`"}`)
	if code != fiber.StatusCreated {
		t.Fatalf("create: %d %s", code, body)
	}
	var created struct {
		Data struct {
			SessionID string `json:"session_id"`
		} `json:"data"`
	}
	must(json.Unmarshal([]byte(body), &created))
	base := "/api/learning-sessions/" + created.Data.SessionID
	events := `{"events":[{"type":"play","at_ms":0},{"type":"seek","at_ms":5000,"from_seconds":30,"to_seconds":10}]}`

	if code, body := send("student", testAllowedOrigin, base+"/events", events); code != fiber.StatusNoContent {
		t.Fatalf("beacon events: %d %s", code, body)
	}
	if code, _ := send("student", "https://evil.example", base+"/events", events); code != fiber.StatusForbidden {
		t.Fatalf("origin lạ + cookie phải 403, nhận %d", code)
	}
	if code, _ := send("stranger", testAllowedOrigin, base+"/events", events); code != fiber.StatusNotFound {
		t.Fatalf("phiên của người khác phải 404, nhận %d", code)
	}
	if code, body := send("student", testAllowedOrigin, base+"/events", `not json`); code != fiber.StatusBadRequest {
		t.Fatalf("body hỏng phải 400, nhận %d %s", code, body)
	}

	// end qua beacon, body rỗng; gọi lại trả cùng kết quả; sự kiện sau end -> 409 SESSION_ENDED.
	code, first := send("student", testAllowedOrigin, base+"/end", "")
	if code != fiber.StatusOK || !strings.Contains(first, `"source":"rule_based"`) || !strings.Contains(first, `"focus_score":null`) {
		t.Fatalf("end: %d %s", code, first)
	}
	if code, second := send("student", testAllowedOrigin, base+"/end", ""); code != fiber.StatusOK || second != first {
		t.Fatalf("end lần 2 phải trả y hệt: %d\n%s\n%s", code, first, second)
	}
	// Beacon tới sau end trong ân hạn 60 s (end bằng fetch keepalive có thể tới trước): 204; ngoài ân hạn: 409.
	if code, body := send("student", testAllowedOrigin, base+"/events", events); code != fiber.StatusNoContent {
		t.Fatalf("lô trong ân hạn sau end: %d %s", code, body)
	}
	must(db.Exec("UPDATE learning_sessions SET ended_at = ? WHERE id = ?", time.Now().Add(-2*time.Minute), created.Data.SessionID).Error)
	if code, body := send("student", testAllowedOrigin, base+"/events", events); code != fiber.StatusConflict || !strings.Contains(body, "SESSION_ENDED") {
		t.Fatalf("ngoài ân hạn: %d %s", code, body)
	}
	var count int64
	must(db.Model(&model.LearningSessionEvent{}).Count(&count).Error)
	if count != 4 {
		t.Fatalf("muốn 4 sự kiện (2 lô hợp lệ), có %d", count)
	}
}

func createBody(lessonID uuid.UUID) string {
	return `{"lesson_id":"` + lessonID.String() + `","client_started_at":"` + time.Now().UTC().Format(time.RFC3339) + `"}`
}

// Tạo phiên giới hạn 30 lần/phút mỗi user: lần 31 -> 429 {code: RATE_LIMITED}; user khác không bị ảnh hưởng.
func TestLearningSessionRoutes_CreateRateLimitedPerUser(t *testing.T) {
	env := newLearningRouteEnv(t)
	for i := 0; i < LearningSessionCreatePerMinute; i++ {
		if code, body := env.send("student", testAllowedOrigin, "/api/learning-sessions", createBody(env.lesson.ID)); code != fiber.StatusCreated {
			t.Fatalf("lần %d: %d %s", i+1, code, body)
		}
	}
	code, body := env.send("student", testAllowedOrigin, "/api/learning-sessions", createBody(env.lesson.ID))
	if code != fiber.StatusTooManyRequests || !strings.Contains(body, `"code":"RATE_LIMITED"`) || !strings.Contains(body, `"message"`) {
		t.Fatalf("lần %d phải 429 RATE_LIMITED: %d %s", LearningSessionCreatePerMinute+1, code, body)
	}
	// Người lạ chưa ghi danh: không bị hạn mức của học viên kia (vẫn tới service, nhận 403 LESSON_LOCKED).
	if code, _ := env.send("stranger", testAllowedOrigin, "/api/learning-sessions", createBody(env.lesson.ID)); code != fiber.StatusForbidden {
		t.Fatalf("hạn mức phải theo user, người khác nhận %d", code)
	}
}

// Lô sự kiện > 64 KB -> 413 PAYLOAD_TOO_LARGE trước khi chạm auth/handler (token sai vẫn 413, không phải 401).
func TestLearningSessionRoutes_EventsBodyLimit(t *testing.T) {
	env := newLearningRouteEnv(t)
	big := `{"events":[` + strings.Repeat(`{"type":"interaction","at_ms":1},`, LearningEventsMaxBodyBytes/30) + `{"type":"play","at_ms":2}]}`
	code, body := env.send("nobody", testAllowedOrigin, "/api/learning-sessions/"+uuid.NewString()+"/events", big)
	if code != fiber.StatusRequestEntityTooLarge || !strings.Contains(body, "PAYLOAD_TOO_LARGE") {
		t.Fatalf("muốn 413, nhận %d %s", code, body)
	}
}

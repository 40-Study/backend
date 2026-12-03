package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/service"
)

// Báo cáo giáo viên trả thêm "truncated" cạnh "data": true khi bị cắt ở giới hạn đọc, client cũ vẫn đọc "data".
func TestStudyHandler_ReportSignalsTruncation(t *testing.T) {
	cases := []struct {
		name      string
		learners  int
		wantRows  int
		truncated bool
	}{
		{"within limit", 3, 3, false},
		{"over limit", 1001, 1000, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mr := miniredis.RunT(t)
			rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
			t.Cleanup(func() { _ = rdb.Close() })
			sessionID := uuid.NewString()
			for i := 0; i < tc.learners; i++ {
				if err := rdb.HSet(context.Background(), fmt.Sprintf("study:live:%s:learners", sessionID), fmt.Sprintf("learner-%05d", i), "{}").Err(); err != nil {
					t.Fatalf("seed: %v", err)
				}
			}
			access := func(context.Context, service.StudyScope, uuid.UUID, bool, bool) (bool, error) { return true, nil }
			h := NewStudyAssistHandler(service.NewStudyAssistService(&config.Config{}, rdb), access, nil)
			app := fiber.New()
			app.Use(func(c *fiber.Ctx) error { c.Locals("user_id", uuid.New()); return c.Next() })
			app.Post("/report", h.Report)
			req := httptest.NewRequest("POST", "/report", strings.NewReader(`{"session_id":"`+sessionID+`"}`))
			req.Header.Set("Content-Type", "application/json")
			res, err := app.Test(req)
			if err != nil || res.StatusCode != 200 {
				t.Fatalf("report: %v %v", res, err)
			}
			var body struct {
				Data      []json.RawMessage `json:"data"`
				Truncated bool              `json:"truncated"`
			}
			if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if len(body.Data) != tc.wantRows || body.Truncated != tc.truncated {
				t.Fatalf("rows=%d truncated=%v, want rows=%d truncated=%v", len(body.Data), body.Truncated, tc.wantRows, tc.truncated)
			}
		})
	}
}

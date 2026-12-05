package handler

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
)

type fakeMyClasses struct {
	asked uuid.UUID
	rows  []dto.StudentMyClassDTO
}

func (f *fakeMyClasses) MyClasses(_ context.Context, userID uuid.UUID) ([]dto.StudentMyClassDTO, error) {
	f.asked = userID
	return f.rows, nil
}

func TestStudentMyClassesHandler_TraLopCuaNguoiGoiVaTuChoiKhach(t *testing.T) {
	uid := uuid.New()
	svc := &fakeMyClasses{rows: []dto.StudentMyClassDTO{{ClassID: uuid.New(), ClassName: "Lớp danh bạ", Status: "active"}}}
	h := NewStudentMyClassesHandler(svc)
	app := fiber.New()
	app.Get("/me/classes", func(c *fiber.Ctx) error {
		if c.Get("X-Test-User") != "" {
			c.Locals("user_id", uid)
		}
		return h.GetMyClasses(c)
	})

	guest := httptest.NewRequest("GET", "/me/classes", nil)
	if res, _ := app.Test(guest); res.StatusCode != 401 {
		t.Fatalf("khách: %d, muốn 401", res.StatusCode)
	}
	req := httptest.NewRequest("GET", "/me/classes", nil)
	req.Header.Set("X-Test-User", "1")
	res, err := app.Test(req)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("đăng nhập: %v %v", res, err)
	}
	var body struct {
		Data []struct {
			ClassName string  `json:"class_name"`
			CourseID  *string `json:"course_id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil || len(body.Data) != 1 || body.Data[0].ClassName != "Lớp danh bạ" || body.Data[0].CourseID != nil {
		t.Fatalf("body = %+v err=%v", body, err)
	}
	if svc.asked != uid {
		t.Fatalf("hỏi lớp của %s, muốn người gọi %s", svc.asked, uid)
	}
}

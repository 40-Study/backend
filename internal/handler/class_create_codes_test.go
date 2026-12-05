package handler

// GD1 B1c: POST /classes và POST /courses/:course_id/classes trả mã ổn định cho lỗi tạo lớp (web không so chuỗi tiếng Anh)
// và kiểm tên lớp 2–255 ký tự (400 ERR_VALIDATION, service không được gọi). Bỏ một nhánh trong classErrorBody hoặc bỏ
// validateCreateClass thì test ĐỎ.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
)

type b1cMissingCourseRepo struct {
	repository.CourseRepositoryInterface
}

func (b1cMissingCourseRepo) Exists(context.Context, uuid.UUID) (bool, error) { return false, nil }

// Khoá không tồn tại: 400 như trước, thêm mã COURSE_NOT_FOUND (lỗi lấy từ service thật).
func TestB1c_CreateClass_KhoaKhongTonTai(t *testing.T) {
	svc := service.NewClassService(nil, b1cMissingCourseRepo{}, nil, nil, nil)
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error { c.Locals("user_id", uuid.New()); return c.Next() })
	app.Post("/courses/:course_id/classes", NewClassHandler(svc, nil).CreateClassForCourse)
	req := httptest.NewRequest("POST", "/courses/"+uuid.NewString()+"/classes", strings.NewReader(`{"name":"Lớp 10A"}`))
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	_ = json.NewDecoder(res.Body).Decode(&body)
	if res.StatusCode != fiber.StatusBadRequest || body["code"] != "COURSE_NOT_FOUND" || body["error"] != "course not found" {
		t.Fatalf("status=%d body=%v, muốn 400 COURSE_NOT_FOUND", res.StatusCode, body)
	}
}

func postCreateClass(t *testing.T, svc *s4ClassSvc, path, body string) (int, map[string]any) {
	t.Helper()
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error { c.Locals("user_id", uuid.New()); return c.Next() })
	h := NewClassHandler(svc, nil)
	app.Post("/classes", h.CreateClass)
	app.Post("/courses/:course_id/classes", h.CreateClassForCourse)
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func TestB1c_CreateClass_MaLoiOnDinh(t *testing.T) {
	paths := []string{"/classes", "/courses/" + uuid.NewString() + "/classes"}
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{service.ErrNotTeacher, fiber.StatusForbidden, "NOT_TEACHER"},
		{service.ErrNotOrgMember, fiber.StatusForbidden, "NOT_ORG_MEMBER"},
		{service.ErrInvalidPrimaryTeacher, fiber.StatusBadRequest, "INVALID_PRIMARY_TEACHER"},
		{service.ErrPrimaryTeacherForbidden, fiber.StatusForbidden, "PRIMARY_TEACHER_FORBIDDEN"},
		{service.ErrOrgNotFound, fiber.StatusBadRequest, "ORG_NOT_FOUND"},
		{service.ErrPartnerFeeExpiredManage, fiber.StatusForbidden, "PLATFORM_FEE_EXPIRED"},
	} {
		for _, p := range paths {
			status, body := postCreateClass(t, &s4ClassSvc{err: fmt.Errorf("tạo lớp: %w", tc.err)}, p, `{"name":"Lớp 10A"}`)
			if status != tc.status || body["code"] != tc.code {
				t.Errorf("%s %v: status=%d code=%v, muốn %d %s", p, tc.err, status, body["code"], tc.status, tc.code)
			}
		}
	}
}

func TestB1c_CreateClass_KiemTenLop(t *testing.T) {
	for name, tc := range map[string]struct {
		body string
		ok   bool
	}{
		"rỗng":                {`{"name":""}`, false},
		"một ký tự":           {`{"name":"a"}`, false},
		"khoảng trắng bọc":    {`{"name":"  a  "}`, false},
		"256 ký tự":           {`{"name":"` + strings.Repeat("ạ", 256) + `"}`, false},
		"hai ký tự":           {`{"name":"ab"}`, true},
		"255 ký tự có dấu":    {`{"name":"` + strings.Repeat("ạ", 255) + `"}`, true},
		"max_students = 0":    {`{"name":"Lớp","max_students":0}`, false},
		"primary hợp lệ uuid": {`{"name":"Lớp","organization_id":"` + uuid.NewString() + `","primary_teacher_id":"` + uuid.NewString() + `"}`, true},
	} {
		for _, p := range []string{"/classes", "/courses/" + uuid.NewString() + "/classes"} {
			svc := &s4ClassSvc{}
			status, body := postCreateClass(t, svc, p, tc.body)
			if tc.ok {
				if status != fiber.StatusCreated {
					t.Errorf("%s %s: status=%d body=%v, muốn 201", name, p, status, body)
				}
				continue
			}
			if status != fiber.StatusBadRequest || body["code"] != "ERR_VALIDATION" {
				t.Errorf("%s %s: status=%d code=%v, muốn 400 ERR_VALIDATION", name, p, status, body["code"])
			}
			if svc.gotActor != uuid.Nil {
				t.Errorf("%s %s: service vẫn được gọi khi tên lớp sai", name, p)
			}
		}
	}
}

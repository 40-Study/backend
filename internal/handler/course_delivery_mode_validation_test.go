package handler

// delivery_mode của khoá: giá trị lạ bị chặn 400 ở cả tạo và sửa (validate oneof trên DTO, cùng chỗ với level); giá trị đúng và thiếu
// đi qua.

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

type stubCourseServiceForUpdate struct {
	service.CourseServiceInterface
	got   *dto.UpdateCourseDTO
	calls int
}

func (s *stubCourseServiceForUpdate) UpdateCourse(_ context.Context, id, _ uuid.UUID, _ bool, req dto.UpdateCourseDTO) (*dto.CourseResponseDTO, error) {
	s.got, s.calls = &req, s.calls+1
	return &dto.CourseResponseDTO{ID: id}, nil
}

func TestUpdateCourse_DeliveryModeEnum(t *testing.T) {
	svc := &stubCourseServiceForUpdate{}
	h := NewCourseHandler(svc, nil)
	app := fiber.New()
	app.Put("/courses/:id", func(c *fiber.Ctx) error { c.Locals("user_id", uuid.New()); return h.UpdateCourse(c) })
	put := func(body string) int {
		req := httptest.NewRequest("PUT", "/courses/"+uuid.NewString(), strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode
	}

	if status := put(`{"delivery_mode":"hybrid"}`); status != fiber.StatusBadRequest || svc.calls != 0 {
		t.Fatalf("delivery_mode lạ: status=%d calls=%d, muốn 400 và không gọi service", status, svc.calls)
	}
	for _, mode := range []string{"self_paced", "cohort"} {
		if status := put(`{"delivery_mode":"` + mode + `"}`); status != fiber.StatusOK || svc.got.DeliveryMode == nil || *svc.got.DeliveryMode != mode {
			t.Fatalf("delivery_mode=%s: status=%d got=%+v", mode, status, svc.got)
		}
	}
	if status := put(`{"title":"Không đổi hình thức"}`); status != fiber.StatusOK || svc.got.DeliveryMode != nil {
		t.Fatalf("thiếu delivery_mode: status=%d got=%+v, muốn 200 và nil (không ghi đè)", status, svc.got)
	}
}

func TestCreateCourseDTO_DeliveryModeEnum(t *testing.T) {
	base := dto.CreateCourseDTO{InstructorID: uuid.New(), Title: "Khoá thử"}
	for mode, wantOK := range map[string]bool{"": true, "self_paced": true, "cohort": true, "hybrid": false, "COHORT": false} {
		req := base
		req.DeliveryMode = mode
		if ok := len(utils.ValidateStruct(req)) == 0; ok != wantOK {
			t.Errorf("delivery_mode=%q: hợp lệ=%v, muốn %v", mode, ok, wantOK)
		}
	}
}

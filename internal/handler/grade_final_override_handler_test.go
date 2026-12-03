package handler

// PUT /classes/:classId/final-grades/:id: body đi qua BodyParser của Fiber phải giữ được phân biệt null (bỏ sửa tay) với
// vắng mặt (giữ nguyên) tới service; điểm chữ/GPA sai trả 400 FINAL_GRADE_OVERRIDE_INVALID.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/service"
)

type finalGradeStub struct {
	service.GradeServiceInterface
	got *dto.UpdateFinalGradeDTO
	err error
}

func (s finalGradeStub) UpdateFinalGrade(_ context.Context, _, _, _ uuid.UUID, req dto.UpdateFinalGradeDTO) (*dto.FinalGradeResponseDTO, error) {
	*s.got = req
	if s.err != nil {
		return nil, s.err
	}
	return &dto.FinalGradeResponseDTO{}, nil
}

func putFinalGrade(t *testing.T, stub finalGradeStub, body string) (int, map[string]any) {
	t.Helper()
	app := fiber.New()
	h := NewGradeHandler(stub)
	app.Put("/classes/:classId/final-grades/:id", func(c *fiber.Ctx) error {
		c.Locals("user_id", uuid.New())
		return h.UpdateFinalGrade(c)
	})
	req := httptest.NewRequest("PUT", "/classes/"+uuid.NewString()+"/final-grades/"+uuid.NewString(), bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&got)
	return resp.StatusCode, got
}

func TestUpdateFinalGrade_NullQuaFiberLaBoSuaTay(t *testing.T) {
	var got dto.UpdateFinalGradeDTO
	if status, _ := putFinalGrade(t, finalGradeStub{got: &got}, `{"letter_grade":null}`); status != fiber.StatusOK {
		t.Fatalf("HTTP %d, muốn 200", status)
	}
	if !got.LetterGradeCleared || got.GPACleared || got.LetterGrade != nil || got.GPA != nil {
		t.Fatalf("service nhận %+v, muốn chỉ bật LetterGradeCleared (gpa vắng mặt = giữ nguyên)", got)
	}
}

func TestUpdateFinalGrade_DiemSaiTra400CoMa(t *testing.T) {
	var got dto.UpdateFinalGradeDTO
	status, body := putFinalGrade(t, finalGradeStub{got: &got, err: service.ErrFinalGradeOverrideInvalid}, `{"gpa":5}`)
	if status != fiber.StatusBadRequest || body["code"] != service.FinalGradeOverrideInvalidCode {
		t.Fatalf("HTTP %d body %v, muốn 400 %s", status, body, service.FinalGradeOverrideInvalidCode)
	}
}

package handler

// Sổ điểm theo cột + khoá sau chốt: lỗi phải ra đúng HTTP status và trường "code" để client phân biệt (409
// GRADES_FINALIZED thay vì 400 chung chung), kể cả khi lô điểm bọc lỗi kèm số dòng. Body client cũ (chỉ title +
// grade_type) và body mới (chỉ column_id) đều qua validate.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

func TestBulkCreateGrades_GradebookErrorsCarryStatusAndCode(t *testing.T) {
	cases := []struct {
		err      error
		status   int
		wantCode string
	}{
		{fmt.Errorf("dòng 2: %w", service.ErrGradesFinalized), fiber.StatusConflict, service.GradesFinalizedCode},
		{fmt.Errorf("dòng 3: %w", service.ErrGradeAlreadyInColumn), fiber.StatusConflict, service.GradeAlreadyInColumnCode},
		{service.ErrGradeColumnNotFound, fiber.StatusBadRequest, service.GradeColumnNotFoundCode},
		{service.ErrGradeColumnAmbiguous, fiber.StatusBadRequest, service.GradeColumnAmbiguousCode},
		{service.ErrGradeColumnMaxBelowScores, fiber.StatusBadRequest, service.GradeColumnMaxBelowScoresCode},
		{service.ErrGradeColumnMaxChangeHasGrades, fiber.StatusConflict, service.GradeColumnHasGradesCode},
		{service.ErrGradeColumnDeleteHasGrades, fiber.StatusConflict, service.GradeColumnHasGradesCode},
		{service.ErrNoGradesToFinalize, fiber.StatusConflict, service.NoGradesToFinalizeCode},
		{service.ErrGradeColumnWeightOutOfRange, fiber.StatusBadRequest, service.GradeColumnWeightInvalidCode},
		{service.ErrFinalGradeOverrideInvalid, fiber.StatusBadRequest, service.FinalGradeOverrideInvalidCode},
	}
	body := `{"grades":[{"student_id":"` + uuid.NewString() + `","column_id":"` + uuid.NewString() + `","score":8}]}`
	for _, c := range cases {
		t.Run(c.wantCode, func(t *testing.T) {
			app := fiber.New()
			h := NewGradeHandler(stubGradeService{bulkErr: c.err})
			app.Post("/classes/:classId/grades/bulk", func(ctx *fiber.Ctx) error {
				ctx.Locals("user_id", uuid.New())
				return h.BulkCreateGrades(ctx)
			})
			req := httptest.NewRequest("POST", "/classes/"+uuid.NewString()+"/grades/bulk", bytes.NewBufferString(body))
			req.Header.Set("Content-Type", "application/json")
			resp, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			_ = json.NewDecoder(resp.Body).Decode(&got)
			if resp.StatusCode != c.status || got["code"] != c.wantCode {
				t.Errorf("HTTP %d code=%v, muốn %d %s", resp.StatusCode, got["code"], c.status, c.wantCode)
			}
		})
	}
}

func TestCreateGradeDTO_ColumnIDOrLegacyTitleTypeValidates(t *testing.T) {
	score := 8.0
	student := uuid.NewString()
	withColumn := dto.CreateGradeDTO{StudentID: student, ColumnID: uuid.NewString(), Score: &score}
	if errs := utils.ValidateStruct(withColumn); errs != nil {
		t.Fatalf("chỉ column_id (không title/grade_type/max_score) bị chặn: %v", errs)
	}
	legacy := dto.CreateGradeDTO{StudentID: student, GradeType: "midterm", Title: "Giữa kỳ", Score: &score, MaxScore: 10}
	if errs := utils.ValidateStruct(legacy); errs != nil {
		t.Fatalf("body client cũ (title + grade_type) bị chặn: %v", errs)
	}
	if errs := utils.ValidateStruct(dto.CreateGradeDTO{StudentID: student, Score: &score, MaxScore: 10}); errs == nil {
		t.Fatal("thiếu cả column_id lẫn title/grade_type mà vẫn qua validate")
	}
	if errs := utils.ValidateStruct(dto.CreateGradeDTO{StudentID: student, GradeType: "bogus", Title: "x", Score: &score, MaxScore: 10}); errs == nil {
		t.Fatal("grade_type sai mà vẫn qua validate")
	}
	if errs := utils.ValidateStruct(dto.CreateGradeDTO{StudentID: student, ColumnID: "not-a-uuid", Score: &score}); errs == nil {
		t.Fatal("column_id không phải uuid mà vẫn qua validate")
	}
	zero, neg := 0.0, -0.5
	for _, w := range []*float64{&zero, &neg} {
		if errs := utils.ValidateStruct(dto.UpdateGradeColumnDTO{Weight: w}); errs == nil {
			t.Fatalf("weight %v của cột lọt qua validate", *w)
		}
	}
	if errs := utils.ValidateStruct(dto.CreateGradeColumnDTO{Name: "x", GradeType: "quiz", Weight: -1}); errs == nil {
		t.Fatal("tạo cột weight âm lọt qua validate")
	}
}

package handler

// GET /submissions/:id serves both class-assignment and course-exercise submissions: the assignment
// route is registered first and hands ids it does not know to the exercise route at the same path.
// Coded service errors on submit come back with their status and code.

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/service"
)

type sharedRouteSubmissionSvc struct {
	service.SubmissionServiceInterface
	known     uuid.UUID
	hidden    uuid.UUID
	submitErr error
}

func (s sharedRouteSubmissionSvc) GetByID(_ context.Context, id, _ uuid.UUID, _ bool) (*model.Submission, error) {
	switch id {
	case s.known:
		return &model.Submission{BaseModel: model.BaseModel{ID: id}}, nil
	case s.hidden:
		return nil, service.ErrAssignmentNotFound
	}
	return nil, nil
}

func (s sharedRouteSubmissionSvc) Submit(context.Context, bool, dto.CreateSubmissionDTO) (*model.Submission, error) {
	return nil, s.submitErr
}

func TestGetSubmissionByID_UnknownAssignmentSubmissionFallsThroughToExerciseRoute(t *testing.T) {
	svc := sharedRouteSubmissionSvc{known: uuid.New(), hidden: uuid.New()}
	exerciseSub := uuid.New()
	h := NewSubmissionHandler(svc, nil)
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error { c.Locals("user_id", uuid.New()); return c.Next() })
	app.Get("/submissions/:id", h.GetByID)
	app.Get("/submissions/:submissionId", func(c *fiber.Ctx) error {
		if c.Params("submissionId") == exerciseSub.String() {
			return c.JSON(fiber.Map{"data": "exercise"})
		}
		return c.Status(404).JSON(fiber.Map{"message": "Submission not found"})
	})
	for _, c := range []struct {
		id     uuid.UUID
		status int
		body   string
	}{{svc.known, 200, svc.known.String()}, {exerciseSub, 200, `"exercise"`}, {svc.hidden, 404, "not found"}, {uuid.New(), 404, "not found"}} {
		resp, err := app.Test(httptest.NewRequest("GET", "/submissions/"+c.id.String(), nil))
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != c.status || !strings.Contains(string(body), c.body) {
			t.Errorf("GET %s: %d %s, want %d containing %s", c.id, resp.StatusCode, body, c.status, c.body)
		}
	}
}

func TestSubmit_CodedServiceErrorsKeepTheirStatusAndCode(t *testing.T) {
	for _, err := range []error{service.ErrAssignmentDeadlinePassed, service.ErrAssignmentJudgeBusy} {
		h := NewSubmissionHandler(sharedRouteSubmissionSvc{submitErr: err}, nil)
		app := fiber.New()
		app.Use(func(c *fiber.Ctx) error { c.Locals("user_id", uuid.New()); return c.Next() })
		app.Post("/submissions", h.Submit)
		req := httptest.NewRequest("POST", "/submissions", strings.NewReader(`{"assignment_id":"`+uuid.NewString()+`","language":"python","code":"print(1)"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, _ := app.Test(req)
		var body struct{ Code, Message string }
		_ = json.NewDecoder(resp.Body).Decode(&body)
		want := err.(*service.ContestError)
		if resp.StatusCode != want.Status || body.Code != want.Code || body.Message == "" {
			t.Errorf("%s: %d %+v", want.Code, resp.StatusCode, body)
		}
	}
}

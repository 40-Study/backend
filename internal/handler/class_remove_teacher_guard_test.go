package handler

import (
	"context"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/service"
)

type removeTeacherGuardStub struct {
	service.ClassServiceInterface
	err error
}

func (s removeTeacherGuardStub) RemoveTeacherFromClass(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, bool) error {
	return s.err
}

// Discord #5: chặn tự gỡ / gỡ người tạo lớp trả 409 kèm code. Bỏ respondIfKnownError khỏi handler -> nhận 400, ĐỎ.
func TestRemoveTeacherFromClass_ChanGo_409CoCode(t *testing.T) {
	for code, err := range map[string]error{
		"CLASS_TEACHER_CANNOT_REMOVE_SELF": service.ErrClassTeacherCannotRemoveSelf,
		"CLASS_OWNER_CANNOT_BE_REMOVED":    service.ErrClassOwnerCannotBeRemoved,
	} {
		user := uuid.New()
		app := fiber.New()
		app.Use(func(c *fiber.Ctx) error { c.Locals("user_id", user); return c.Next() })
		app.Delete("/classes/:id/teachers/:teacherId", NewClassHandler(removeTeacherGuardStub{err: err}, nil).RemoveTeacherFromClass)

		status, out := doWishlist(t, app, "DELETE", "/classes/"+uuid.NewString()+"/teachers/"+uuid.NewString(), "")
		if status != fiber.StatusConflict || out["code"] != code {
			t.Errorf("%s: got %d %v, muon 409", code, status, out)
		}
	}
}

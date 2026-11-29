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

// Discord #5 (contract mobile): tự gỡ mình khỏi lớp cá nhân trả 403 code PERSONAL_CLASS_SELF_REMOVAL kèm câu tiếng
// Việt. Bỏ respondIfKnownError khỏi handler -> nhận 400, ĐỎ.
func TestRemoveTeacherFromClass_TuGoLopCaNhan_403CoCode(t *testing.T) {
	user := uuid.New()
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error { c.Locals("user_id", user); return c.Next() })
	app.Delete("/classes/:id/teachers/:teacherId",
		NewClassHandler(removeTeacherGuardStub{err: service.ErrPersonalClassSelfRemoval}, nil).RemoveTeacherFromClass)

	status, out := doWishlist(t, app, "DELETE", "/classes/"+uuid.NewString()+"/teachers/"+user.String(), "")
	if status != fiber.StatusForbidden || out["code"] != "PERSONAL_CLASS_SELF_REMOVAL" ||
		out["message"] != "Bạn không thể tự gỡ mình khỏi lớp cá nhân." {
		t.Errorf("got %d %v, muon 403 PERSONAL_CLASS_SELF_REMOVAL", status, out)
	}
}

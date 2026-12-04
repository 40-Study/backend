package handler

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/service"
)

// GD0: khoá vai ORG_OWNER trả 403 kèm mã ORG_OWNER_ROLE_LOCKED (web dịch theo mã), không rơi vào nhánh 400 chung.
func TestRespondRoleError_OrgOwnerRoleLocked(t *testing.T) {
	for _, err := range []error{service.ErrOrgOwnerRoleLocked, fmt.Errorf("wrap: %w", service.ErrOrgOwnerRoleLocked)} {
		app := fiber.New()
		app.Get("/", func(c *fiber.Ctx) error {
			return respondRoleError(c, err, fiber.StatusBadRequest, "Failed to update role")
		})
		resp, e := app.Test(httptest.NewRequest("GET", "/", nil))
		if e != nil {
			t.Fatal(e)
		}
		raw, _ := io.ReadAll(resp.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		if resp.StatusCode != fiber.StatusForbidden || body["code"] != "ORG_OWNER_ROLE_LOCKED" {
			t.Errorf("status=%d body=%s, muốn 403 ORG_OWNER_ROLE_LOCKED", resp.StatusCode, raw)
		}
	}
}

package handler

// Danh sách ví/rút tiền và voucher người dùng: limit quá trần 100 bị KẸP về 100 (không reset về 20) và handler trả
// lại đúng giá trị đã kẹp để client phân trang theo số dòng thật.

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/service"
)

func TestParsePagination_KepLimitQuaTran(t *testing.T) {
	cases := []struct {
		query               string
		wantPage, wantLimit int
	}{
		{"?page=2&limit=500", 2, 100}, // trước đây: 20
		{"", 1, 20},
		{"?page=-3&limit=0", 1, 20},
		{"?limit=50", 1, 50},
	}
	for _, c := range cases {
		app := fiber.New()
		var page, limit int
		app.Get("/", func(ctx *fiber.Ctx) error {
			page, limit = parsePagination(ctx)
			return nil
		})
		if _, err := app.Test(httptest.NewRequest("GET", "/"+c.query, nil)); err != nil {
			t.Fatal(err)
		}
		if page != c.wantPage || limit != c.wantLimit {
			t.Errorf("%q: page=%d limit=%d, muốn %d/%d", c.query, page, limit, c.wantPage, c.wantLimit)
		}
	}
}

type voucherListStub struct {
	service.VoucherServiceInterface
	gotLimit, gotOffset int
}

func (s *voucherListStub) GetUserSavedVouchers(_ context.Context, _ uuid.UUID, limit, offset int) ([]*dto.UserVoucherView, int64, error) {
	s.gotLimit, s.gotOffset = limit, offset
	return nil, 0, nil
}

func (s *voucherListStub) GetPublicVouchers(_ context.Context, limit, offset int) ([]*model.Voucher, int64, error) {
	s.gotLimit, s.gotOffset = limit, offset
	return nil, 0, nil
}

func TestVoucherUserLists_EchoLimitDaKep(t *testing.T) {
	stub := &voucherListStub{}
	h := NewVoucherHandler(stub)
	app := fiber.New()
	app.Get("/vouchers/public", h.GetPublicVouchers)
	app.Get("/vouchers/me", func(c *fiber.Ctx) error {
		c.Locals("user_id", uuid.New())
		return h.GetUserSavedVouchers(c)
	})
	for _, path := range []string{"/vouchers/public", "/vouchers/me"} {
		for _, c := range []struct {
			query                 string
			wantLimit, wantOffset int
		}{
			{"?limit=500&offset=40", 100, 40},
			{"?limit=0&offset=-5", 20, 0},
			{"?limit=30", 30, 0},
		} {
			status, body := call(t, app, "GET", path+c.query)
			if status != fiber.StatusOK {
				t.Fatalf("%s%s: status=%d", path, c.query, status)
			}
			if body["limit"] != float64(c.wantLimit) || body["offset"] != float64(c.wantOffset) {
				t.Errorf("%s%s: trả limit/offset=%v/%v, muốn %d/%d", path, c.query, body["limit"], body["offset"], c.wantLimit, c.wantOffset)
			}
			if stub.gotLimit != c.wantLimit || stub.gotOffset != c.wantOffset {
				t.Errorf("%s%s: service nhận %d/%d, muốn %d/%d", path, c.query, stub.gotLimit, stub.gotOffset, c.wantLimit, c.wantOffset)
			}
		}
	}
}

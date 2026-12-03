package service

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/repository"
)

// Discord bug-report: lỗi voucher khi tạo đơn chỉ có ERR_CREATE_ORDER; nay mỗi nguyên nhân có mã riêng, câu vẫn là
// "invalid coupon" và errors.Is(ErrCouponInvalid) vẫn đúng (web dịch theo câu, handler phụ huynh so ErrCouponInvalid).
func TestCouponRejection_MaTheoNguyenNhan(t *testing.T) {
	for cause, code := range map[error]string{
		ErrVoucherNotFoundByCode:                   "ERR_VOUCHER_NOT_FOUND",
		repository.ErrVoucherNotFound:              "ERR_VOUCHER_NOT_FOUND",
		ErrVoucherInactive:                         "ERR_VOUCHER_INACTIVE",
		ErrVoucherNotStarted:                       "ERR_VOUCHER_NOT_STARTED",
		ErrVoucherExpired:                          "ERR_VOUCHER_EXPIRED",
		ErrVoucherMinPurchase:                      "ERR_VOUCHER_MIN_PURCHASE",
		ErrVoucherPaymentNotAllow:                  "ERR_VOUCHER_PAYMENT_METHOD",
		ErrVoucherUsageLimitExceeded:               "ERR_VOUCHER_USAGE_LIMIT",
		ErrVoucherPerUserLimitExceeded:             "ERR_VOUCHER_USER_LIMIT",
		ErrVoucherNotMoneyUnit:                     "ERR_VOUCHER_NOT_MONEY_UNIT",
		ErrVoucherNotApplicable:                    "ERR_VOUCHER_NOT_APPLICABLE",
		fmt.Errorf("db down: %w", errors.New("x")): "ERR_COUPON_INVALID",
	} {
		r := newCouponRejection(cause)
		if r.Code != code || r.Error() != "invalid coupon" || !errors.Is(r, ErrCouponInvalid) {
			t.Fatalf("cause %v: code=%q msg=%q is=%v, muốn %q", cause, r.Code, r.Error(), errors.Is(r, ErrCouponInvalid), code)
		}
	}
}

// Tặng xu: lỗi đầu vào có mã riêng, câu giữ nguyên.
func TestSendGift_LoiCoMa(t *testing.T) {
	s := &CoinService{}
	me := uuid.New()
	for _, c := range []struct {
		req  dto.SendCoinGiftRequest
		code string
	}{{dto.SendCoinGiftRequest{ReceiverID: me, Amount: 10}, "ERR_GIFT_SELF"}, {dto.SendCoinGiftRequest{ReceiverID: uuid.New(), Amount: 0}, "ERR_GIFT_INVALID_AMOUNT"}} {
		_, err := s.SendGift(context.Background(), me, c.req)
		var known *apperr.KnownError
		if !errors.As(err, &known) || known.Code != c.code || known.Status != 400 {
			t.Fatalf("err=%v, muốn 400 %s", err, c.code)
		}
	}
}

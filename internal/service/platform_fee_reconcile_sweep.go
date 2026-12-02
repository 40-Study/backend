package service

// Job đối chiếu ngân hàng của hoá đơn phí sàn (mỗi 5 phút).

import (
	"context"
	"errors"
	"log"
	"time"

	"study.com/v1/internal/model"
)

// PlatformFeeSweepResult — số liệu một lượt đối chiếu hoá đơn phí sàn.
type PlatformFeeSweepResult struct {
	Checked, Paid, Expired, Errors, BankErrors int
	BankDown                                   bool
}

// ReconcilePendingInvoices — job nền: huỷ hoá đơn chờ đã quá hạn trả, rồi đối chiếu với ngân hàng mọi hoá đơn chờ còn
// hạn (để hoá đơn đã chuyển khoản được ghi nhận và mở khoá dù đối tác đã đóng trang) cùng hoá đơn vừa bị huỷ (để tiền
// tới theo mã cũ vào hàng đối soát). Xoay vòng theo last_checked_at nên không hoá đơn nào bị bỏ đói.
func (s *PlatformFeeService) ReconcilePendingInvoices(ctx context.Context, now time.Time) PlatformFeeSweepResult {
	var res PlatformFeeSweepResult
	if n, err := s.repo.ExpireOverdueInvoices(ctx, now.Add(-platformFeeInvoiceGrace)); err != nil {
		res.Errors++
		log.Printf("[PLATFORM-FEE-SWEEP] huỷ hoá đơn quá hạn lỗi: %v", err)
	} else {
		res.Expired = int(n)
	}
	if s.bank == nil {
		return res
	}
	invoices, err := s.repo.ListSweepInvoices(ctx, now.Add(-platformFeeInvoiceGrace), now.Add(-platformFeeReviewWindow), platformFeeSweepMaxLookups)
	if err != nil {
		res.Errors++
		log.Printf("[PLATFORM-FEE-SWEEP] liệt kê hoá đơn cần đối chiếu lỗi: %v", err)
		return res
	}
	consecutive := 0
	for i := range invoices {
		if ctx.Err() != nil {
			return res
		}
		out, err := s.verifyInvoice(ctx, &invoices[i])
		res.Checked++
		if err := s.repo.MarkInvoiceChecked(ctx, invoices[i].ID, now); err != nil {
			log.Printf("[PLATFORM-FEE-SWEEP] ghi lần kiểm hoá đơn %s lỗi: %v", invoices[i].ID, err)
		}
		switch {
		case errors.Is(err, ErrPlatformFeeBankUnavailable):
			res.Errors++
			res.BankErrors++
			consecutive++
			if consecutive >= platformFeeSweepMaxBankErrors {
				res.BankDown = true
				return res
			}
			continue
		case err != nil:
			res.Errors++
		case out != nil && out.Status == model.PlatformInvoicePaid:
			res.Paid++
		}
		consecutive = 0
	}
	return res
}

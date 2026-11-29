package service

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
)

func requireBadRequest(t *testing.T, name string, err error) {
	t.Helper()
	var known *apperr.KnownError
	if !errors.As(err, &known) || known.Status != http.StatusBadRequest {
		t.Errorf("%s: err=%v, muon apperr.BadRequest (400)", name, err)
	}
}

// MEDIUM-3 (review 261129): lỗi input của admin ở GetAllVouchers phải là 400 (voucherActionFailed giữ status của
// KnownError), không phải lỗi thường thành 500 ERR_INTERNAL. Đổi lại errors.New -> ĐỎ.
func TestGetAllVouchers_StartSauEnd_La400(t *testing.T) {
	start, end := time.Now(), time.Now().Add(-time.Hour)
	_, _, err := NewVoucherService(nil, nil).GetAllVouchers(context.Background(), &dto.GetVouchersRequest{StartTime: &start, EndTime: &end})
	requireBadRequest(t, "startTime > endTime", err)
}

// MEDIUM-3 (Postgres thật): lỗi input của GenerateSessions là KnownError 400. Đổi lại errors.New -> ĐỎ.
func TestGenerateSessions_LoiInput_La400(t *testing.T) {
	e := newS4ClassEnv(t)
	svc := newS5ScheduleSvc(e)
	ctx := context.Background()
	for name, req := range map[string]dto.GenerateSessionsDTO{
		"start_date sai":       {StartDate: "03/03/2031", EndDate: "2031-03-17"},
		"end_date sai":         {StartDate: "2031-03-03", EndDate: "17/03/2031"},
		"lop chua co lich lap": {StartDate: "2031-03-03", EndDate: "2031-03-17"},
	} {
		_, _, err := svc.GenerateSessions(ctx, e.class.ID, e.owner.ID, false, req)
		requireBadRequest(t, name, err)
	}
}

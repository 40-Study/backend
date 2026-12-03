package handler_test

// GET /wallet/teacher/transactions: query type/status are mapped to the repository filter, and an
// unknown status is rejected before reaching the service.

import (
	"context"
	"reflect"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
)

type teacherTxSvc struct {
	service.WalletServiceInterface
	got   *repository.TeacherTransactionFilter
	calls int
}

func (s *teacherTxSvc) GetTeacherTransactions(_ context.Context, _ uuid.UUID, f repository.TeacherTransactionFilter, page, limit int) (*dto.TeacherTransactionListResponse, error) {
	s.calls++
	s.got = &f
	return &dto.TeacherTransactionListResponse{Transactions: []dto.TeacherTransaction{}, Page: page, Limit: limit}, nil
}

func TestTeacherTransactions_QueryToFilter(t *testing.T) {
	for _, tc := range []struct {
		query string
		code  int
		want  *repository.TeacherTransactionFilter
	}{
		{"", 200, &repository.TeacherTransactionFilter{}},
		{"?type=income", 200, &repository.TeacherTransactionFilter{EntryType: repository.TeacherEntrySale, OrderStatuses: []string{"completed"}}},
		{"?type=income&status=refunded", 200, &repository.TeacherTransactionFilter{EntryType: repository.TeacherEntrySale, OrderStatuses: []string{"refunded"}}},
		{"?type=refund", 200, &repository.TeacherTransactionFilter{EntryType: repository.TeacherEntryRefund}},
		{"?type=whatever", 200, &repository.TeacherTransactionFilter{}},
		{"?status=pending", 200, &repository.TeacherTransactionFilter{OrderStatuses: []string{"pending"}}},
		{"?status=refunded&type=refund", 200, &repository.TeacherTransactionFilter{OrderStatuses: []string{"refunded"}, EntryType: repository.TeacherEntryRefund}},
		{"?status=paid", 400, nil},
	} {
		t.Run(tc.query, func(t *testing.T) {
			svc := &teacherTxSvc{}
			app := fiber.New()
			app.Use(qa7AsUser(uuid.New()))
			app.Get("/tx", handler.NewWalletHandler(svc).GetTeacherTransactions)
			code, out, raw := qa7Do(t, app, "GET", "/tx"+tc.query, "")
			if code != tc.code {
				t.Fatalf("status=%d body=%s, want %d", code, raw, tc.code)
			}
			if tc.want == nil {
				if svc.calls != 0 || out["code"] != "ERR_INVALID_STATUS" {
					t.Fatalf("invalid status must be rejected before the service: calls=%d body=%s", svc.calls, raw)
				}
				return
			}
			if !reflect.DeepEqual(svc.got, tc.want) {
				t.Fatalf("filter=%+v, want %+v", svc.got, tc.want)
			}
		})
	}
}

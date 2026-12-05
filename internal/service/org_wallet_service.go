package service

// org_wallet_service.go (ORG-3.1, ORG-3.2): đọc ví doanh thu của tổ chức. Quyền kiểm ở router (RequireOrgAnyPermission
// trên :organization_id); service chỉ đọc theo orgID trên URL. Ghi sổ nằm ở repository.OrgWalletRepository, gọi từ đường
// hoàn tất đơn và hoàn tiền (cùng transaction với đơn).

import (
	"context"
	"math"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/repository"
)

type OrgWalletService struct {
	repo *repository.OrgWalletRepository
}

func NewOrgWalletService(repo *repository.OrgWalletRepository) *OrgWalletService {
	return &OrgWalletService{repo: repo}
}

func (s *OrgWalletService) GetWallet(ctx context.Context, orgID uuid.UUID) (*dto.OrgWalletResponse, error) {
	sum, err := s.repo.GetSummary(ctx, orgID)
	if err != nil {
		return nil, err
	}
	return &dto.OrgWalletResponse{
		OrganizationID: orgID, Balance: sum.Balance, TotalSales: sum.TotalSales,
		TotalRefunded: sum.TotalRefunded, EntryCount: sum.EntryCount, Currency: "VND",
	}, nil
}

func (s *OrgWalletService) ListTransactions(ctx context.Context, orgID uuid.UUID, page, limit int) (*dto.OrgWalletTransactionListResponse, error) {
	rows, total, err := s.repo.ListTransactions(ctx, orgID, page, limit)
	if err != nil {
		return nil, err
	}
	txs := make([]dto.OrgWalletTransaction, 0, len(rows))
	for _, r := range rows {
		txs = append(txs, dto.OrgWalletTransaction{
			ID: r.ID, EntryType: r.Type, OrderID: r.OrderID, OrderItemID: r.OrderItemID, OrderNumber: r.OrderNumber,
			CourseID: r.CourseID, CourseName: r.CourseName, GrossAmount: r.GrossAmount, PlatformFee: r.PlatformFee,
			Amount: r.Amount, Currency: r.Currency, OccurredAt: r.OccurredAt,
		})
	}
	return &dto.OrgWalletTransactionListResponse{
		Transactions: txs, TotalCount: total, Page: page, Limit: limit,
		TotalPages: int(math.Ceil(float64(total) / float64(limit))),
	}, nil
}

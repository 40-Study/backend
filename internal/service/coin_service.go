package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"strings"
	"study.com/v1/internal/apperr"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// ErrCoinBankUnavailable (QA4-S7): dịch vụ tra cứu ngân hàng không trả lời (hoặc chưa cấu hình) nên chưa
// xác minh được giao dịch nạp xu. Handler trả 503 ERR_PAYMENT_PROVIDER_UNAVAILABLE (cùng mã đơn hàng dùng);
// lỗi gốc chỉ ghi log, không bao giờ trả về người dùng.
// coinLookupMaxAge — cửa sổ tra một lượt mua xu lùi tối đa chừng này. Lượt PENDING được dùng lại (CreateOrResume) giữ
// created_at cũ và mã nạp xu không hết hạn, nên cửa sổ có thể lùi hàng tháng; MB từ chối khoảng quá dài (tối đa 3
// tháng). Khách chuyển khoản thật luôn gần lúc mở lại hộp, nên 90 ngày là đủ.
const coinLookupMaxAge = 90 * 24 * time.Hour

// coinLookupFrom — đầu cửa sổ tra (ngày giờ VN): ngày tạo lượt mua, nhưng không cũ hơn coinLookupMaxAge.
func coinLookupFrom(createdAt, now time.Time) time.Time {
	from := createdAt.Add(-time.Minute)
	if oldest := now.Add(-coinLookupMaxAge); from.Before(oldest) {
		from = oldest
	}
	return startOfBankDay(from)
}

// errCoinPurchaseAlreadyProcessed — lượt mua đã rời PENDING (request/job khác vừa xử lý) khi tới bước ghi.
var errCoinPurchaseAlreadyProcessed = errors.New("purchase already processed")

var ErrCoinBankUnavailable = errors.New("Hệ thống đối chiếu ngân hàng đang tạm gián đoạn nên chưa xác minh được giao dịch nạp xu. Vui lòng thử lại sau ít phút.")

type CoinServiceInterface interface {
	// Wallet
	GetWallet(ctx context.Context, userID uuid.UUID) (*dto.CoinWalletResponse, error)
	GetTransactions(ctx context.Context, userID uuid.UUID, txType string, page, pageSize int) (*dto.CoinTransactionListResponse, error)

	// Packages
	ListPackages(ctx context.Context) ([]dto.CoinPackageResponse, error)
	GetPackage(ctx context.Context, id uuid.UUID) (*dto.CoinPackageResponse, error)

	// Purchases
	CreatePurchase(ctx context.Context, userID uuid.UUID, req dto.CreateCoinPurchaseRequest) (*dto.CoinPurchaseResponse, error)
	VerifyPurchase(ctx context.Context, userID, purchaseID uuid.UUID) (*dto.CoinPurchaseResponse, error)
	ListPurchases(ctx context.Context, userID uuid.UUID, page, pageSize int) (*dto.CoinPurchaseListResponse, error)
	GetPurchase(ctx context.Context, userID, purchaseID uuid.UUID) (*dto.CoinPurchaseResponse, error)

	// Gift
	SendGift(ctx context.Context, senderID uuid.UUID, req dto.SendCoinGiftRequest) (*dto.CoinGiftResponse, error)

	// Admin
	CreatePackage(ctx context.Context, req dto.CreateCoinPackageRequest) (*dto.CoinPackageResponse, error)
	UpdatePackage(ctx context.Context, id uuid.UUID, req dto.UpdateCoinPackageRequest) (*dto.CoinPackageResponse, error)
	DeletePackage(ctx context.Context, id uuid.UUID) error
	AdminAdjust(ctx context.Context, actorID uuid.UUID, req dto.AdminAdjustCoinRequest) (*dto.CoinWalletResponse, error)
}

type CoinService struct {
	walletRepo   *repository.CoinWalletRepository
	txRepo       *repository.CoinTransactionRepository
	packageRepo  *repository.CoinPackageRepository
	purchaseRepo *repository.CoinPurchaseRepository
	// transactionService xác minh giao dịch chuyển khoản thật qua gRPC (dùng chung
	// cơ chế với đơn hàng khoá học, xem payment_service.go CheckAndProcessPayment).
	// C4: VerifyPurchase chỉ cộng xu khi có giao dịch NGÂN HÀNG THẬT khớp mã + số tiền,
	// không tin tưởng user tự bấm "verify". nil nếu gRPC service không khởi tạo được.
	transactionService TransactionServiceInterface
	// completionNotifier: socket payment_status + thông báo in-app khi lượt mua xu hoàn tất. nil = tắt.
	completionNotifier *PaymentCompletionNotifier
	// sweepRejections: lượt mua job nền tạm để yên sau lỗi không do ngân hàng (coin_purchase_reconcile_sweep.go).
	sweepRejections coinSweepRejections
}

// SetCompletionNotifier nối kênh báo thanh toán hoàn tất (gọi 1 lần lúc khởi tạo, app/services.go).
func (s *CoinService) SetCompletionNotifier(n *PaymentCompletionNotifier) { s.completionNotifier = n }

func NewCoinService(
	walletRepo *repository.CoinWalletRepository,
	txRepo *repository.CoinTransactionRepository,
	packageRepo *repository.CoinPackageRepository,
	purchaseRepo *repository.CoinPurchaseRepository,
	transactionService TransactionServiceInterface,
) *CoinService {
	return &CoinService{
		walletRepo:         walletRepo,
		txRepo:             txRepo,
		transactionService: transactionService,
		packageRepo:        packageRepo,
		purchaseRepo:       purchaseRepo,
	}
}

// ============================================================================
// WALLET
// ============================================================================

func (s *CoinService) GetWallet(ctx context.Context, userID uuid.UUID) (*dto.CoinWalletResponse, error) {
	wallet, err := s.walletRepo.GetOrCreate(ctx, userID)
	if err != nil {
		return nil, err
	}

	return &dto.CoinWalletResponse{
		ID:          wallet.ID,
		UserID:      wallet.UserID,
		Balance:     wallet.Balance,
		TotalEarned: wallet.TotalEarned,
		TotalSpent:  wallet.TotalSpent,
		CreatedAt:   wallet.CreatedAt,
		UpdatedAt:   wallet.UpdatedAt,
	}, nil
}

func (s *CoinService) GetTransactions(ctx context.Context, userID uuid.UUID, txType string, page, pageSize int) (*dto.CoinTransactionListResponse, error) {
	transactions, total, err := s.txRepo.ListByUserID(ctx, userID, txType, page, pageSize)
	if err != nil {
		return nil, err
	}

	responses := make([]dto.CoinTransactionResponse, len(transactions))
	for i, t := range transactions {
		responses[i] = dto.CoinTransactionResponse{
			ID:            t.ID,
			Type:          string(t.Type),
			Amount:        t.Amount,
			BalanceAfter:  t.BalanceAfter,
			ReferenceType: t.ReferenceType,
			ReferenceID:   t.ReferenceID,
			Description:   t.Description,
			CreatedAt:     t.CreatedAt,
		}
	}

	return &dto.CoinTransactionListResponse{
		Transactions: responses,
		TotalCount:   total,
		Page:         page,
		Limit:        pageSize,
	}, nil
}

// ============================================================================
// PACKAGES
// ============================================================================

func (s *CoinService) ListPackages(ctx context.Context) ([]dto.CoinPackageResponse, error) {
	packages, err := s.packageRepo.ListActive(ctx)
	if err != nil {
		return nil, err
	}

	responses := make([]dto.CoinPackageResponse, len(packages))
	for i, p := range packages {
		responses[i] = toCoinPackageResponse(p)
	}
	return responses, nil
}

func (s *CoinService) GetPackage(ctx context.Context, id uuid.UUID) (*dto.CoinPackageResponse, error) {
	pkg, err := s.packageRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if pkg == nil {
		return nil, errors.New("package not found")
	}

	resp := toCoinPackageResponse(*pkg)
	return &resp, nil
}

// ============================================================================
// PURCHASES
// ============================================================================

func (s *CoinService) CreatePurchase(ctx context.Context, userID uuid.UUID, req dto.CreateCoinPurchaseRequest) (*dto.CoinPurchaseResponse, error) {
	pkg, err := s.packageRepo.GetByID(ctx, req.PackageID)
	if err != nil {
		return nil, err
	}
	if pkg == nil {
		return nil, errors.New("package not found")
	}
	if !pkg.IsActive {
		return nil, errors.New("package is not available")
	}

	if req.PaymentMethod != "bank_transfer" {
		return nil, errors.New("Chỉ hỗ trợ chuyển khoản ngân hàng khi mua xu")
	}
	if pkg.Currency != "VND" || !pkg.Price.GreaterThan(decimal.Zero) || pkg.CoinAmount <= 0 || pkg.BonusAmount < 0 {
		return nil, errors.New("Gói xu chưa có thông tin thanh toán hợp lệ")
	}
	paymentMethod := req.PaymentMethod
	// C4: sinh mã thanh toán để user ghi vào nội dung chuyển khoản; VerifyPurchase
	// sẽ đối chiếu mã này với giao dịch ngân hàng thật (không tự cộng xu vô điều kiện).
	paymentCode := generateCoinPaymentCode()
	purchase := &model.CoinPurchase{
		UserID:           userID,
		PackageID:        &req.PackageID,
		CoinAmount:       pkg.CoinAmount,
		BonusAmount:      pkg.BonusAmount,
		Price:            pkg.Price,
		Currency:         pkg.Currency,
		Status:           model.CoinPurchasePending,
		PaymentMethod:    &paymentMethod,
		PaymentReference: &paymentCode,
	}

	if err := s.purchaseRepo.CreateOrResume(ctx, purchase); err != nil {
		return nil, err
	}

	return toCoinPurchaseResponse(purchase), nil
}

// VerifyPurchase kiểm tra giao dịch ngân hàng thật qua gRPC transaction service
// (cùng cơ chế order dùng để xác nhận thanh toán, xem payment_service.go
// CheckAndProcessPayment) rồi mới cộng xu — KHÔNG tin tưởng lời gọi của user.
//
// C4(c): trước khi sửa, hàm này cộng xu ngay khi user tự gọi API, không xác minh
// thanh toán gì cả → bất kỳ user nào cũng tự cộng xu miễn phí không giới hạn.
func (s *CoinService) VerifyPurchase(ctx context.Context, userID, purchaseID uuid.UUID) (*dto.CoinPurchaseResponse, error) {
	purchase, err := s.purchaseRepo.GetByID(ctx, purchaseID)
	if err != nil {
		return nil, err
	}
	if purchase == nil {
		return nil, errors.New("purchase not found")
	}
	if purchase.UserID != userID {
		return nil, errors.New("purchase does not belong to you")
	}
	if purchase.Status == model.CoinPurchaseCompleted {
		// Idempotent: gọi verify nhiều lần sau khi đã xác nhận không cộng xu thêm lần nữa.
		return toCoinPurchaseResponse(purchase), nil
	}
	if purchase.Status != model.CoinPurchasePending {
		return nil, errors.New("purchase is not pending")
	}
	return s.verifyPendingPurchase(ctx, purchase)
}

// verifyPendingPurchase — phần đối chiếu ngân hàng + cộng xu của VerifyPurchase, dùng chung cho job nền
// (ReconcilePendingPurchases). Caller đã kiểm quyền và purchase đang PENDING.
func (s *CoinService) verifyPendingPurchase(ctx context.Context, purchase *model.CoinPurchase) (*dto.CoinPurchaseResponse, error) {
	purchaseID, userID := purchase.ID, purchase.UserID
	if s.transactionService == nil {
		log.Printf("[Coin] verify %s: chưa cấu hình dịch vụ tra cứu ngân hàng", purchaseID)
		return nil, ErrCoinBankUnavailable
	}
	if purchase.PaymentReference == nil || *purchase.PaymentReference == "" {
		return nil, errors.New("purchase has no payment code")
	}

	// Theo NGÀY giờ VN như cửa sổ của đơn hàng (bankLookupWindow): MB lọc sao kê theo ngày VN.
	now := time.Now()
	toTime := endOfBankDay(now)
	fromTime := coinLookupFrom(purchase.CreatedAt, now)
	// Có hạn như đơn hàng (bankLookupTimeout): gRPC treo thì trả 503, không treo request.
	lookupCtx, cancel := context.WithTimeout(ctx, bankLookupTimeout)
	result, err := s.transactionService.CheckTransaction(lookupCtx, *purchase.PaymentReference, fromTime, toTime)
	cancel()
	if err != nil {
		log.Printf("[Coin] verify %s: tra cứu ngân hàng lỗi: %v", purchaseID, err)
		return nil, ErrCoinBankUnavailable
	}
	// Dịch vụ ngân hàng báo lỗi upstream ngay trong kết quả (Found=false, Status="error"; xem
	// payment_reconcile.go): chưa biết tiền đã về hay chưa, không được trả "chưa thanh toán".
	if result.Status == "error" {
		log.Printf("[Coin] verify %s: ngân hàng trả lỗi: %s", purchaseID, result.ErrorMessage)
		return nil, ErrCoinBankUnavailable
	}
	if !result.Found {
		// Chưa thấy giao dịch chuyển khoản khớp mã — trả về trạng thái pending hiện
		// tại (không phải lỗi) để client có thể poll lại, KHÔNG cộng xu.
		return toCoinPurchaseResponse(purchase), nil
	}

	paidAmount, err := decimal.NewFromString(result.Amount)
	if err != nil {
		return nil, fmt.Errorf("invalid transaction amount from bank: %w", err)
	}
	if !paidAmount.Equal(purchase.Price) {
		return nil, errors.New("payment amount mismatch")
	}

	if result.TransactionID == "" || (result.Currency != "" && result.Currency != purchase.Currency) {
		return nil, errors.New("Thông tin giao dịch ngân hàng chưa hợp lệ")
	}
	totalCoins := purchase.CoinAmount + purchase.BonusAmount

	// C3/C4: cộng xu + ghi ledger + đánh dấu purchase completed atomic trong 1
	// transaction, có khoá dòng ví để tránh race condition.
	err = s.walletRepo.WithTransaction(func(tx *gorm.DB) error {
		// H-10 (audit 260909 vòng 2) = H-07 (review vòng 1, cùng một lỗ hổng): check
		// "purchase.Status != Pending" ở trên đọc TRƯỚC khi vào transaction — 2 request
		// verify song song cho CÙNG purchaseID đều đọc được Pending, cùng đi tới đây. Khoá
		// ví (lockOrCreateWalletTx) chỉ serialize được write vào CÙNG 1 ví, không ngăn
		// request thứ 2 (đang cầm bản Go struct purchase.Status còn "Pending" từ trước khi
		// vào tx) cộng xu lần nữa sau khi request 1 đã commit.
		//
		// Cách chặn: UPDATE có điều kiện (mẫu M-07 dùng cho voucher) + kiểm tra RowsAffected,
		// TƯƠNG ĐƯƠNG "SELECT ... FOR UPDATE rồi kiểm tra status" mà review đề xuất — cả hai
		// đều dựa vào row-level lock của Postgres: statement UPDATE tự khoá đúng dòng đang sửa
		// trong lúc thực thi, request thứ 2 phải CHỜ request 1 commit rồi mới đánh giá lại
		// WHERE (READ COMMITTED), lúc đó status đã là Completed nên WHERE không khớp nữa ->
		// RowsAffected=0. Dùng UPDATE trực tiếp thay vì SELECT...FOR UPDATE + UPDATE riêng vì
		// gộp được "khoá + kiểm tra + chuyển trạng thái" vào đúng MỘT statement, không có
		// khoảng hở giữa lúc đọc SELECT và lúc UPDATE: request thắng cuộc mới đổi được status,
		// request thua RowsAffected=0 -> rollback toàn bộ transaction (không cộng xu, không
		// tạo ledger).
		guard := tx.Model(&model.CoinPurchase{}).
			Where("id = ? AND status = ?", purchaseID, model.CoinPurchasePending).
			Update("status", model.CoinPurchaseCompleted)
		if guard.Error != nil {
			return guard.Error
		}
		if guard.RowsAffected == 0 {
			return errCoinPurchaseAlreadyProcessed
		}

		// M-06 (audit 260909 vòng 2): chống replay giao dịch ngân hàng — CHUNG 1 bảng với
		// payment_service.go (đơn hàng khóa học) vì cùng khái niệm "giao dịch ngân hàng này
		// đã tiêu thụ chưa". Không có cơ chế này thì cùng 1 giao dịch chuyển khoản (khớp
		// payment code + số tiền) đã dùng để nạp xu 1 lần, có thể bị dùng để mua thêm gói xu
		// khác (purchase ID khác) do trùng nội dung chuyển khoản/replay request.
		usage := &model.BankTransactionUsage{
			BankTransactionID: result.TransactionID,
			ReferenceType:     "coin_purchase",
			ReferenceID:       purchaseID,
		}
		if err := tx.Create(usage).Error; err != nil {
			if errors.Is(err, gorm.ErrDuplicatedKey) {
				return errors.New("bank transaction already used for another payment")
			}
			return err
		}

		wallet, err := lockOrCreateWalletTx(tx, userID)
		if err != nil {
			return err
		}

		if err := tx.Model(&model.UserCoinWallet{}).Where("id = ?", wallet.ID).
			Updates(map[string]interface{}{
				"balance":      gorm.Expr("balance + ?", totalCoins),
				"total_earned": gorm.Expr("total_earned + ?", totalCoins),
			}).Error; err != nil {
			return err
		}
		if err := tx.First(wallet, "id = ?", wallet.ID).Error; err != nil {
			return err
		}

		desc := fmt.Sprintf("Purchased %d coins (bank txn %s)", totalCoins, result.TransactionID)
		ledgerTx := &model.CoinTransaction{
			WalletID:      wallet.ID,
			UserID:        userID,
			Type:          model.CoinTxEarnPurchase,
			Amount:        totalCoins,
			BalanceAfter:  wallet.Balance,
			ReferenceType: strPtr("coin_purchase"),
			ReferenceID:   &purchaseID,
			Description:   &desc,
		}
		if err := tx.Create(ledgerTx).Error; err != nil {
			return err
		}

		now := time.Now()
		purchase.Status = model.CoinPurchaseCompleted
		purchase.TransactionID = &ledgerTx.ID
		purchase.CompletedAt = &now
		if err := tx.Save(purchase).Error; err != nil {
			return err
		}

		return nil
	})
	if errors.Is(err, errCoinPurchaseAlreadyProcessed) {
		// Thua cuộc đua với request/job khác vừa hoàn tất đúng lượt này: trả kết quả đã hoàn tất (không báo lại),
		// không báo lỗi cho người dùng đúng lúc tiền đã vào ví.
		fresh, rerr := s.purchaseRepo.GetByID(ctx, purchaseID)
		if rerr == nil && fresh != nil && fresh.Status == model.CoinPurchaseCompleted {
			return toCoinPurchaseResponse(fresh), nil
		}
	}
	if err != nil {
		return nil, err
	}

	s.notifyPurchaseCompleted(purchase, totalCoins)
	return toCoinPurchaseResponse(purchase), nil
}

// generateCoinPaymentCode sinh mã thanh toán duy nhất cho 1 lượt mua xu, dùng làm
// nội dung chuyển khoản để đối chiếu với giao dịch ngân hàng thật (mirror cách
// payment_service.go generatePaymentCode() làm cho đơn hàng khoá học).
func generateCoinPaymentCode() string {
	randomBytes := make([]byte, 8)
	_, _ = rand.Read(randomBytes)
	// Viết HOA toàn bộ như mã PAY của đơn hàng: khách hay gõ HOA nội dung chuyển khoản (xem generatePaymentCode).
	return strings.ToUpper(fmt.Sprintf("COIN%s%s", time.Now().Format("060102150405"), hex.EncodeToString(randomBytes)[:8]))
}

func (s *CoinService) ListPurchases(ctx context.Context, userID uuid.UUID, page, pageSize int) (*dto.CoinPurchaseListResponse, error) {
	purchases, total, err := s.purchaseRepo.ListByUserID(ctx, userID, page, pageSize)
	if err != nil {
		return nil, err
	}

	responses := make([]dto.CoinPurchaseResponse, len(purchases))
	for i, p := range purchases {
		responses[i] = *toCoinPurchaseResponse(&p)
	}

	return &dto.CoinPurchaseListResponse{
		Purchases:  responses,
		TotalCount: total,
		Page:       page,
		Limit:      pageSize,
	}, nil
}

func (s *CoinService) GetPurchase(ctx context.Context, userID, purchaseID uuid.UUID) (*dto.CoinPurchaseResponse, error) {
	purchase, err := s.purchaseRepo.GetByID(ctx, purchaseID)
	if err != nil {
		return nil, err
	}
	if purchase == nil {
		return nil, errors.New("purchase not found")
	}
	if purchase.UserID != userID {
		return nil, errors.New("purchase does not belong to you")
	}

	return toCoinPurchaseResponse(purchase), nil
}

// ============================================================================
// GIFT
// ============================================================================

// Lỗi tặng xu có mã riêng (Discord bug-report: trước đây 400 không có code, client dò câu chữ). Giữ nguyên câu cũ.
var (
	ErrGiftSelf                = apperr.BadRequestCode("ERR_GIFT_SELF", "cannot send gift to yourself")
	ErrGiftInvalidAmount       = apperr.BadRequestCode("ERR_GIFT_INVALID_AMOUNT", "amount xu tặng phải > 0")
	ErrGiftReceiverNotFound    = apperr.NotFound("Không tìm thấy người nhận")
	ErrGiftInsufficientBalance = apperr.BadRequestCode("ERR_INSUFFICIENT_BALANCE", "insufficient balance")
)

func (s *CoinService) SendGift(ctx context.Context, senderID uuid.UUID, req dto.SendCoinGiftRequest) (*dto.CoinGiftResponse, error) {
	if senderID == req.ReceiverID {
		return nil, ErrGiftSelf
	}
	if req.Amount <= 0 {
		return nil, ErrGiftInvalidAmount
	}
	if ok, err := s.walletRepo.ActiveUserExists(ctx, req.ReceiverID); err != nil {
		return nil, err
	} else if !ok {
		return nil, ErrGiftReceiverNotFound
	}

	var senderBalanceAfter, receiverBalanceAfter int64

	// C3: toàn bộ chuyển xu (trừ ví gửi, cộng ví nhận, ghi 2 dòng ledger) chạy
	// trong 1 DB transaction + khoá dòng (SELECT ... FOR UPDATE) trên cả 2 ví,
	// tránh mất xu nếu 1 bước fail giữa chừng và tránh race condition khi nhiều
	// giao dịch cùng sửa 1 ví đồng thời (không còn `_ = ...Create(...)` nuốt lỗi).
	err := s.walletRepo.WithTransaction(func(tx *gorm.DB) error {
		// Khoá 2 ví theo thứ tự UUID cố định để tránh deadlock khi 2 lượt tặng
		// xu ngược chiều (A→B và B→A) chạy song song và khoá theo thứ tự khác nhau.
		firstID, secondID := senderID, req.ReceiverID
		if secondID.String() < firstID.String() {
			firstID, secondID = secondID, firstID
		}
		first, err := lockOrCreateWalletTx(tx, firstID)
		if err != nil {
			return err
		}
		second, err := lockOrCreateWalletTx(tx, secondID)
		if err != nil {
			return err
		}

		var senderWallet, receiverWallet *model.UserCoinWallet
		if firstID == senderID {
			senderWallet, receiverWallet = first, second
		} else {
			senderWallet, receiverWallet = second, first
		}

		if senderWallet.Balance < req.Amount {
			return ErrGiftInsufficientBalance
		}

		if err := tx.Model(&model.UserCoinWallet{}).Where("id = ?", senderWallet.ID).
			Updates(map[string]interface{}{
				"balance":     gorm.Expr("balance - ?", req.Amount),
				"total_spent": gorm.Expr("total_spent + ?", req.Amount),
			}).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.UserCoinWallet{}).Where("id = ?", receiverWallet.ID).
			Updates(map[string]interface{}{
				"balance":      gorm.Expr("balance + ?", req.Amount),
				"total_earned": gorm.Expr("total_earned + ?", req.Amount),
			}).Error; err != nil {
			return err
		}

		// Đọc lại số dư sau cập nhật để ghi ledger balance_after chính xác.
		if err := tx.First(senderWallet, "id = ?", senderWallet.ID).Error; err != nil {
			return err
		}
		if err := tx.First(receiverWallet, "id = ?", receiverWallet.ID).Error; err != nil {
			return err
		}

		sendDesc := fmt.Sprintf("Sent %d coins as gift", req.Amount)
		recvDesc := fmt.Sprintf("Received %d coins as gift", req.Amount)

		senderTx := &model.CoinTransaction{
			WalletID:      senderWallet.ID,
			UserID:        senderID,
			Type:          model.CoinTxSpendGift,
			Amount:        -req.Amount,
			BalanceAfter:  senderWallet.Balance,
			ReferenceType: strPtr("gift"),
			ReferenceID:   &req.ReceiverID,
			Description:   &sendDesc,
		}
		if err := tx.Create(senderTx).Error; err != nil {
			return err
		}

		receiverTx := &model.CoinTransaction{
			WalletID:      receiverWallet.ID,
			UserID:        req.ReceiverID,
			Type:          model.CoinTxReceiveGift,
			Amount:        req.Amount,
			BalanceAfter:  receiverWallet.Balance,
			ReferenceType: strPtr("gift"),
			ReferenceID:   &senderID,
			Description:   &recvDesc,
		}
		if err := tx.Create(receiverTx).Error; err != nil {
			return err
		}

		senderBalanceAfter = senderWallet.Balance
		receiverBalanceAfter = receiverWallet.Balance
		return nil
	})
	if err != nil {
		return nil, err
	}

	return &dto.CoinGiftResponse{
		SenderID:        senderID,
		ReceiverID:      req.ReceiverID,
		Amount:          req.Amount,
		Message:         req.Message,
		SenderBalance:   senderBalanceAfter,
		ReceiverBalance: receiverBalanceAfter,
	}, nil
}

// lockOrCreateWalletTx tìm ví xu theo user_id trong 1 transaction đang chạy (tx),
// khoá dòng bằng SELECT ... FOR UPDATE để tránh race condition khi 2 giao dịch
// cùng sửa 1 ví song song; tạo ví mới (balance = 0) nếu user chưa có ví.
func lockOrCreateWalletTx(tx *gorm.DB, userID uuid.UUID) (*model.UserCoinWallet, error) {
	var wallet model.UserCoinWallet
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("user_id = ?", userID).First(&wallet).Error
	if err == nil {
		return &wallet, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	wallet = model.UserCoinWallet{UserID: userID}
	if err := tx.Create(&wallet).Error; err != nil {
		return nil, err
	}
	return &wallet, nil
}

// ============================================================================
// ADMIN
// ============================================================================

func (s *CoinService) CreatePackage(ctx context.Context, req dto.CreateCoinPackageRequest) (*dto.CoinPackageResponse, error) {
	currency := req.Currency
	if currency == "" {
		currency = "VND"
	}

	pkg := &model.CoinPackage{
		Name:            req.Name,
		Description:     req.Description,
		CoinAmount:      req.CoinAmount,
		BonusAmount:     req.BonusAmount,
		Price:           decimal.NewFromFloat(req.Price),
		Currency:        currency,
		DiscountPercent: req.DiscountPercent,
		IsFeatured:      req.IsFeatured,
		IsActive:        true,
		SortOrder:       req.SortOrder,
	}

	if err := s.packageRepo.Create(ctx, pkg); err != nil {
		return nil, err
	}

	resp := toCoinPackageResponse(*pkg)
	return &resp, nil
}

func (s *CoinService) UpdatePackage(ctx context.Context, id uuid.UUID, req dto.UpdateCoinPackageRequest) (*dto.CoinPackageResponse, error) {
	pkg, err := s.packageRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if pkg == nil {
		return nil, errors.New("package not found")
	}

	if req.Name != nil {
		pkg.Name = *req.Name
	}
	if req.Description != nil {
		pkg.Description = req.Description
	}
	if req.CoinAmount != nil {
		pkg.CoinAmount = *req.CoinAmount
	}
	if req.BonusAmount != nil {
		pkg.BonusAmount = *req.BonusAmount
	}
	if req.Price != nil {
		pkg.Price = decimal.NewFromFloat(*req.Price)
	}
	if req.DiscountPercent != nil {
		pkg.DiscountPercent = *req.DiscountPercent
	}
	if req.IsFeatured != nil {
		pkg.IsFeatured = *req.IsFeatured
	}
	if req.IsActive != nil {
		pkg.IsActive = *req.IsActive
	}
	if req.SortOrder != nil {
		pkg.SortOrder = *req.SortOrder
	}

	if err := s.packageRepo.Update(ctx, pkg); err != nil {
		return nil, err
	}

	resp := toCoinPackageResponse(*pkg)
	return &resp, nil
}

func (s *CoinService) DeletePackage(ctx context.Context, id uuid.UUID) error {
	pkg, err := s.packageRepo.GetByID(ctx, id)
	if err != nil {
		return err
	}
	if pkg == nil {
		return errors.New("package not found")
	}
	return s.packageRepo.Delete(ctx, id)
}

// AdminAdjust (C-08 vòng 2 + M-04/23c review vòng 1): trước round-2, đổi số dư và ghi ledger
// là 2 lệnh RỜI (không transaction), lỗi ghi ledger bị nuốt (`_ = ...Create(...)`). Round 2 đã
// sửa phần nuốt lỗi + thêm ActorID, nhưng CHƯA bọc transaction — nếu update balance thành công
// mà Create ledger lỗi (network/DB drop giữa chừng), số dư đã đổi nhưng KHÔNG có log kiểm
// toán, không rollback được. Giờ bọc toàn bộ (khoá ví qua lockOrCreateWalletTx, đổi số dư,
// đọc lại balance, ghi ledger) trong CÙNG một s.walletRepo.WithTransaction, đúng pattern đã
// dùng cho SendGift/VerifyPurchase — lỗi bất kỳ bước nào sẽ rollback toàn bộ, không để lại
// trạng thái nửa vời.
func (s *CoinService) AdminAdjust(ctx context.Context, actorID uuid.UUID, req dto.AdminAdjustCoinRequest) (*dto.CoinWalletResponse, error) {
	var wallet model.UserCoinWallet

	err := s.walletRepo.WithTransaction(func(tx *gorm.DB) error {
		w, err := lockOrCreateWalletTx(tx, req.UserID)
		if err != nil {
			return err
		}

		switch {
		case req.Amount > 0:
			if err := tx.Model(&model.UserCoinWallet{}).Where("id = ?", w.ID).
				Updates(map[string]interface{}{
					"balance":      gorm.Expr("balance + ?", req.Amount),
					"total_earned": gorm.Expr("total_earned + ?", req.Amount),
				}).Error; err != nil {
				return err
			}
		case req.Amount < 0:
			result := tx.Model(&model.UserCoinWallet{}).
				Where("id = ? AND balance >= ?", w.ID, -req.Amount).
				Updates(map[string]interface{}{
					"balance":     gorm.Expr("balance - ?", -req.Amount),
					"total_spent": gorm.Expr("total_spent + ?", -req.Amount),
				})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				return errors.New("insufficient balance")
			}
		}

		if err := tx.First(w, "id = ?", w.ID).Error; err != nil {
			return err
		}
		wallet = *w

		// C-08 (audit 260909 vòng 2): AdminAdjust trước đây không nhận actorID nên không thể
		// truy vết ai đã chỉnh số dư của user nào — chỉ ghi lại UserID (chủ ví), không ghi ai
		// thực hiện. Ghi actorID vào cột riêng (ActorID) để không lẫn với ReferenceID (vốn mang
		// nghĩa "id thực thể liên quan"). Lỗi ghi ledger trước đây bị nuốt (`_ = ...Create(...)`)
		// — số dư đã đổi nhưng có thể không có log — nay trả lỗi thay vì nuốt.
		txEntry := &model.CoinTransaction{
			WalletID:     wallet.ID,
			UserID:       req.UserID,
			ActorID:      &actorID,
			Type:         model.CoinTxAdminAdjust,
			Amount:       req.Amount,
			BalanceAfter: wallet.Balance,
			Description:  &req.Description,
		}
		if err := tx.Create(txEntry).Error; err != nil {
			return fmt.Errorf("failed to record admin adjust audit log: %w", err)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return &dto.CoinWalletResponse{
		ID:          wallet.ID,
		UserID:      wallet.UserID,
		Balance:     wallet.Balance,
		TotalEarned: wallet.TotalEarned,
		TotalSpent:  wallet.TotalSpent,
		CreatedAt:   wallet.CreatedAt,
		UpdatedAt:   wallet.UpdatedAt,
	}, nil
}

// ============================================================================
// HELPERS
// ============================================================================

func toCoinPackageResponse(p model.CoinPackage) dto.CoinPackageResponse {
	return dto.CoinPackageResponse{
		ID:              p.ID,
		Name:            p.Name,
		Description:     p.Description,
		CoinAmount:      p.CoinAmount,
		BonusAmount:     p.BonusAmount,
		TotalCoins:      p.CoinAmount + p.BonusAmount,
		Price:           p.Price,
		Currency:        p.Currency,
		DiscountPercent: p.DiscountPercent,
		IsFeatured:      p.IsFeatured,
		SortOrder:       p.SortOrder,
	}
}

func toCoinPurchaseResponse(p *model.CoinPurchase) *dto.CoinPurchaseResponse {
	bankName, accountNumber, accountName := getBankTransferInfoFromEnv()
	content := ""
	if p.PaymentReference != nil {
		content = "40STUDY " + *p.PaymentReference
	}
	return &dto.CoinPurchaseResponse{
		BankTransferInfo: &dto.BankTransferInfo{BankName: bankName, AccountNumber: accountNumber, AccountName: accountName, Content: content},
		ID:               p.ID,
		UserID:           p.UserID,
		PackageID:        p.PackageID,
		CoinAmount:       p.CoinAmount,
		BonusAmount:      p.BonusAmount,
		Price:            p.Price,
		Currency:         p.Currency,
		Status:           string(p.Status),
		PaymentMethod:    p.PaymentMethod,
		PaymentReference: p.PaymentReference,
		CompletedAt:      p.CompletedAt,
		CreatedAt:        p.CreatedAt,
	}
}

func strPtr(s string) *string {
	return &s
}

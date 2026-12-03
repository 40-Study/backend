package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/receipt"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

// ParentTuitionService — học phí cho phụ huynh (Discord #8, quyết định "PH trả hộ đơn của con"). Phụ huynh không tạo
// đơn (C6 vẫn chặn PARENT ở /orders); chỉ xem và thanh toán hộ đơn con ĐÃ tạo. Không có luồng thanh toán thứ hai: mọi
// bước gọi lại OrderService/PaymentService với chủ đơn = con, sau khi đã kiểm liên kết phụ huynh-con. Nhờ vậy mã chuyển
// khoản, hạn giữ đơn, đối soát ngân hàng, cấp quyền học khi khớp tiền đều đúng như khi con tự trả.
//
// Thứ tự kiểm (C17): liên kết trước (chưa liên kết -> 403 ERR_CHILD_NOT_LINKED, tắt can_make_payments -> 403
// ERR_CHILD_PERMISSION_DENIED), rồi mới tới đơn (không có / không phải của con -> 404).
type ParentTuitionServiceInterface interface {
	ListChildOrders(ctx context.Context, parentID, childID uuid.UUID, page, limit int, status string) (*dto.ParentChildOrderListDTO, error)
	GetChildOrder(ctx context.Context, parentID, childID, orderID uuid.UUID) (*dto.ParentChildOrderDTO, error)
	CreateChildOrder(ctx context.Context, parentID, childID uuid.UUID, idempotencyKey string, req dto.ParentChildOrderRequest) (*dto.ParentChildOrderDTO, error)
	CancelChildOrder(ctx context.Context, parentID, childID, orderID uuid.UUID, reason string) error
	CreatePaymentIntent(ctx context.Context, parentID, childID, orderID uuid.UUID, paymentMethod string) (*dto.PaymentIntentResponse, error)
	GetPaymentStatus(ctx context.Context, parentID, childID, orderID uuid.UUID) (*dto.ParentPaymentStatusDTO, error)
	ConfirmTransfer(ctx context.Context, parentID, childID, orderID uuid.UUID) (*dto.ParentPaymentStatusDTO, error)
	Receipt(ctx context.Context, parentID, childID, orderID uuid.UUID) (*ReceiptFile, error)
}

// ReceiptFile — biên lai PDF đã dựng.
type ReceiptFile struct {
	Filename string
	Content  []byte
}

// ErrReceiptNotAvailableCode: đơn chưa thanh toán xong (hoặc đã hoàn tiền) thì không có biên lai.
const ErrReceiptNotAvailableCode = "ERR_RECEIPT_NOT_AVAILABLE"

type ParentTuitionService struct {
	links    repository.ParentStudentRepositoryInterface
	users    repository.UserRepositoryInterface
	orders   OrderServiceInterface
	payments PaymentServiceInterface
	history  repository.OrderStatusHistoryRepositoryInterface // người trả đơn cho biên lai (parent_tuition_payer.go)
	now      func() time.Time
	// Mua cho con (parent_child_purchase.go); nil = tính năng chưa bật, CreateChildOrder trả lỗi.
	creator childOrderCreator
	cohorts cohortChecker
	clashes scheduleClashFinder
}

func NewParentTuitionService(links repository.ParentStudentRepositoryInterface, users repository.UserRepositoryInterface,
	orders OrderServiceInterface, payments PaymentServiceInterface, history repository.OrderStatusHistoryRepositoryInterface) *ParentTuitionService {
	return &ParentTuitionService{links: links, users: users, orders: orders, payments: payments, history: history, now: time.Now}
}

// requirePayer: liên kết active VÀ con cho phép phụ huynh thanh toán (can_make_payments, mặc định bật).
func (s *ParentTuitionService) requirePayer(ctx context.Context, parentID, childID uuid.UUID) error {
	relation, err := verifyParentChildRelation(ctx, s.links, parentID, childID)
	if err != nil {
		return err
	}
	if !relation.CanMakePayments {
		return childPermissionDenied("Không có quyền xem và thanh toán học phí của học sinh này.")
	}
	return nil
}

var errChildOrderNotFound = apperr.NotFound("Không tìm thấy đơn hàng.")

// childOrderErr: đơn không tồn tại hoặc của người khác đều 404 cùng câu (không xác nhận đơn của người lạ có thật).
func childOrderErr(err error) error {
	if errors.Is(err, ErrOrderNotFound) || errors.Is(err, ErrOrderForbidden) {
		return errChildOrderNotFound
	}
	return err
}

func (s *ParentTuitionService) ListChildOrders(ctx context.Context, parentID, childID uuid.UUID, page, limit int, status string) (*dto.ParentChildOrderListDTO, error) {
	if err := s.requirePayer(ctx, parentID, childID); err != nil {
		return nil, err
	}
	limit = utils.ClampPageSize(limit, 10, 50)
	list, err := s.orders.GetUserOrders(ctx, childID, page, limit, status)
	if err != nil {
		return nil, fmt.Errorf("list child orders: %w", err)
	}
	now := s.now()
	out := &dto.ParentChildOrderListDTO{
		Orders: make([]dto.ParentChildOrderDTO, 0, len(list.Orders)), TotalCount: list.TotalCount,
		Page: list.Page, Limit: list.Limit, TotalPages: list.TotalPages,
	}
	for i := range list.Orders {
		out.Orders = append(out.Orders, dto.ParentChildOrderDTO{OrderResponse: list.Orders[i], PaymentState: orderPaymentState(&list.Orders[i], now)})
	}
	return out, nil
}

// childOrder: đơn của con (đã kiểm quyền phụ huynh). Đọc với vai chủ đơn = con, không phải admin, nên trường hoàn tiền
// nội bộ bị ẩn như con tự xem.
func (s *ParentTuitionService) childOrder(ctx context.Context, parentID, childID, orderID uuid.UUID) (*dto.OrderResponse, error) {
	if err := s.requirePayer(ctx, parentID, childID); err != nil {
		return nil, err
	}
	order, err := s.orders.GetOrderByID(ctx, orderID, childID, false)
	if err != nil {
		return nil, childOrderErr(err)
	}
	return order, nil
}

func (s *ParentTuitionService) GetChildOrder(ctx context.Context, parentID, childID, orderID uuid.UUID) (*dto.ParentChildOrderDTO, error) {
	order, err := s.childOrder(ctx, parentID, childID, orderID)
	if err != nil {
		return nil, err
	}
	return &dto.ParentChildOrderDTO{OrderResponse: *order, PaymentState: orderPaymentState(order, s.now())}, nil
}

// CreatePaymentIntent mở (hoặc trả lại, nếu mã cũ còn hạn) phiên chuyển khoản cho đơn của con. Chống bấm đúp/gửi lại
// nằm ở route (Idempotency-Key bắt buộc); bản thân PaymentService cũng trả lại cùng mã khi đơn đang processing còn hạn.
func (s *ParentTuitionService) CreatePaymentIntent(ctx context.Context, parentID, childID, orderID uuid.UUID, paymentMethod string) (*dto.PaymentIntentResponse, error) {
	before, err := s.childOrder(ctx, parentID, childID, orderID)
	if err != nil {
		return nil, err
	}
	intent, err := s.payments.CreatePaymentIntent(ctx, childID, orderID, false, paymentMethod)
	if err != nil {
		return nil, childOrderErr(err)
	}
	// Đơn còn pending trước lần gọi này = mã chuyển khoản do CHÍNH phụ huynh cấp (lần mở lại trả mã cũ không tính).
	if before.Status == "pending" {
		recordParentPayer(s.history, orderID, parentID, "processing", "issued the transfer code")
	}
	return intent, nil
}

func (s *ParentTuitionService) GetPaymentStatus(ctx context.Context, parentID, childID, orderID uuid.UUID) (*dto.ParentPaymentStatusDTO, error) {
	if err := s.requirePayer(ctx, parentID, childID); err != nil {
		return nil, err
	}
	st, err := s.payments.GetPaymentStatus(ctx, orderID, childID, false)
	if err != nil {
		return nil, childOrderErr(err)
	}
	return &dto.ParentPaymentStatusDTO{PaymentStatusResponse: *st, PaymentState: statusPaymentState(st)}, nil
}

// ConfirmTransfer: phụ huynh bấm "Tôi đã chuyển khoản" cho đơn của con. Ghi nhận như chủ đơn báo (transfer_reported_at)
// vì chính phụ huynh là người chuyển tiền cho mã của đơn này.
func (s *ParentTuitionService) ConfirmTransfer(ctx context.Context, parentID, childID, orderID uuid.UUID) (*dto.ParentPaymentStatusDTO, error) {
	if err := s.requirePayer(ctx, parentID, childID); err != nil {
		return nil, err
	}
	st, err := s.payments.ConfirmTransferAndCheck(ctx, orderID, childID, false)
	if err != nil {
		return nil, childOrderErr(err)
	}
	if st.Status == "processing" || st.Status == "completed" {
		recordParentPayer(s.history, orderID, parentID, st.Status, "reported the bank transfer")
	}
	return &dto.ParentPaymentStatusDTO{PaymentStatusResponse: *st, PaymentState: statusPaymentState(st)}, nil
}

// Receipt dựng biên lai PDF cho đơn ĐÃ thanh toán (completed). Đơn đã hoàn tiền không còn biên lai hợp lệ.
func (s *ParentTuitionService) Receipt(ctx context.Context, parentID, childID, orderID uuid.UUID) (*ReceiptFile, error) {
	order, err := s.childOrder(ctx, parentID, childID, orderID)
	if err != nil {
		return nil, err
	}
	if order.Status != "completed" {
		return nil, apperr.ConflictCode(ErrReceiptNotAvailableCode, "Đơn hàng chưa được thanh toán nên chưa có biên lai.")
	}
	paidAt := order.CreatedAt
	if order.PaidAt != nil {
		paidAt = *order.PaidAt
	} else {
		log.Printf("[ParentTuition] đơn %s completed nhưng không có paid_at, biên lai dùng created_at", order.ID)
	}

	data := receipt.Data{
		OrderNumber: order.OrderNumber, PaidAt: paidAt, Subtotal: order.Subtotal, Discount: order.DiscountAmount,
		Total: order.TotalAmount, Currency: order.Currency,
	}
	if order.PaymentMethod != nil {
		data.PaymentMethod = *order.PaymentMethod
	}
	if order.Buyer != nil {
		data.StudentName, data.StudentEmail = order.Buyer.FullName, order.Buyer.Email
	}
	data.PayerName = s.receiptPayerName(ctx, order.ID)
	data.DownloadedBy = s.userName(ctx, parentID)
	for _, it := range order.Items {
		data.Items = append(data.Items, receipt.Line{Title: it.CourseName, Amount: it.FinalPrice})
	}

	content, err := receipt.Render(data)
	if err != nil {
		return nil, err
	}
	return &ReceiptFile{Filename: "bien-lai-" + order.OrderNumber + ".pdf", Content: content}, nil
}

// userName: tên hiển thị (full_name, không có thì user_name); lỗi đọc thì rỗng và log.
func (s *ParentTuitionService) userName(ctx context.Context, id uuid.UUID) string {
	u, err := s.users.FindUserByID(ctx, id)
	if err != nil || u == nil {
		if err != nil {
			log.Printf("[ParentTuition] không đọc được tên người dùng %s cho biên lai: %v", id, err)
		}
		return ""
	}
	return absenceUserName(*u)
}

// receiptPayerName: "Người thanh toán" của biên lai = phụ huynh ĐÃ CẤP mã chuyển khoản (hoặc bấm check-payment) cho đơn,
// ghi ở dấu parent_payer (parent_tuition_payer.go). Kể cả đơn phụ huynh mua cho con: người tạo đơn (buyer_id) chưa chắc
// là người trả (con có thể tự cấp mã và trả, hoặc phụ huynh khác trả). Không có dấu thì trả "" (biên lai chỉ in người
// tải), không gán nhầm.
func (s *ParentTuitionService) receiptPayerName(ctx context.Context, orderID uuid.UUID) string {
	payerID, paidByParent, err := parentPayerOf(s.history, orderID, nil)
	if err != nil {
		log.Printf("[ParentTuition] đọc người trả đơn %s cho biên lai: %v", orderID, err)
	}
	if !paidByParent {
		return ""
	}
	return s.userName(ctx, payerID)
}

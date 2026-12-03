package service

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/dto"
)

// Tool học phí. Học phí = đơn mua khoá/lớp của học sinh (orders): phụ huynh xem và trả hộ đơn của con qua
// ParentTuitionService, học sinh xem đơn của chính mình. Quyền do service kiểm theo actor: phụ huynh phải có liên kết
// active VÀ con chưa tắt can_make_payments (cùng quyền với tab Học phí), nên child_id lạ trả not_linked. Kết quả chỉ
// có tên khoá/lớp, số tiền, trạng thái, hạn và đường dẫn trang thanh toán; không mã chuyển khoản, mã giao dịch,
// ngân hàng hay phương thức thanh toán.

const (
	tuitionUnpaidLimit = 20
	// tuitionFetchLimit: số đơn đọc mỗi trạng thái (tối đa của ClampPageSize) trước khi bỏ đơn quá hạn và cắt còn
	// tuitionUnpaidLimit, để đơn pending đã hết hạn không chiếm chỗ của đơn còn phải đóng.
	tuitionFetchLimit = 50
	tuitionPaidLimit  = 10
)

// aiToolTuition: phần ParentTuitionService mà tool cần.
type aiToolTuition interface {
	ListChildOrders(ctx context.Context, parentID, childID uuid.UUID, page, limit int, status string) (*dto.ParentChildOrderListDTO, error)
}

// tuitionFetch lấy một trang đơn theo trạng thái (đã kèm trạng thái thanh toán rút gọn).
type tuitionFetch func(ctx context.Context, status string, limit int) ([]dto.ParentChildOrderDTO, error)

func (s *AIPlatformToolService) toolChildTuition(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	if s.d.Tuition == nil {
		return nil, errAIToolDependency
	}
	childID, err := args.id("child_id", "học sinh")
	if err != nil {
		return nil, err
	}
	fetch := func(ctx context.Context, status string, limit int) ([]dto.ParentChildOrderDTO, error) {
		list, err := s.d.Tuition.ListChildOrders(ctx, actor.UserID, childID, 1, limit, status)
		if err != nil {
			return nil, err
		}
		return list.Orders, nil
	}
	// Gọi trước: kiểm liên kết + quyền thanh toán diễn ra ở đây, lỗi thì không trả gì thêm.
	out, err := s.tuitionSummary(ctx, fetch, childID, "/parent/children/"+childID.String()+"?tab=tuition",
		"Vào trang chi tiết của con trong mục Phụ huynh, chọn tab Học phí để thanh toán.")
	if err != nil {
		return nil, err
	}
	out["child_id"] = childID
	if name, ok := s.userDisplayName(ctx, childID); ok {
		out["name"] = name
	}
	return out, nil
}

func (s *AIPlatformToolService) toolMyTuition(ctx context.Context, actor AIActor, _ aiToolArgs) (interface{}, error) {
	if s.d.Orders == nil {
		return nil, errAIToolDependency
	}
	fetch := func(ctx context.Context, status string, limit int) ([]dto.ParentChildOrderDTO, error) {
		list, err := s.d.Orders.GetUserOrders(ctx, actor.UserID, 1, limit, status)
		if err != nil {
			return nil, err
		}
		rows := make([]dto.ParentChildOrderDTO, 0, len(list.Orders))
		for i := range list.Orders {
			rows = append(rows, dto.ParentChildOrderDTO{OrderResponse: list.Orders[i], PaymentState: orderPaymentState(&list.Orders[i], s.now())})
		}
		return rows, nil
	}
	return s.tuitionSummary(ctx, fetch, actor.UserID, "/orders", "Vào mục Đơn hàng của tôi để thanh toán.")
}

// tuitionSummary gom đơn chưa thanh toán (pending, processing) và các đơn đã thanh toán gần nhất. owner là học sinh chủ
// đơn: quyền xem đã được kiểm bởi lần fetch đầu tiên (lỗi thì trả ngay), nên tổng nợ mới được cộng trên TOÀN BỘ đơn của
// owner bằng SQL; danh sách đơn thì bị cắt ở tuitionUnpaidLimit mỗi trạng thái và có cờ truncated khi bị cắt.
func (s *AIPlatformToolService) tuitionSummary(ctx context.Context, fetch tuitionFetch, owner uuid.UUID, payPath, payWhere string) (map[string]interface{}, error) {
	unpaid := []dto.ParentChildOrderDTO{}
	for _, status := range []string{"pending", "processing"} {
		kept := 0
		rows, err := fetch(ctx, status, tuitionFetchLimit)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			// Đơn pending quá hạn giữ đơn không còn thanh toán được (sắp bị dọn thành expired): không phải khoản phải đóng.
			// Đơn processing đã có mã chuyển khoản vẫn giữ dù mã hết hạn vì có thể tiền đã về, chưa đối soát.
			if status == "pending" && row.ExpiresAt != nil && s.now().After(*row.ExpiresAt) {
				continue
			}
			if kept++; kept <= tuitionUnpaidLimit {
				unpaid = append(unpaid, row)
			}
		}
	}
	paid, err := fetch(ctx, "completed", tuitionPaidLimit)
	if err != nil {
		return nil, err
	}
	outstanding, paidTotal := decimal.Zero, decimal.Zero
	unpaidCount := int64(len(unpaid))
	for i := range unpaid {
		outstanding = outstanding.Add(unpaid[i].TotalAmount)
	}
	if s.d.DB != nil {
		totals, err := s.unpaidTuitionTotals(ctx, owner)
		if err != nil {
			return nil, err
		}
		unpaidCount, outstanding = totals.Count, totals.Total
	}
	truncated := unpaidCount > int64(len(unpaid))
	unpaidRows, paidRows := make([]map[string]interface{}, 0, len(unpaid)), make([]map[string]interface{}, 0, len(paid))
	for i := range unpaid {
		unpaidRows = append(unpaidRows, aiTuitionRow(&unpaid[i]))
	}
	for i := range paid {
		paidTotal = paidTotal.Add(paid[i].TotalAmount)
		paidRows = append(paidRows, aiTuitionRow(&paid[i]))
	}
	out := map[string]interface{}{
		"currency":          "VND",
		"unpaid_count":      unpaidCount,
		"unpaid_listed":     len(unpaidRows),
		"unpaid_total":      outstanding.InexactFloat64(),
		"unpaid_total_text": formatVND(outstanding),
		"unpaid_orders":     unpaidRows,
		"recent_paid":       paidRows,
		"recent_paid_total": paidTotal.InexactFloat64(),
		"pay_path":          payPath,
		"pay_where":         payWhere,
		"ghi_chu":           "Học phí là các đơn mua khoá học/lớp. Đơn đang chờ chuyển khoản có hạn thanh toán (pay_before). Chỉ chỗ thanh toán bằng lời theo pay_where.",
	}
	if truncated {
		out["truncated"] = true
		out["ghi_chu"] = fmt.Sprintf("Có %d khoản chưa thanh toán nhưng danh sách chỉ hiện %d khoản gần nhất; tổng tiền unpaid_total đã tính trên tất cả. "+
			"Hãy nói rõ danh sách chỉ là một phần. ", unpaidCount, len(unpaidRows)) + out["ghi_chu"].(string)
	}
	return out, nil
}

type tuitionTotals struct {
	Count int64
	Total decimal.Decimal
}

// unpaidTuitionTotals cộng mọi đơn còn phải đóng của owner, cùng luật với danh sách: pending còn trong hạn giữ đơn
// (payment_code_expired_at, không có thì created_at + hạn mặc định) và processing (kể cả mã đã hết hạn, vì tiền có thể đã về).
func (s *AIPlatformToolService) unpaidTuitionTotals(ctx context.Context, owner uuid.UUID) (tuitionTotals, error) {
	var out tuitionTotals
	err := s.d.DB.WithContext(ctx).Raw(`SELECT COUNT(*) AS count, COALESCE(SUM(total_amount), 0) AS total FROM orders
 WHERE user_id = ? AND (status = 'processing'
       OR (status = 'pending' AND COALESCE(payment_code_expired_at, created_at + make_interval(secs => ?)) > ?))`,
		owner, pendingOrderDefaultTTL.Seconds(), s.now()).Scan(&out).Error
	return out, err
}

var aiTuitionStatusLabel = map[string]string{
	"pending": "Chưa thanh toán", "processing": "Đang chờ chuyển khoản / đối soát", "completed": "Đã thanh toán",
}

func aiTuitionRow(o *dto.ParentChildOrderDTO) map[string]interface{} {
	items := make([]map[string]interface{}, 0, len(o.Items))
	for _, it := range o.Items {
		item := map[string]interface{}{"course_name": aiClip(it.CourseName, 160), "amount": it.FinalPrice.InexactFloat64(), "amount_text": formatVND(it.FinalPrice)}
		if it.ClassName != nil && *it.ClassName != "" {
			item["class_name"] = aiClip(*it.ClassName, 160)
		}
		items = append(items, item)
	}
	row := map[string]interface{}{
		"order_number": o.OrderNumber, "status": o.Status, "status_label": aiOr(aiTuitionStatusLabel[o.Status], o.Status),
		"payment_state": o.PaymentState, "total_amount": o.TotalAmount.InexactFloat64(), "total_amount_text": formatVND(o.TotalAmount),
		"created_date": o.CreatedAt.In(vnZone).Format(aiToolDateLayout), "items": items,
	}
	if o.DiscountAmount.IsPositive() {
		row["discount_amount_text"] = formatVND(o.DiscountAmount)
	}
	if o.Status == "completed" && o.PaidAt != nil {
		row["paid_date"] = o.PaidAt.In(vnZone).Format(aiToolDateLayout)
	}
	if o.Status != "completed" && o.ExpiresAt != nil {
		row["pay_before"] = o.ExpiresAt.In(vnZone).Format("2006-01-02 15:04")
	}
	if o.PurchasedByParent {
		row["purchased_by_parent"] = true
	}
	return row
}

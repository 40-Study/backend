package database

// order_buyer_beneficiary_backfill.go — phụ huynh mua khoá cho con. orders có thêm buyer_id (người đặt và trả đơn) và
// beneficiary_user_id (học viên được ghi danh). Đơn cũ đều do chính học viên mua nên cả hai = user_id. Sau backfill
// mới đặt NOT NULL (AutoMigrate thêm cột nullable được trên bảng đã có dữ liệu, NOT NULL thì không).
//
// beneficiary_user_id luôn bằng user_id (CHECK): user_id vẫn là chủ đơn = người học ở mọi chỗ đọc (ghi danh, xếp lớp,
// voucher, giỏ, danh sách đơn, quyền xem đơn), nên một đơn không thể ghi danh người này mà thuộc về người khác.
//
// Idempotent: UPDATE chỉ chạm dòng NULL; SET NOT NULL, DROP/ADD CONSTRAINT và CREATE INDEX IF NOT EXISTS chạy lại được.

import (
	"fmt"

	"gorm.io/gorm"
)

const orderBuyerBeneficiaryBackfillSQL = `
	UPDATE orders SET buyer_id = user_id WHERE buyer_id IS NULL;
	UPDATE orders SET beneficiary_user_id = user_id WHERE beneficiary_user_id IS NULL;
	ALTER TABLE orders ALTER COLUMN buyer_id SET NOT NULL;
	ALTER TABLE orders ALTER COLUMN beneficiary_user_id SET NOT NULL;
	ALTER TABLE orders DROP CONSTRAINT IF EXISTS chk_orders_beneficiary_is_owner;
	ALTER TABLE orders ADD CONSTRAINT chk_orders_beneficiary_is_owner CHECK (beneficiary_user_id = user_id);
	CREATE INDEX IF NOT EXISTS idx_orders_buyer_created ON orders (buyer_id, created_at DESC);
`

// runOrderBuyerBeneficiaryBackfill gọi từ RunPostMigrations sau AutoMigrate (đã thêm hai cột).
func runOrderBuyerBeneficiaryBackfill(db *gorm.DB) error {
	if err := db.Exec(orderBuyerBeneficiaryBackfillSQL).Error; err != nil {
		return fmt.Errorf("post-migration %q failed: %w", "backfill orders.buyer_id/beneficiary_user_id", err)
	}
	return nil
}

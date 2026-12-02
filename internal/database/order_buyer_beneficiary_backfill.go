package database

// order_buyer_beneficiary_backfill.go — phụ huynh mua khoá cho con. orders có thêm buyer_id (người đặt đơn) và
// beneficiary_user_id (học viên được ghi danh). Đơn cũ đều do chính học viên mua nên cả hai = user_id.
//
// Hai bước, đều idempotent và bỏ qua khi đã áp dụng (không khoá/quét bảng orders mỗi lần API khởi động):
//   - TRƯỚC AutoMigrate (migrateOrderBuyerBeneficiaryColumns): DB cũ chưa có cột thì thêm cột nullable, điền = user_id,
//     rồi SET NOT NULL. Model gắn `not null` nên AutoMigrate thấy cột đã khớp, không DROP NOT NULL; DB mới thì
//     AutoMigrate tạo cột NOT NULL ngay.
//   - SAU AutoMigrate (ensureOrderBeneficiaryCheck): CHECK beneficiary_user_id = user_id chỉ thêm khi chưa có.
//
// beneficiary_user_id luôn bằng user_id (CHECK): user_id vẫn là chủ đơn = người học ở mọi chỗ đọc (ghi danh, xếp lớp,
// voucher, giỏ, danh sách đơn, quyền xem đơn), nên một đơn không thể ghi danh người này mà thuộc về người khác.

import (
	"fmt"

	"gorm.io/gorm"
)

const orderBuyerBeneficiaryColumnsSQL = `
	ALTER TABLE orders ADD COLUMN IF NOT EXISTS buyer_id uuid;
	ALTER TABLE orders ADD COLUMN IF NOT EXISTS beneficiary_user_id uuid;
	UPDATE orders SET buyer_id = user_id WHERE buyer_id IS NULL;
	UPDATE orders SET beneficiary_user_id = user_id WHERE beneficiary_user_id IS NULL;
	ALTER TABLE orders ALTER COLUMN buyer_id SET NOT NULL;
	ALTER TABLE orders ALTER COLUMN beneficiary_user_id SET NOT NULL;
`

// orderBuyerColumnsReadySQL: số cột buyer_id/beneficiary_user_id đã NOT NULL trong schema hiện tại (2 = đã áp dụng).
const orderBuyerColumnsReadySQL = `
	SELECT count(*) FROM information_schema.columns
	WHERE table_schema = current_schema() AND table_name = 'orders'
	  AND column_name IN ('buyer_id', 'beneficiary_user_id') AND is_nullable = 'NO'`

// migrateOrderBuyerBeneficiaryColumns chạy TRƯỚC AutoMigrate. Bảng orders chưa có (DB mới) hoặc hai cột đã NOT NULL
// thì không làm gì.
func migrateOrderBuyerBeneficiaryColumns(db *gorm.DB) error {
	if !db.Migrator().HasTable("orders") {
		return nil
	}
	var ready int64
	if err := db.Raw(orderBuyerColumnsReadySQL).Scan(&ready).Error; err != nil {
		return fmt.Errorf("check orders.buyer_id/beneficiary_user_id: %w", err)
	}
	if ready == 2 {
		return nil
	}
	if err := db.Exec(orderBuyerBeneficiaryColumnsSQL).Error; err != nil {
		return fmt.Errorf("backfill orders.buyer_id/beneficiary_user_id: %w", err)
	}
	return nil
}

const orderBeneficiaryCheckSQL = `
DO $$
BEGIN
	IF NOT EXISTS (
		SELECT 1 FROM pg_constraint c JOIN pg_class t ON t.oid = c.conrelid
		WHERE c.conname = 'chk_orders_beneficiary_is_owner' AND t.relname = 'orders'
		  AND t.relnamespace = current_schema()::regnamespace
	) THEN
		ALTER TABLE orders ADD CONSTRAINT chk_orders_beneficiary_is_owner CHECK (beneficiary_user_id = user_id);
	END IF;
END $$;`

// ensureOrderBeneficiaryCheck gọi từ RunPostMigrations: thêm CHECK khi chưa có, đã có thì không chạm bảng.
func ensureOrderBeneficiaryCheck(db *gorm.DB) error {
	if err := db.Exec(orderBeneficiaryCheckSQL).Error; err != nil {
		return fmt.Errorf("post-migration %q failed: %w", "chk_orders_beneficiary_is_owner", err)
	}
	return nil
}

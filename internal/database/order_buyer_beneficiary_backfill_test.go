package database

// Test Postgres THẬT cho orders.buyer_id / beneficiary_user_id (order_buyer_beneficiary_backfill.go), chạy qua Migrate
// như lúc API khởi động: đơn cũ (cột NULL) được điền = user_id, chạy lại không đổi gì, hai cột NOT NULL, và CHECK chặn
// đơn ghi danh người khác với chủ đơn.

import (
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/model"
	"study.com/v1/internal/testutil/pgtest"
)

func TestOrderBuyerBeneficiaryBackfill_Postgres(t *testing.T) {
	db := pgtest.IsolatedSchema(t, Migrate)
	owner := backfillUser(t, db, "buyer-owner")
	parent := backfillUser(t, db, "buyer-parent")

	// Đơn "cũ": tạo xong đưa hai cột về NULL như trước khi có cột.
	if err := db.Exec("ALTER TABLE orders ALTER COLUMN buyer_id DROP NOT NULL, ALTER COLUMN beneficiary_user_id DROP NOT NULL").Error; err != nil {
		t.Fatal(err)
	}
	old := model.Order{UserID: owner, OrderNumber: "QA-BB-" + uuid.NewString()[:12], Status: "completed",
		Subtotal: decimal.NewFromInt(100000), TotalAmount: decimal.NewFromInt(100000)}
	if err := db.Create(&old).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE orders SET buyer_id = NULL, beneficiary_user_id = NULL WHERE id = ?", old.ID).Error; err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 2; i++ { // idempotent
		if err := RunPostMigrations(db); err != nil {
			t.Fatalf("RunPostMigrations lần %d: %v", i+1, err)
		}
	}
	var got model.Order
	if err := db.First(&got, "id = ?", old.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.BuyerID != owner || got.BeneficiaryUserID != owner {
		t.Fatalf("đơn cũ sau backfill: buyer=%s beneficiary=%s, muốn cả hai = chủ đơn %s", got.BuyerID, got.BeneficiaryUserID, owner)
	}

	var nullable []string
	db.Raw(`SELECT column_name FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = 'orders'
		AND column_name IN ('buyer_id', 'beneficiary_user_id') AND is_nullable = 'YES'`).Scan(&nullable)
	if len(nullable) != 0 {
		t.Fatalf("cột còn nullable: %v", nullable)
	}

	// Đơn phụ huynh mua cho con hợp lệ; đơn ghi danh người khác chủ đơn bị CHECK chặn.
	bought := model.Order{UserID: owner, BuyerID: parent, OrderNumber: "QA-BB-" + uuid.NewString()[:12], Status: "pending",
		Subtotal: decimal.NewFromInt(1), TotalAmount: decimal.NewFromInt(1)}
	if err := db.Create(&bought).Error; err != nil || bought.BeneficiaryUserID != owner {
		t.Fatalf("đơn phụ huynh mua: %v, beneficiary=%s", err, bought.BeneficiaryUserID)
	}
	bad := model.Order{UserID: owner, BeneficiaryUserID: parent, OrderNumber: "QA-BB-" + uuid.NewString()[:12], Status: "pending",
		Subtotal: decimal.NewFromInt(1), TotalAmount: decimal.NewFromInt(1)}
	if err := db.Create(&bad).Error; err == nil {
		t.Fatal("đơn có beneficiary khác chủ đơn phải bị chk_orders_beneficiary_is_owner chặn")
	}
}

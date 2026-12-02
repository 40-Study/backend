package database

// Test Postgres THẬT cho orders.buyer_id / beneficiary_user_id (order_buyer_beneficiary_backfill.go) qua Migrate đầy đủ
// như lúc API khởi động: DB cũ (chưa có cột) được điền = user_id và NOT NULL; chạy Migrate lần nữa KHÔNG đụng lại
// (AutoMigrate không DROP NOT NULL, CHECK không bị xoá/tạo lại); CHECK chặn đơn ghi danh người khác chủ đơn.

import (
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
	"study.com/v1/internal/testutil/pgtest"
)

func orderCheckOID(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var oid int64
	db.Raw(`SELECT c.oid FROM pg_constraint c JOIN pg_class t ON t.oid = c.conrelid
		WHERE c.conname = 'chk_orders_beneficiary_is_owner' AND t.relnamespace = current_schema()::regnamespace`).Scan(&oid)
	return oid
}

func orderBuyerNullable(t *testing.T, db *gorm.DB) []string {
	t.Helper()
	var cols []string
	db.Raw(`SELECT column_name FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = 'orders'
		AND column_name IN ('buyer_id', 'beneficiary_user_id') AND is_nullable = 'YES'`).Scan(&cols)
	return cols
}

func TestOrderBuyerBeneficiaryMigration_Postgres(t *testing.T) {
	db := pgtest.IsolatedSchema(t, Migrate)
	owner := backfillUser(t, db, "buyer-owner")
	parent := backfillUser(t, db, "buyer-parent")

	// DB "cũ": có đơn, chưa có hai cột (bỏ CHECK và cột sau khi tạo đơn).
	old := model.Order{UserID: owner, OrderNumber: "QA-BB-" + uuid.NewString()[:12], Status: "completed",
		Subtotal: decimal.NewFromInt(100000), TotalAmount: decimal.NewFromInt(100000)}
	if err := db.Create(&old).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`ALTER TABLE orders DROP CONSTRAINT chk_orders_beneficiary_is_owner;
		ALTER TABLE orders DROP COLUMN buyer_id, DROP COLUMN beneficiary_user_id`).Error; err != nil {
		t.Fatal(err)
	}

	if err := Migrate(db); err != nil {
		t.Fatalf("Migrate trên DB cũ: %v", err)
	}
	var got model.Order
	if err := db.First(&got, "id = ?", old.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.BuyerID != owner || got.BeneficiaryUserID != owner {
		t.Fatalf("đơn cũ: buyer=%s beneficiary=%s, muốn cả hai = chủ đơn %s", got.BuyerID, got.BeneficiaryUserID, owner)
	}
	if cols := orderBuyerNullable(t, db); len(cols) != 0 {
		t.Fatalf("cột còn nullable: %v", cols)
	}
	checkOID := orderCheckOID(t, db)
	if checkOID == 0 {
		t.Fatal("thiếu chk_orders_beneficiary_is_owner")
	}

	// Khởi động lần nữa: không còn gì để làm, CHECK giữ nguyên (cùng OID), cột vẫn NOT NULL.
	if err := Migrate(db); err != nil {
		t.Fatalf("Migrate lần 2: %v", err)
	}
	if cols := orderBuyerNullable(t, db); len(cols) != 0 {
		t.Fatalf("Migrate lần 2 làm cột nullable: %v", cols)
	}
	if oid := orderCheckOID(t, db); oid != checkOID {
		t.Fatalf("Migrate lần 2 tạo lại CHECK (oid %d -> %d), muốn giữ nguyên", checkOID, oid)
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

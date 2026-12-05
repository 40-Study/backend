package database

// point_transactions_fk_fix.go — sửa khoá ngoại fk_user_points_transactions bị trỏ nhầm trên DB cũ.
//
// Model hiện tại (UserPoint.Transactions, `foreignKey:UserID;references:UserID`) sinh ràng buộc
//   point_transactions(user_id) -> user_points(user_id)
// nhưng DB dựng từ phiên bản model cũ còn giữ ràng buộc CÙNG TÊN trỏ user_points(id). AutoMigrate chỉ so tên ràng buộc
// nên không bao giờ tự sửa, và mọi INSERT point_transactions với user_id = users.id (đúng nghĩa) đều lỗi 23503.
//
// Chỉ đổi khi định nghĩa hiện tại khác định nghĩa đúng: DB mới (đã đúng) không bị đụng. DROP + ADD trong một transaction.
// Dữ liệu cũ không khớp định nghĩa đúng (không thể có trên thực tế, vì ràng buộc cũ buộc user_id là id của user_points
// trong khi fk_point_transactions_user buộc nó là id của users) thì KHÔNG xoá dòng nào: giữ nguyên ràng buộc cũ,
// ghi log để người vận hành xử lý. Idempotent.

import (
	"errors"
	"fmt"
	"log"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
)

const (
	pointTransactionsFKName = "fk_user_points_transactions"
	pointTransactionsFKDef  = "FOREIGN KEY (user_id) REFERENCES user_points(user_id)"
)

// runPointTransactionsFKFix gọi từ RunPostMigrations sau AutoMigrate.
func runPointTransactionsFKFix(db *gorm.DB) error {
	var defs []string
	if err := db.Raw(`SELECT pg_get_constraintdef(c.oid) FROM pg_constraint c
		WHERE c.conname = ? AND c.conrelid = to_regclass('point_transactions')`, pointTransactionsFKName).Scan(&defs).Error; err != nil {
		return fmt.Errorf("post-migration %q failed: %w", "inspect "+pointTransactionsFKName, err)
	}
	if len(defs) == 1 && defs[0] == pointTransactionsFKDef {
		return nil
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`ALTER TABLE point_transactions DROP CONSTRAINT IF EXISTS ` + pointTransactionsFKName).Error; err != nil {
			return err
		}
		return tx.Exec(`ALTER TABLE point_transactions ADD CONSTRAINT ` + pointTransactionsFKName + ` ` + pointTransactionsFKDef).Error
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			log.Printf("post-migration: kept old %s, some point_transactions rows have no matching user_points.user_id (no row was modified): %v",
				pointTransactionsFKName, pgErr.Detail)
			return nil
		}
		return fmt.Errorf("post-migration %q failed: %w", "recreate "+pointTransactionsFKName, err)
	}
	log.Printf("post-migration: recreated %s as %s (was %v)", pointTransactionsFKName, pointTransactionsFKDef, defs)
	return nil
}

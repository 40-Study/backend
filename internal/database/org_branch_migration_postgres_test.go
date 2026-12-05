package database

// GD1 B1d: bảng chi nhánh/phòng và cột room_id của lớp/buổi; migrate hai lần không lỗi (DB dùng chung tự migrate mỗi lần
// khởi động), có partial unique index tên (không phân biệt hoa thường, bỏ dòng đã xoá mềm) và CHECK trạng thái/sức chứa.

import (
	"strings"
	"testing"

	"study.com/v1/internal/testutil/pgtest"
)

func TestOrgBranchTables_MigrateIdempotent_Postgres(t *testing.T) {
	db := pgtest.IsolatedSchema(t, Migrate)
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate lần 2: %v", err)
	}
	for _, idx := range []string{orgBranchNameUniqueIndex, orgRoomNameUniqueIndex, "idx_classes_room_id", "idx_class_sessions_room_id"} {
		var def string
		if err := db.Raw(`SELECT indexdef FROM pg_indexes WHERE schemaname = current_schema() AND indexname = ?`, idx).Scan(&def).Error; err != nil || def == "" {
			t.Fatalf("thiếu index %s (%v)", idx, err)
		}
		if strings.HasSuffix(idx, "_live") && (!strings.Contains(def, "WHERE") || !strings.Contains(def, "lower(")) {
			t.Fatalf("%s phải là partial unique theo lower(name): %s", idx, def)
		}
	}
	org := "00000000-0000-0000-0000-00000000b1d1"
	if err := db.Exec(`INSERT INTO org_branches (organization_id, name) VALUES (?, 'Cơ sở 1')`, org).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO org_branches (organization_id, name) VALUES (?, 'CƠ SỞ 1')`, org).Error; err == nil {
		t.Fatal("trùng tên chi nhánh (khác hoa thường) phải bị unique chặn")
	}
	if err := db.Exec(`UPDATE org_branches SET deleted_at = now() WHERE organization_id = ?`, org).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO org_branches (organization_id, name) VALUES (?, 'cơ sở 1')`, org).Error; err != nil {
		t.Fatalf("tên của chi nhánh đã xoá mềm phải dùng lại được: %v", err)
	}
	if err := db.Exec(`INSERT INTO org_branches (organization_id, name, status) VALUES (?, 'X', 'closed')`, org).Error; err == nil {
		t.Fatal("CHECK status chi nhánh không chặn giá trị lạ")
	}
	if err := db.Exec(`INSERT INTO org_rooms (organization_id, branch_id, name, capacity) VALUES (?, gen_random_uuid(), 'P', 0)`, org).Error; err == nil {
		t.Fatal("CHECK capacity không chặn 0")
	}
}

// Index room_id tạo CONCURRENTLY: lần CREATE trước hỏng để lại index INVALID thì lần migrate sau xoá và tạo lại.
func TestOrgRoomIDIndex_RebuildsInvalid_Postgres(t *testing.T) {
	db := pgtest.IsolatedSchema(t, Migrate)
	if err := db.Exec(`UPDATE pg_index SET indisvalid = false WHERE indexrelid = (
		SELECT c.oid FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relname = ? AND n.nspname = current_schema())`, sessionRoomIndex).Error; err != nil {
		t.Skipf("không đánh dấu được index INVALID (cần quyền superuser): %v", err)
	}
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate lại: %v", err)
	}
	var valid []bool
	if err := db.Raw(auditLogOrgIndexStateSQL, sessionRoomIndex).Scan(&valid).Error; err != nil || len(valid) != 1 || !valid[0] {
		t.Fatalf("index %s phải được tạo lại hợp lệ: %v %v", sessionRoomIndex, valid, err)
	}
}

package database

import (
	"strings"
	"testing"

	"study.com/v1/internal/model"
	"study.com/v1/internal/testutil/pgtest"
)

// CHECK loại thông báo chỉ mở rộng: constraint đã có đủ giá trị (kể cả có giá trị THỪA của bản backend khác) được giữ
// nguyên; thiếu thì thêm vào nhưng không bỏ giá trị thừa đang có.
func TestGrowOnlyNotificationTypeCheck_NeverShrinks(t *testing.T) {
	db := pgtest.IsolatedSchema(t, Migrate)
	exec := func(sql string, args ...any) error { return db.Exec(sql, args...).Error }
	def := func() string {
		var d string
		db.Raw(`SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conname = 'chk_notifications_notification_type' AND conrelid = 'notifications'::regclass`).Scan(&d)
		return d
	}
	sync := buildGrowOnlyCheckConstraintSQL("notifications", "chk_notifications_notification_type", "notification_type", model.NotificationTypes)

	// Bản backend khác (mới hơn) đã thêm 'zz_newer_type'.
	withExtra := append(append([]string{}, model.NotificationTypes...), "zz_newer_type")
	mustExec(t, exec, `ALTER TABLE notifications DROP CONSTRAINT chk_notifications_notification_type`)
	mustExec(t, exec, buildCheckConstraintSQL("notifications", "chk_notifications_notification_type", "notification_type", withExtra))
	mustExec(t, exec, sync)
	if !strings.Contains(def(), "'zz_newer_type'") {
		t.Fatalf("đồng bộ đã thu hẹp CHECK (mất giá trị của bản khác): %s", def())
	}

	// Constraint thiếu giá trị yêu cầu (bản cũ) nhưng có giá trị thừa: thêm giá trị thiếu, giữ giá trị thừa.
	old := append(append([]string{}, model.NotificationTypes[:5]...), "zz_newer_type")
	mustExec(t, exec, buildCheckConstraintSQL("notifications", "chk_notifications_notification_type", "notification_type", old))
	mustExec(t, exec, sync)
	d := def()
	for _, typ := range append(model.NotificationTypes, "zz_newer_type") {
		if !strings.Contains(d, "'"+typ+"'") {
			t.Fatalf("sau đồng bộ thiếu %q: %s", typ, d)
		}
	}
	var validated bool
	db.Raw(`SELECT convalidated FROM pg_constraint WHERE conname = 'chk_notifications_notification_type' AND conrelid = 'notifications'::regclass`).Scan(&validated)
	if !validated {
		t.Fatal("dữ liệu sạch mà constraint không validated")
	}
	// Giá trị ngoài mọi danh sách vẫn bị chặn.
	mustExec(t, exec, `INSERT INTO users (id, email, password_hash, user_name) VALUES ('00000000-0000-0000-0000-00000000000b', 'b@t.test', 'x', 'b')`)
	if err := exec(`INSERT INTO notifications (user_id, title, content, notification_type) VALUES ('00000000-0000-0000-0000-00000000000b', 't', 'c', 'khong_ton_tai')`); err == nil {
		t.Fatal("loại thông báo lạ được chấp nhận")
	}
}

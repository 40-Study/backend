package database

// class_session_room_title_prefix_backfill.go — tiêu đề phòng live tự tạo cho buổi học từng được ghép "Buổi N: " + chủ đề
// ngay cả khi chủ đề đã mở đầu bằng "Buổi N" ("Buổi 23: Buổi 23: groupby…"). Đường tạo mới đã giữ nguyên chủ đề
// (classSessionRoomTitle); bước này sửa các phiên CŨ. Chỉ chạm tiêu đề có đúng một tiền tố lặp cùng số buổi nên chạy lại
// là no-op. CHẠY ĐÚNG MỘT LẦN trên mỗi DB (runDataMigrationOnce).

import (
	"fmt"

	"gorm.io/gorm"
)

const classSessionRoomTitlePrefixBackfillName = "class_session_room_title_prefix_backfill"

const classSessionRoomTitlePrefixBackfillSQL = `
	UPDATE livestream_sessions
	SET title = regexp_replace(title, '^Buổi [0-9]+ *: *(Buổi [0-9]+)', '\1')
	WHERE title ~ '^Buổi ([0-9]+) *: *Buổi \1([^0-9]|$)'`

// backfillClassSessionRoomTitlePrefix chạy câu SQL trên tx và trả số dòng đã sửa.
func backfillClassSessionRoomTitlePrefix(tx *gorm.DB) (int64, error) {
	res := tx.Exec(classSessionRoomTitlePrefixBackfillSQL)
	return res.RowsAffected, res.Error
}

func runClassSessionRoomTitlePrefixBackfill(db *gorm.DB) error {
	err := runDataMigrationOnce(db, classSessionRoomTitlePrefixBackfillName, func(tx *gorm.DB) error {
		_, err := backfillClassSessionRoomTitlePrefix(tx)
		return err
	})
	if err != nil {
		return fmt.Errorf("post-migration %q failed: %w", "dedupe livestream_sessions title prefix", err)
	}
	return nil
}

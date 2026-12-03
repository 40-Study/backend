package database

// grade_column_id_backfill.go: nối điểm cũ vào cột điểm (grades.column_id, thêm bằng AutoMigrate).
//
// Trước đây điểm không có column_id, client nối điểm với cột theo (title, grade_type). Bước này nối mỗi điểm còn
// sống chưa có column_id vào cột còn sống của CÙNG lớp có name = title và cùng grade_type, chỉ khi:
//   - đúng MỘT cột khớp (nhiều cột cùng tên + loại = mơ hồ, để nguyên), và
//   - max_score của điểm bằng max_score hiện tại của cột (khác nhau thì điểm được chấm theo thang cũ; nối vào sẽ
//     tính lại theo thang mới của cột, nên để nguyên cho giảng viên tự gắn bằng PUT /grades/:id column_id).
// Điểm không khớp cột nào (cột đã đổi tên/xoá, hoặc lớp không dùng cột) là điểm rời, giữ column_id NULL như cũ.
// Không xoá, không sửa giá trị điểm nào; chỉ ghi column_id. Số đếm từng nhóm được ghi log.
//
// CHẠY ĐÚNG MỘT LẦN trên mỗi DB (runDataMigrationOnce, dấu trong data_migrations).

import (
	"fmt"
	"log"

	"gorm.io/gorm"
)

const gradeColumnIDBackfillName = "grade_column_id_backfill"

// gradeColumnCandidatesSQL: mỗi điểm còn sống chưa gắn cột, kèm số cột khớp tên + loại và số cột khớp cả max.
const gradeColumnCandidatesSQL = `
	SELECT g.id AS grade_id,
	       count(c.id) AS name_matches,
	       count(c.id) FILTER (WHERE c.max_score = g.max_score) AS max_matches,
	       (array_agg(c.id))[1] AS column_id
	FROM grades g
	LEFT JOIN grade_columns c
	       ON c.class_id = g.class_id AND c.name = g.title AND c.grade_type = g.grade_type AND c.deleted_at IS NULL
	WHERE g.column_id IS NULL AND g.deleted_at IS NULL
	GROUP BY g.id`

type gradeColumnBackfillCounts struct {
	Linked          int64 // nối được vào đúng một cột
	Ambiguous       int64 // khớp nhiều cột cùng tên + loại: để nguyên
	MaxMismatch     int64 // khớp một cột nhưng max_score khác: để nguyên
	Orphan          int64 // không khớp cột nào: điểm rời
	DuplicateGroups int64 // (học viên, cột) có hơn một điểm sau khi nối: tổng kết chỉ lấy điểm mới nhất
}

// backfillGradeColumnIDs chạy trên tx và trả số đếm (test dùng để kiểm từng nhóm và "lần hai nối 0").
func backfillGradeColumnIDs(tx *gorm.DB) (gradeColumnBackfillCounts, error) {
	var c gradeColumnBackfillCounts
	if err := tx.Raw(`SELECT
			count(*) FILTER (WHERE name_matches > 1) AS ambiguous,
			count(*) FILTER (WHERE name_matches = 1 AND max_matches = 0) AS max_mismatch,
			count(*) FILTER (WHERE name_matches = 0) AS orphan
		FROM (`+gradeColumnCandidatesSQL+`) m`).Row().Scan(&c.Ambiguous, &c.MaxMismatch, &c.Orphan); err != nil {
		return c, fmt.Errorf("đếm điểm cần nối cột: %w", err)
	}
	res := tx.Exec(`UPDATE grades g SET column_id = m.column_id
		FROM (` + gradeColumnCandidatesSQL + `) m
		WHERE g.id = m.grade_id AND m.name_matches = 1 AND m.max_matches = 1`)
	if res.Error != nil {
		return c, fmt.Errorf("nối điểm vào cột: %w", res.Error)
	}
	c.Linked = res.RowsAffected
	if err := tx.Raw(`SELECT count(*) FROM (
			SELECT 1 FROM grades WHERE column_id IS NOT NULL AND deleted_at IS NULL
			GROUP BY student_id, column_id HAVING count(*) > 1) d`).Row().Scan(&c.DuplicateGroups); err != nil {
		return c, fmt.Errorf("đếm điểm trùng cột: %w", err)
	}
	return c, nil
}

// runGradeColumnIDBackfill: xem chú thích đầu file. Gọi từ RunPostMigrations sau AutoMigrate.
func runGradeColumnIDBackfill(db *gorm.DB) error {
	err := runDataMigrationOnce(db, gradeColumnIDBackfillName, func(tx *gorm.DB) error {
		c, err := backfillGradeColumnIDs(tx)
		if err != nil {
			return err
		}
		log.Printf("grade column_id backfill: linked=%d ambiguous=%d max_mismatch=%d orphan=%d duplicate_groups=%d\n",
			c.Linked, c.Ambiguous, c.MaxMismatch, c.Orphan, c.DuplicateGroups)
		return nil
	})
	if err != nil {
		return fmt.Errorf("post-migration %q failed: %w", "backfill grades.column_id", err)
	}
	return nil
}

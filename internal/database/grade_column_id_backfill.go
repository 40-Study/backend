package database

// grade_column_id_backfill.go: nối điểm cũ vào cột điểm (grades.column_id, thêm bằng AutoMigrate).
//
// Trước đây điểm không có column_id, client nối điểm với cột theo (title, grade_type). Bước này nối mỗi điểm còn
// sống chưa có column_id vào cột còn sống của CÙNG lớp có name = title và cùng grade_type, chỉ khi:
//   - đúng MỘT cột khớp (nhiều cột cùng tên + loại = mơ hồ, để nguyên), và
//   - max_score của điểm bằng max_score hiện tại của cột (khác nhau thì điểm được chấm theo thang cũ; nối vào sẽ
//     tính lại theo thang mới của cột, nên để nguyên cho giảng viên tự gắn bằng PUT /grades/:id column_id).
//   - và là điểm MỚI NHẤT của học viên ở cột đó, khi học viên chưa có điểm gắn cột đó (các điểm trùng cũ hơn để
//     NULL và được đếm), để unique index uq_grades_student_column tạo được.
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

// gradeStudentColumnUniqueIndex: một điểm còn sống mỗi (học viên, cột). Service đổi lỗi trùng của index này thành
// 409 GRADE_ALREADY_IN_COLUMN; POST bulk upsert theo đúng vị từ của nó (repository.UpsertGradesByColumn).
const gradeStudentColumnUniqueIndex = "uq_grades_student_column"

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
	Linked             int64 // nối được vào đúng một cột
	DuplicatesUnlinked int64 // khớp được cột nhưng học viên đã có điểm mới hơn ở cột đó: để nguyên (NULL)
	Ambiguous          int64 // khớp nhiều cột cùng tên + loại: để nguyên
	MaxMismatch        int64 // khớp một cột nhưng max_score khác: để nguyên
	Orphan             int64 // không khớp cột nào: điểm rời
}

// gradeColumnLinkableSQL: điểm khớp được đúng một cột (cả max), xếp hạng trong từng (học viên, cột) theo điểm mới
// nhất; chỉ hạng 1 và chỉ khi học viên CHƯA có điểm gắn cột đó mới được nối, để unique index
// uq_grades_student_column tạo được. Điểm trùng cũ hơn giữ column_id NULL; tổng kết vẫn gộp chúng với cột theo tên +
// loại và lấy điểm mới nhất, nên không đổi kết quả.
const gradeColumnLinkableSQL = `
	SELECT m.grade_id, m.column_id,
	       ROW_NUMBER() OVER (PARTITION BY g.student_id, m.column_id
	                          ORDER BY g.graded_at DESC, g.created_at DESC, g.id DESC) AS rn,
	       EXISTS (SELECT 1 FROM grades x WHERE x.student_id = g.student_id AND x.column_id = m.column_id
	                                        AND x.deleted_at IS NULL) AS already_linked
	FROM (` + gradeColumnCandidatesSQL + `) m
	JOIN grades g ON g.id = m.grade_id
	WHERE m.name_matches = 1 AND m.max_matches = 1`

// backfillGradeColumnIDs chạy trên tx và trả số đếm (test dùng để kiểm từng nhóm và "lần hai nối 0").
func backfillGradeColumnIDs(tx *gorm.DB) (gradeColumnBackfillCounts, error) {
	var c gradeColumnBackfillCounts
	var linkable int64
	if err := tx.Raw(`SELECT
			count(*) FILTER (WHERE name_matches > 1) AS ambiguous,
			count(*) FILTER (WHERE name_matches = 1 AND max_matches = 0) AS max_mismatch,
			count(*) FILTER (WHERE name_matches = 0) AS orphan,
			count(*) FILTER (WHERE name_matches = 1 AND max_matches = 1) AS linkable
		FROM (`+gradeColumnCandidatesSQL+`) m`).Row().Scan(&c.Ambiguous, &c.MaxMismatch, &c.Orphan, &linkable); err != nil {
		return c, fmt.Errorf("đếm điểm cần nối cột: %w", err)
	}
	res := tx.Exec(`UPDATE grades g SET column_id = l.column_id
		FROM (` + gradeColumnLinkableSQL + `) l
		WHERE g.id = l.grade_id AND l.rn = 1 AND NOT l.already_linked`)
	if res.Error != nil {
		return c, fmt.Errorf("nối điểm vào cột: %w", res.Error)
	}
	c.Linked = res.RowsAffected
	c.DuplicatesUnlinked = linkable - c.Linked
	return c, nil
}

// runGradeColumnIDBackfill: xem chú thích đầu file. Gọi từ RunPostMigrations sau AutoMigrate.
func runGradeColumnIDBackfill(db *gorm.DB) error {
	err := runDataMigrationOnce(db, gradeColumnIDBackfillName, func(tx *gorm.DB) error {
		c, err := backfillGradeColumnIDs(tx)
		if err != nil {
			return err
		}
		log.Printf("grade column_id backfill: linked=%d duplicates_unlinked=%d ambiguous=%d max_mismatch=%d orphan=%d\n",
			c.Linked, c.DuplicatesUnlinked, c.Ambiguous, c.MaxMismatch, c.Orphan)
		return nil
	})
	if err != nil {
		return fmt.Errorf("post-migration %q failed: %w", "backfill grades.column_id", err)
	}
	return nil
}

// ensureGradeStudentColumnUnique tạo unique index một điểm còn sống mỗi (học viên, cột). Chạy SAU backfill mỗi lần
// khởi động (idempotent). Nếu index chưa có mà DB đang có điểm trùng đã gắn cột (vd DB từng chạy bản backfill nối cả
// điểm trùng), bỏ gắn cột của các điểm cũ hơn trước (giữ điểm mới nhất; không xoá, không sửa điểm) rồi mới tạo index.
func ensureGradeStudentColumnUnique(db *gorm.DB) error {
	err := db.Transaction(func(tx *gorm.DB) error {
		var exists int64
		if err := tx.Raw("SELECT count(*) FROM pg_indexes WHERE schemaname = current_schema() AND indexname = ?",
			gradeStudentColumnUniqueIndex).Scan(&exists).Error; err != nil {
			return err
		}
		if exists > 0 {
			return nil
		}
		res := tx.Exec(`UPDATE grades SET column_id = NULL WHERE id IN (
			SELECT id FROM (
				SELECT id, ROW_NUMBER() OVER (PARTITION BY student_id, column_id
				                              ORDER BY graded_at DESC, created_at DESC, id DESC) AS rn
				FROM grades WHERE column_id IS NOT NULL AND deleted_at IS NULL) d
			WHERE d.rn > 1)`)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected > 0 {
			log.Printf("grade column_id: unlinked %d older duplicate grade(s) before creating %s\n", res.RowsAffected, gradeStudentColumnUniqueIndex)
		}
		return tx.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS ` + gradeStudentColumnUniqueIndex + `
			ON grades (student_id, column_id) WHERE column_id IS NOT NULL AND deleted_at IS NULL`).Error
	})
	if err != nil {
		return fmt.Errorf("post-migration %q failed: %w", "unique index "+gradeStudentColumnUniqueIndex, err)
	}
	return nil
}

package database

// teacher_primary_unique.go — mỗi lớp có tối đa MỘT giảng viên chính (teacher_classes.role = 'primary'). Service chặn ở lúc gán/đổi
// vai, còn index duy nhất một phần này đóng khe đua giữa hai request đồng thời ở tầng DB. GORM không khai báo được
// unique index có WHERE theo một giá trị cột nên tạo ở đây.
//
// An toàn với dữ liệu cũ: TRƯỚC khi tạo, dò các lớp đang có nhiều hơn một giảng viên chính. Còn lớp nào thì KHÔNG tạo index và
// KHÔNG dừng API: chỉ ghi log liệt kê từng lớp và giảng viên, KHÔNG xoá hay đổi vai dòng nào (chọn ai giữ vai chính là quyết
// định của người vận hành). Sau khi người vận hành đổi vai các dòng thừa sang 'assistant', lần khởi động kế tiếp tạo index.
// Idempotent (IF NOT EXISTS).

import (
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
)

const teacherPrimaryUniqueIndex = "uq_teacher_classes_one_primary"

const teacherPrimaryDuplicatesSQL = `
	SELECT class_id::text AS class_id, string_agg(teacher_id::text, ', ' ORDER BY assigned_at, id) AS teachers
	FROM teacher_classes
	WHERE role = 'primary'
	GROUP BY class_id
	HAVING count(*) > 1
	ORDER BY class_id;
`

const teacherPrimaryUniqueIndexSQL = `CREATE UNIQUE INDEX IF NOT EXISTS ` + teacherPrimaryUniqueIndex +
	` ON teacher_classes (class_id) WHERE role = 'primary'`

type teacherPrimaryDuplicate struct {
	ClassID  string
	Teachers string
}

// runTeacherPrimaryUnique gọi từ RunPostMigrations sau AutoMigrate (cần bảng teacher_classes). Trả lỗi chỉ khi câu SQL hỏng;
// dữ liệu vi phạm không phải lỗi, index đơn giản được bỏ qua kèm log.
func runTeacherPrimaryUnique(db *gorm.DB) error {
	var dups []teacherPrimaryDuplicate
	if err := db.Raw(teacherPrimaryDuplicatesSQL).Scan(&dups).Error; err != nil {
		return fmt.Errorf("post-migration %q failed: %w", "detect classes with several primary teachers", err)
	}
	if len(dups) > 0 {
		groups := make([]string, len(dups))
		for i, d := range dups {
			groups[i] = fmt.Sprintf("class %s: teachers %s", d.ClassID, d.Teachers)
		}
		log.Printf("post-migration: skipped unique index %s, %d class(es) have several primary teachers (no row was modified). "+
			"Change the extra rows to role 'assistant' and restart. %s", teacherPrimaryUniqueIndex, len(dups), strings.Join(groups, "; "))
		return nil
	}
	if err := db.Exec(teacherPrimaryUniqueIndexSQL).Error; err != nil {
		// Một giảng viên chính thứ hai chen vào giữa lúc dò và lúc tạo (hoặc bản khác cùng khởi động): bỏ qua, lần khởi động sau dò lại.
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			log.Printf("post-migration: skipped unique index %s, duplicate primary teachers appeared while creating it", teacherPrimaryUniqueIndex)
			return nil
		}
		return fmt.Errorf("post-migration %q failed: %w", "create "+teacherPrimaryUniqueIndex, err)
	}
	return nil
}

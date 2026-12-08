package database

// participant_session_user_unique.go — mỗi người có đúng MỘT dòng participants còn sống trong mỗi phiên live.
//
// Vì sao: GetBySessionAndUser từng lọc is_active=true, mà người đã rời (SetLeft) và người bị kick (MarkKicked) đều có
// is_active=false, nên mỗi lần vào lại Join tạo thêm một dòng mới (dòng "bị kick" cũ không còn được thấy, người bị kick vào
// lại được). Lỗi tra cứu đã sửa ở repository; index duy nhất này đóng khe ở tầng DB (hai request vào phòng đồng thời) và
// khiến dòng trùng không thể xuất hiện lại. GORM không khai báo được unique index có WHERE nên tạo ở đây.
//
// An toàn với dữ liệu cũ: TRƯỚC khi tạo index, gộp các nhóm (session_id, user_id) đang có nhiều dòng thành một, trong CÙNG
// một transaction với CREATE INDEX và dưới khoá SHARE ROW EXCLUSIVE (chặn ghi chen giữa, vẫn cho đọc):
//   - dòng giữ lại: dòng đã kick nếu có, không thì dòng tạo sớm nhất (id ổn định cho ai đã trỏ tới);
//   - is_kicked = có dòng nào bị kick (kick thắng mọi trạng thái khác); kicked_at = mốc kick sớm nhất;
//   - is_active = có dòng nào đang có mặt VÀ không bị kick; joined_at = mốc vào sớm nhất; role = vai của dòng tạo muộn nhất
//     (Join cập nhật vai theo quan hệ hiện tại);
//   - left_at = NULL khi đang có mặt, ngược lại mốc rời muộn nhất (người bị kick thì không sớm hơn kicked_at: GREATEST(left_at, kicked_at));
//   - các dòng còn lại được xoá MỀM (deleted_at = now()), không xoá cứng: còn lại để đối chiếu, index và mọi truy vấn của
//     model đều bỏ qua dòng đã xoá mềm. Thời lượng có mặt của nhận xét buổi live tính từ joined_at tới left_at của dòng gộp.
//
// Index đã có thì bỏ qua cả bước (không khoá bảng, không quét): trùng không thể xuất hiện lại khi index còn đó, nên gộp và khoá
// chỉ chạy đúng một lần trong đời bảng. Lần đầu chờ khoá tối đa participantMigrationLockTimeout rồi báo lỗi rõ ràng thay vì
// treo (và chặn mọi ghi xếp hàng sau lệnh LOCK đang chờ). Không bao giờ dừng API vì dữ liệu.

import (
	"fmt"

	"gorm.io/gorm"
)

const participantSessionUserUniqueIndex = "uq_participants_session_user"

// participantMigrationLockTimeout: chờ khoá SHARE ROW EXCLUSIVE tối đa chừng này; quá thì khởi động lỗi (chạy lại sau).
// var để test rút ngắn.
var participantMigrationLockTimeout = "5s"

const participantSessionUserUniqueIndexSQL = `CREATE UNIQUE INDEX IF NOT EXISTS ` + participantSessionUserUniqueIndex +
	` ON participants (session_id, user_id) WHERE deleted_at IS NULL`

// Một câu lệnh: CTE tính dòng gộp cho từng nhóm trùng, UPDATE dòng giữ lại (CTE ghi dữ liệu luôn được chạy dù không ai
// đọc kết quả), rồi xoá mềm các dòng thừa. Hai bước đọc cùng một snapshot dữ liệu (cùng câu lệnh), nên "dòng thừa" luôn là
// phần bù của "dòng giữ lại".
const participantMergeDuplicatesSQL = `
WITH ranked AS (
	SELECT id, session_id, user_id, role, joined_at, left_at, is_active, is_kicked, kicked_at, created_at,
		row_number() OVER (PARTITION BY session_id, user_id ORDER BY is_kicked DESC, created_at ASC, id ASC) AS keep_rank,
		count(*) OVER (PARTITION BY session_id, user_id) AS group_size
	FROM participants
	WHERE deleted_at IS NULL
),
merged AS (
	SELECT session_id, user_id,
		(array_agg(id ORDER BY keep_rank))[1] AS keep_id,
		(array_agg(role ORDER BY created_at DESC, id DESC))[1] AS role,
		min(joined_at) AS joined_at,
		max(left_at) AS max_left_at,
		bool_or(is_kicked) AS is_kicked,
		min(kicked_at) FILTER (WHERE is_kicked) AS kicked_at,
		(bool_or(is_active) AND NOT bool_or(is_kicked)) AS is_active
	FROM ranked
	WHERE group_size > 1
	GROUP BY session_id, user_id
),
updated AS (
	UPDATE participants p
	SET role = m.role,
		joined_at = m.joined_at,
		is_kicked = m.is_kicked,
		kicked_at = m.kicked_at,
		is_active = m.is_active,
		left_at = CASE WHEN m.is_active THEN NULL
			WHEN m.is_kicked THEN GREATEST(m.max_left_at, m.kicked_at)
			ELSE m.max_left_at END,
		updated_at = now()
	FROM merged m
	WHERE p.id = m.keep_id
	RETURNING p.id
)
UPDATE participants p
SET deleted_at = now()
FROM merged m
WHERE p.session_id = m.session_id AND p.user_id = m.user_id
	AND p.deleted_at IS NULL
	AND p.id <> m.keep_id
`

// runParticipantSessionUserUnique gọi từ RunPostMigrations sau AutoMigrate (cần bảng participants).
func runParticipantSessionUserUnique(db *gorm.DB) error {
	var indexed bool
	if err := db.Raw(`SELECT to_regclass(current_schema() || '.' || ?) IS NOT NULL`, participantSessionUserUniqueIndex).
		Scan(&indexed).Error; err != nil {
		return fmt.Errorf("check %s: %w", participantSessionUserUniqueIndex, err)
	}
	if indexed {
		return nil
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL lock_timeout = '" + participantMigrationLockTimeout + "'").Error; err != nil {
			return fmt.Errorf("set lock_timeout: %w", err)
		}
		if err := tx.Exec(`LOCK TABLE participants IN SHARE ROW EXCLUSIVE MODE`).Error; err != nil {
			return fmt.Errorf("lock participants: %w", err)
		}
		if err := tx.Exec(participantMergeDuplicatesSQL).Error; err != nil {
			return fmt.Errorf("merge duplicate participants: %w", err)
		}
		if err := tx.Exec(participantSessionUserUniqueIndexSQL).Error; err != nil {
			return fmt.Errorf("create %s: %w", participantSessionUserUniqueIndex, err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("post-migration %q failed: %w", "unique participants per session and user", err)
	}
	return nil
}

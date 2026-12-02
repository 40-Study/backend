package repository

import (
	"context"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// childClassSessionsWhere: MỘT định nghĩa "buổi live của lớp con đang học", dùng chung cho danh sách của phụ huynh
// (ListChildLiveSessions) và cổng quyền xem bản ghi (ParentCanViewSessionRecordings) để hai nơi không lệch nhau: phiên
// thuộc một lớp chưa xoá mềm mà học viên childExpr đang là thành viên active (StudentClassActiveCondition, cùng định
// nghĩa thành viên với lối vào phòng của học viên), và học viên KHÔNG bị kick khỏi chính phiên đó (con bị kick thì
// phụ huynh cũng không xem, như con). Cột trần là của livestream_sessions (truy vấn trên Model phiên). childExpr xuất
// hiện childExprUses lần (truyền đủ số tham số khi childExpr là "?").
func childClassSessionsWhere(childExpr string) string {
	return `livestream_sessions.class_id IN (SELECT class_id FROM student_classes WHERE student_id = ` + childExpr + ` AND ` +
		StudentClassActiveCondition + `)
	AND livestream_sessions.class_id IN (SELECT id FROM classes WHERE deleted_at IS NULL)
	AND NOT EXISTS (SELECT 1 FROM participants kp WHERE kp.session_id = livestream_sessions.id AND kp.user_id = ` + childExpr + `
		AND kp.is_kicked AND kp.deleted_at IS NULL)`
}

const childExprUses = 2

// ChildLiveSessionExtras: tên lớp và cờ có bản ghi completed của một phiên.
type ChildLiveSessionExtras struct {
	ClassName    string
	HasRecording bool
}

// ListChildLiveSessions: một trang buổi live của các lớp con đang học, mới nhất trước (id phá hoà để phân trang ổn
// định). statuses rỗng = mọi trạng thái; lọc status dùng livestreamStatusCondition như GET /livestream (buổi quá giờ chưa
// bắt đầu tính là ended), với viewerID = phụ huynh (không bao giờ là chủ buổi).
func (r *ParentChildReadRepository) ListChildLiveSessions(ctx context.Context, parentID, childID uuid.UUID, statuses []string, page, pageSize int) ([]model.LivestreamSession, map[uuid.UUID]ChildLiveSessionExtras, int64, error) {
	base := func() *gorm.DB {
		childArgs := make([]interface{}, childExprUses)
		for i := range childArgs {
			childArgs[i] = childID
		}
		q := r.db.WithContext(ctx).Model(&model.LivestreamSession{}).Where(childClassSessionsWhere("?"), childArgs...)
		if cond, args := livestreamStatusCondition(statuses, parentID); cond != "" {
			q = q.Where(cond, args...)
		}
		return q
	}
	var total int64
	if err := base().Count(&total).Error; err != nil {
		return nil, nil, 0, err
	}
	var sessions []model.LivestreamSession
	if err := base().Order("COALESCE(started_at, scheduled_at, created_at) DESC, id DESC").
		Offset((page - 1) * pageSize).Limit(pageSize).Find(&sessions).Error; err != nil {
		return nil, nil, 0, err
	}
	extras := map[uuid.UUID]ChildLiveSessionExtras{}
	if len(sessions) == 0 {
		return sessions, extras, total, nil
	}
	ids := make([]uuid.UUID, len(sessions))
	for i, s := range sessions {
		ids[i] = s.ID
	}
	var rows []struct {
		ID           uuid.UUID
		ClassName    string
		HasRecording bool
	}
	err := r.db.WithContext(ctx).Raw(`SELECT ls.id, COALESCE(cl.name, '') AS class_name,
		EXISTS (SELECT 1 FROM livestream_recordings lr WHERE lr.livestream_session_id = ls.id
			AND lr.status = 'completed' AND lr.deleted_at IS NULL) AS has_recording
		FROM livestream_sessions ls LEFT JOIN classes cl ON cl.id = ls.class_id WHERE ls.id IN ?`, ids).Scan(&rows).Error
	if err != nil {
		return nil, nil, 0, err
	}
	for _, row := range rows {
		extras[row.ID] = ChildLiveSessionExtras{ClassName: row.ClassName, HasRecording: row.HasRecording}
	}
	return sessions, extras, total, nil
}

// ParentCanViewSessionRecordings: phụ huynh có liên kết active với một học viên mà phiên này là buổi ĐÃ KẾT THÚC
// (cùng định nghĩa "ended" với bộ lọc status=ended ở trên) của lớp học viên đó đang học. Chỉ là quyền ĐỌC bản ghi;
// không cấp vào phòng, chat hay bảng trắng.
func (r *ParentChildReadRepository) ParentCanViewSessionRecordings(ctx context.Context, parentID, sessionID uuid.UUID) (bool, error) {
	ended, endedArgs := livestreamStatusCondition([]string{string(model.LivestreamStatusEnded)}, parentID)
	var n int64
	err := r.db.WithContext(ctx).Model(&model.LivestreamSession{}).
		Where("livestream_sessions.id = ?", sessionID).
		Where(ended, endedArgs...).
		Where(`EXISTS (SELECT 1 FROM parent_student_relations psr WHERE psr.parent_user_id = ? AND psr.status = 'active'
			AND `+childClassSessionsWhere("psr.student_user_id")+`)`, parentID).
		Count(&n).Error
	return n > 0, err
}

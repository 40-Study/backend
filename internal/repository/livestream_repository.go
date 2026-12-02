package repository

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
	"study.com/v1/internal/utils"
)

type LivestreamRepositoryInterface interface {
	Create(ctx context.Context, session *model.LivestreamSession) error
	GetByID(ctx context.Context, id uuid.UUID) (*model.LivestreamSession, error)
	GetByRoomName(ctx context.Context, roomName string) (*model.LivestreamSession, error)
	// GetAll: lessonContentID (N10, review vòng 2 — "nếu rẻ") lọc phiên theo lesson_content_id,
	// nil = không lọc. userID/isAdmin (F-1, issue #58 review vòng 2): non-admin chỉ thấy phiên
	// mình là host/GV lớp/instructor khoá/học sinh lớp — không được liệt kê toàn hệ thống.
	GetAll(ctx context.Context, userID uuid.UUID, isAdmin bool, page, pageSize int, status string, hostID *uuid.UUID, lessonContentID *uuid.UUID, classID *uuid.UUID) ([]model.LivestreamSession, int64, error)
	Update(ctx context.Context, session *model.LivestreamSession) error
	Delete(ctx context.Context, id uuid.UUID) error
	UpdateStatus(ctx context.Context, id uuid.UUID, status model.LivestreamSessionStatus) error
	StartSession(ctx context.Context, id uuid.UUID) error
	EndSession(ctx context.Context, id uuid.UUID) error
	WithTx(tx *gorm.DB) LivestreamRepositoryInterface
}

type LivestreamRepository struct {
	db *gorm.DB
}

func NewLivestreamRepository(db *gorm.DB) *LivestreamRepository {
	return &LivestreamRepository{db: db}
}

func (r *LivestreamRepository) WithTx(tx *gorm.DB) LivestreamRepositoryInterface {
	return &LivestreamRepository{db: tx}
}
func (r *LivestreamRepository) Create(ctx context.Context, session *model.LivestreamSession) error {
	return r.db.WithContext(ctx).Create(session).Error
}

func (r *LivestreamRepository) GetByID(ctx context.Context, id uuid.UUID) (*model.LivestreamSession, error) {
	var session model.LivestreamSession
	err := r.db.WithContext(ctx).Preload("Participants").First(&session, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &session, nil
}

func (r *LivestreamRepository) GetByRoomName(ctx context.Context, roomName string) (*model.LivestreamSession, error) {
	var session model.LivestreamSession
	err := r.db.WithContext(ctx).Where("room_name = ?", roomName).First(&session).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &session, nil
}

// livestreamStatusCondition (QA2 F-06): bộ lọc ?status= theo trạng thái HIỂN THỊ (LivestreamSession.EffectiveStatus)
// chứ không theo cột thô — "scheduled" loại buổi đã qua giờ, "ended" gồm cả buổi đã qua giờ chưa từng bắt đầu. Review
// L3: CHỦ buổi (viewerID) vẫn Start được buổi quá giờ của mình nên với họ buổi đó ở lại "scheduled", không sang "ended"
// (khớp LivestreamService.responseFor). Các giá trị còn lại so thẳng với cột như trước.
func livestreamStatusCondition(statuses []string, viewerID uuid.UUID) (string, []interface{}) {
	var conds []string
	var plain []string
	var args []interface{}
	for _, st := range statuses {
		switch st {
		case string(model.LivestreamStatusScheduled):
			conds = append(conds, "(status = 'scheduled' AND (NOT "+model.LivestreamMissedSQL+" OR host_id = ?))")
			args = append(args, viewerID)
		case string(model.LivestreamStatusEnded):
			conds = append(conds, "(status = 'ended' OR ("+model.LivestreamMissedSQL+" AND host_id <> ?))")
			args = append(args, viewerID)
		default:
			plain = append(plain, st)
		}
	}
	if len(plain) > 0 {
		conds = append(conds, "status IN ?")
		args = append(args, plain)
	}
	if len(conds) == 0 {
		return "", nil
	}
	return "(" + strings.Join(conds, " OR ") + ")", args
}

// buildGetAllQuery (F-1/D6/R2-7, issue #58 review vòng 3): tách phần XÂY các điều kiện `WHERE`
// (lọc theo status/host/lesson_content_id, và lọc theo người gọi khi không phải admin) ra khỏi
// phần đếm/phân trang, để test DryRun (livestream_repository_authz_test.go) gọi được ĐÚNG hàm
// sản xuất thật thay vì hand-roll lại câu query — theo đúng pattern buildStudentClassExistsQuery
// (class_repository.go)/buildRestoreAndReactivateQuery (enrollment_repository.go).
func buildGetAllQuery(db *gorm.DB, userID uuid.UUID, isAdmin bool, status string, hostID *uuid.UUID, lessonContentID *uuid.UUID, classID *uuid.UUID) *gorm.DB {
	query := db.Model(&model.LivestreamSession{})
	if status != "" {
		// Handle comma-separated status values (e.g., "live,scheduled")
		if cond, args := livestreamStatusCondition(utils.SplitAndTrim(status, ","), userID); cond != "" {
			query = query.Where(cond, args...)
		}
	}
	if hostID != nil {
		query = query.Where("host_id = ?", hostID)
	}
	if lessonContentID != nil {
		query = query.Where("lesson_content_id = ?", lessonContentID)
	}
	// classID chỉ THU HẸP: điều kiện quyền bên dưới vẫn áp, nên lọc lớp người gọi không thuộc ra danh sách rỗng.
	if classID != nil {
		query = query.Where("class_id = ?", classID)
	}

	// F-1 (issue #58 review vòng 2): trước đây GetAll không lọc theo người gọi — bất kỳ user
	// đăng nhập nào cũng liệt kê được TOÀN BỘ phiên của hệ thống. Non-admin chỉ thấy phiên mình
	// là host, hoặc thuộc lớp mình dạy/học, hoặc thuộc khoá mình là instructor. Admin (isAdmin)
	// giữ nguyên hành vi cũ (thấy tất cả).
	if !isAdmin {
		// Nhánh học viên bỏ phiên của lớp đã xoá mềm (cùng luật với thời khoá biểu); chủ buổi, giảng viên lớp và
		// instructor của khoá vẫn thấy qua nhánh của họ. Phụ huynh xem qua /parent/children/:id/live-sessions, đã lọc
		// lớp xoá mềm trong childClassSessionsWhere.
		// D6/R2-7 (issue #58 review vòng 3): nhánh "học sinh lớp" phải lọc theo
		// StudentClassActiveCondition (status active/rỗng/NULL) — trước đây liệt kê cả lớp học
		// sinh đã nghỉ (dropped/completed), cùng lớp lỗi với D1 vừa đóng ở resolveJoinRole.
		query = query.Where(
			"host_id = ? OR class_id IN (SELECT class_id FROM teacher_classes WHERE teacher_id = ?) OR "+
				"(class_id IN (SELECT class_id FROM student_classes WHERE student_id = ? AND "+StudentClassActiveCondition+") AND "+
				"class_id IN (SELECT id FROM classes WHERE deleted_at IS NULL)) OR "+
				"class_id IN (SELECT id FROM classes WHERE course_id IN (SELECT id FROM courses WHERE instructor_id = ?))",
			userID, userID, userID, userID,
		)
	}
	return query
}

func (r *LivestreamRepository) GetAll(ctx context.Context, userID uuid.UUID, isAdmin bool, page, pageSize int, status string, hostID *uuid.UUID, lessonContentID *uuid.UUID, classID *uuid.UUID) ([]model.LivestreamSession, int64, error) {
	var sessions []model.LivestreamSession
	var total int64

	query := buildGetAllQuery(r.db.WithContext(ctx), userID, isAdmin, status, hostID, lessonContentID, classID)

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	// Nạp lớp và khoá (của buổi, và của lớp) để danh sách trả class_name/course_name mà không thêm request; GORM bỏ
	// qua lớp/khoá đã xoá mềm nên tên của chúng vắng.
	err := utils.ApplyPagination(query, page, pageSize).
		Preload("Class.Course").Preload("Course").
		Order("created_at DESC, id DESC"). // id phá hoà: các buổi tạo cùng lúc không nhảy trang
		Find(&sessions).Error

	return sessions, total, err
}

func (r *LivestreamRepository) Update(ctx context.Context, session *model.LivestreamSession) error {
	return r.db.WithContext(ctx).Save(session).Error
}

func (r *LivestreamRepository) Delete(ctx context.Context, id uuid.UUID) error {
	return r.db.WithContext(ctx).Delete(&model.LivestreamSession{}, "id = ?", id).Error
}

func (r *LivestreamRepository) UpdateStatus(ctx context.Context, id uuid.UUID, status model.LivestreamSessionStatus) error {
	return r.db.WithContext(ctx).
		Model(&model.LivestreamSession{}).
		Where("id = ?", id).
		Update("status", status).Error
}

// StartSession chuyển phiên scheduled sang live. Có điều kiện status = scheduled: worker khác đã mở trước thì không ghi gì
// (0 hàng, không lỗi), nên không có nhánh lỗi nào xoá phòng mà worker kia vừa mở.
func (r *LivestreamRepository) StartSession(ctx context.Context, id uuid.UUID) error {
	return r.db.WithContext(ctx).
		Model(&model.LivestreamSession{}).
		Where("id = ? AND status = ?", id, model.LivestreamStatusScheduled).
		Updates(map[string]interface{}{
			"status":     model.LivestreamStatusLive,
			"started_at": gorm.Expr("CURRENT_TIMESTAMP"),
		}).Error
}

func (r *LivestreamRepository) EndSession(ctx context.Context, id uuid.UUID) error {
	return r.db.WithContext(ctx).
		Model(&model.LivestreamSession{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"status":   model.LivestreamStatusEnded,
			"ended_at": gorm.Expr("CURRENT_TIMESTAMP"),
		}).Error
}

package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
	"study.com/v1/internal/utils"
)

type AssignmentRepositoryInterface interface {
	Create(ctx context.Context, assignment *model.Assignment) error
	GetByID(ctx context.Context, id uuid.UUID) (*model.Assignment, error)
	GetByIDWithSession(ctx context.Context, id uuid.UUID) (*model.Assignment, error)
	GetByIDWithTestCases(ctx context.Context, id uuid.UUID) (*model.Assignment, error)
	GetBySession(ctx context.Context, sessionID uuid.UUID, page, pageSize int, publishedOnly bool) ([]model.Assignment, int64, error)
	GetByClass(ctx context.Context, classID uuid.UUID, page, pageSize int, publishedOnly bool) ([]model.Assignment, int64, error)
	GetPublishedBySession(ctx context.Context, sessionID uuid.UUID) ([]model.Assignment, error)
	// GetVisibleToStudent (QA7-S7-09, C16): bài tập ĐÃ công bố mà học viên thấy được qua MỌI lớp đang học và MỌI phiên của các lớp đó.
	// excludeClassIDs: bỏ bài của các lớp này (lớp của đối tác hết hạn phí sàn) ngay trong truy vấn để total khớp phân trang.
	GetVisibleToStudent(ctx context.Context, studentID uuid.UUID, excludeClassIDs []uuid.UUID, page, pageSize int) ([]model.Assignment, int64, error)
	// StudentActiveClassIDs: các lớp học viên đang học (nguồn của bài tập học viên thấy).
	StudentActiveClassIDs(ctx context.Context, studentID uuid.UUID) ([]uuid.UUID, error)
	Update(ctx context.Context, assignment *model.Assignment) error
	Delete(ctx context.Context, id uuid.UUID) error
	// DeleteIfNoSubmissions (QA4-T01): xoá mềm assignment chỉ khi chưa có bài nộp nào, trong MỘT câu lệnh (không có cửa
	// sổ giữa kiểm và xoá cho một bài nộp chen vào). deleted=false: không có dòng nào bị xoá (có bài nộp, hoặc không tồn tại).
	DeleteIfNoSubmissions(ctx context.Context, id uuid.UUID) (deleted bool, err error)
	Publish(ctx context.Context, id uuid.UUID) error
	Unpublish(ctx context.Context, id uuid.UUID) error
	CanManage(ctx context.Context, assignmentID, userID uuid.UUID) (bool, error)
	CanManageTarget(ctx context.Context, sessionID, classID *uuid.UUID, userID uuid.UUID) (bool, error)
	// ClassAssignmentCounts: sĩ số / đã nộp / cần chấm của nhiều bài trong lớp, một truy vấn (assignment_repository_class_counts.go).
	ClassAssignmentCounts(ctx context.Context, classID uuid.UUID, assignmentIDs []uuid.UUID) (map[uuid.UUID]AssignmentClassCounts, error)
}

type AssignmentRepository struct {
	db *gorm.DB
}

func NewAssignmentRepository(db *gorm.DB) *AssignmentRepository {
	return &AssignmentRepository{db: db}
}

// Create inserts the assignment. GORM leaves zero values of columns with a `default:` tag out of the
// INSERT, so an explicit 0 (grace period, late penalty, max late days) or false would become the column
// default: those settings are written again as given, in the same transaction.
func (r *AssignmentRepository) Create(ctx context.Context, assignment *model.Assignment) error {
	// Captured before the INSERT: GORM writes the column defaults it got back into the struct.
	given := map[string]interface{}{
		"allow_late_submission": assignment.AllowLateSubmission,
		"late_penalty_percent":  assignment.LatePenaltyPercent,
		"max_late_days":         assignment.MaxLateDays,
		"grace_period_minutes":  assignment.GracePeriodMinutes,
	}
	allow, penalty, days, grace := assignment.AllowLateSubmission, assignment.LatePenaltyPercent, assignment.MaxLateDays, assignment.GracePeriodMinutes
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(assignment).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.Assignment{}).Where("id = ?", assignment.ID).UpdateColumns(given).Error; err != nil {
			return err
		}
		assignment.AllowLateSubmission, assignment.LatePenaltyPercent, assignment.MaxLateDays, assignment.GracePeriodMinutes = allow, penalty, days, grace
		return nil
	})
}

func (r *AssignmentRepository) GetByID(ctx context.Context, id uuid.UUID) (*model.Assignment, error) {
	var assignment model.Assignment
	err := r.db.WithContext(ctx).First(&assignment, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &assignment, nil
}

func (r *AssignmentRepository) GetByIDWithSession(ctx context.Context, id uuid.UUID) (*model.Assignment, error) {
	var assignment model.Assignment
	err := r.db.WithContext(ctx).
		Preload("Session").
		First(&assignment, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &assignment, nil
}

func (r *AssignmentRepository) GetByIDWithTestCases(ctx context.Context, id uuid.UUID) (*model.Assignment, error) {
	var assignment model.Assignment
	err := r.db.WithContext(ctx).
		Preload("TestCases", func(db *gorm.DB) *gorm.DB {
			return db.Order("display_order ASC")
		}).
		First(&assignment, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &assignment, nil
}

// publishedOnly (S3): người không quản lý phiên chỉ được thấy assignment đã publish, bản nháp là của giảng viên.
func (r *AssignmentRepository) GetBySession(ctx context.Context, sessionID uuid.UUID, page, pageSize int, publishedOnly bool) ([]model.Assignment, int64, error) {
	var assignments []model.Assignment
	var total int64

	query := r.db.WithContext(ctx).Model(&model.Assignment{}).Where("session_id = ?", sessionID)
	if publishedOnly {
		query = query.Where("is_published = ?", true)
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	err := utils.ApplyPagination(query, page, pageSize).
		Order("created_at DESC").
		Find(&assignments).Error

	return assignments, total, err
}

// GetByClass liệt kê bài tập gắn trực tiếp vào lớp (assignments.class_id), mới nhất trước.
func (r *AssignmentRepository) GetByClass(ctx context.Context, classID uuid.UUID, page, pageSize int, publishedOnly bool) ([]model.Assignment, int64, error) {
	var assignments []model.Assignment
	var total int64

	query := r.db.WithContext(ctx).Model(&model.Assignment{}).Where("class_id = ?", classID)
	if publishedOnly {
		query = query.Where("is_published = ?", true)
	}
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	err := utils.ApplyPagination(query, page, pageSize).
		Order("created_at DESC").
		Find(&assignments).Error
	return assignments, total, err
}

// buildStudentVisibleAssignmentsQuery (QA7-S7-09, C16): cùng định nghĩa "thành viên lớp" với LivestreamRepository.GetAll và
// ClassRepository.IsUserRelatedToClass (StudentClassActiveCondition), nên một học viên đã nghỉ lớp không còn thấy bài của lớp đó.
// Bài của PHIÊN: phiên thuộc lớp đang học và người này chưa bị đuổi khỏi phiên (như EnsureSessionMember). Bài của LỚP: class_id
// là lớp đang học. Bản nháp không bao giờ lộ. Tách khỏi phần đếm/phân trang để test DryRun gọi đúng hàm sản xuất.
func buildStudentVisibleAssignmentsQuery(db *gorm.DB, studentID uuid.UUID) *gorm.DB {
	activeClasses := "SELECT class_id FROM student_classes WHERE student_id = ? AND " + StudentClassActiveCondition
	return db.Model(&model.Assignment{}).
		Where("assignments.is_published = ?", true).
		Where("(assignments.class_id IN ("+activeClasses+") OR assignments.session_id IN ("+
			"SELECT s.id FROM livestream_sessions s WHERE s.deleted_at IS NULL AND s.class_id IN ("+activeClasses+") "+
			"AND NOT EXISTS (SELECT 1 FROM participants p WHERE p.session_id = s.id AND p.user_id = ? AND p.is_kicked = true AND p.deleted_at IS NULL)))",
			studentID, studentID, studentID)
}

func (r *AssignmentRepository) GetVisibleToStudent(ctx context.Context, studentID uuid.UUID, excludeClassIDs []uuid.UUID, page, pageSize int) ([]model.Assignment, int64, error) {
	var assignments []model.Assignment
	var total int64

	query := buildStudentVisibleAssignmentsQuery(r.db.WithContext(ctx), studentID)
	if len(excludeClassIDs) > 0 {
		query = query.Where("COALESCE(assignments.class_id, (SELECT ls.class_id FROM livestream_sessions ls WHERE ls.id = assignments.session_id)) NOT IN ?", excludeClassIDs)
	}
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	// id làm tie-breaker: bài cùng created_at không được nhảy trang giữa hai lần gọi.
	// Nạp lớp (trực tiếp, hoặc lớp của phiên) để danh sách trả được class_name/course_id mà không thêm request.
	err := utils.ApplyPagination(query, page, pageSize).
		Preload("Class.Course").Preload("Session.Class.Course").Preload("Session.Course").
		Order("assignments.created_at DESC, assignments.id DESC").
		Find(&assignments).Error
	return assignments, total, err
}

func (r *AssignmentRepository) StudentActiveClassIDs(ctx context.Context, studentID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := r.db.WithContext(ctx).Raw("SELECT class_id FROM student_classes WHERE student_id = ? AND "+StudentClassActiveCondition, studentID).
		Scan(&ids).Error
	return ids, err
}

func (r *AssignmentRepository) GetPublishedBySession(ctx context.Context, sessionID uuid.UUID) ([]model.Assignment, error) {
	var assignments []model.Assignment
	err := r.db.WithContext(ctx).
		Where("session_id = ? AND is_published = ?", sessionID, true).
		Order("published_at DESC").
		Find(&assignments).Error
	return assignments, err
}

func (r *AssignmentRepository) Update(ctx context.Context, assignment *model.Assignment) error {
	return r.db.WithContext(ctx).Save(assignment).Error
}

func (r *AssignmentRepository) Delete(ctx context.Context, id uuid.UUID) error {
	return r.db.WithContext(ctx).Delete(&model.Assignment{}, "id = ?", id).Error
}

func (r *AssignmentRepository) DeleteIfNoSubmissions(ctx context.Context, id uuid.UUID) (bool, error) {
	res := r.db.WithContext(ctx).Exec(`UPDATE assignments SET deleted_at = now()
		WHERE id = ? AND deleted_at IS NULL
		  AND NOT EXISTS (SELECT 1 FROM submissions WHERE assignment_id = ? AND deleted_at IS NULL)`, id, id)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

func (r *AssignmentRepository) Publish(ctx context.Context, id uuid.UUID) error {
	return r.db.WithContext(ctx).
		Model(&model.Assignment{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"is_published": true,
			"published_at": gorm.Expr("CURRENT_TIMESTAMP"),
		}).Error
}

func (r *AssignmentRepository) Unpublish(ctx context.Context, id uuid.UUID) error {
	return r.db.WithContext(ctx).
		Model(&model.Assignment{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"is_published": false,
			"published_at": nil,
		}).Error
}

type TestCaseRepositoryInterface interface {
	Create(ctx context.Context, testCase *model.TestCase) error
	CreateBatch(ctx context.Context, testCases []model.TestCase) error
	GetByAssignment(ctx context.Context, assignmentID uuid.UUID) ([]model.TestCase, error)
	GetNonHiddenByAssignment(ctx context.Context, assignmentID uuid.UUID) ([]model.TestCase, error)
	DeleteFromAssignment(ctx context.Context, assignmentID, id uuid.UUID) error
	// GetFromAssignment: test case id của đúng assignmentID (nil nếu không có / thuộc bài khác).
	GetFromAssignment(ctx context.Context, assignmentID, id uuid.UUID) (*model.TestCase, error)
	// UpdateContent: ghi input / expected_output / is_hidden / display_order của test case (giới hạn trong assignment_id) và
	// trả dòng mới đọc lại (updated_at đúng); nil khi không có dòng nào được ghi (test case đã bị xoá / thuộc bài khác).
	UpdateContent(ctx context.Context, testCase *model.TestCase) (*model.TestCase, error)
	DeleteByAssignment(ctx context.Context, assignmentID uuid.UUID) error
}

type TestCaseRepository struct {
	db *gorm.DB
}

func NewTestCaseRepository(db *gorm.DB) *TestCaseRepository {
	return &TestCaseRepository{db: db}
}

func (r *TestCaseRepository) Create(ctx context.Context, testCase *model.TestCase) error {
	return r.db.WithContext(ctx).Create(testCase).Error
}

func (r *TestCaseRepository) CreateBatch(ctx context.Context, testCases []model.TestCase) error {
	if len(testCases) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Create(&testCases).Error
}

func (r *TestCaseRepository) GetByAssignment(ctx context.Context, assignmentID uuid.UUID) ([]model.TestCase, error) {
	var testCases []model.TestCase
	err := r.db.WithContext(ctx).
		Where("assignment_id = ?", assignmentID).
		Order("display_order ASC").
		Find(&testCases).Error
	return testCases, err
}

func (r *TestCaseRepository) GetNonHiddenByAssignment(ctx context.Context, assignmentID uuid.UUID) ([]model.TestCase, error) {
	var testCases []model.TestCase
	err := r.db.WithContext(ctx).
		Where("assignment_id = ? AND is_hidden = ?", assignmentID, false).
		Order("display_order ASC").
		Find(&testCases).Error
	return testCases, err
}

// DeleteFromAssignment chỉ xoá test case NẾU nó thuộc đúng assignment (S2): trước đây route
// DELETE /assignments/:id/testcases/:tcId bỏ qua :id nên xoá được test case của assignment khác.
func (r *TestCaseRepository) DeleteFromAssignment(ctx context.Context, assignmentID, id uuid.UUID) error {
	return r.db.WithContext(ctx).Delete(&model.TestCase{}, "id = ? AND assignment_id = ?", id, assignmentID).Error
}

func (r *TestCaseRepository) GetFromAssignment(ctx context.Context, assignmentID, id uuid.UUID) (*model.TestCase, error) {
	var tc model.TestCase
	err := r.db.WithContext(ctx).Where("id = ? AND assignment_id = ?", id, assignmentID).Limit(1).Find(&tc).Error
	if err != nil || tc.ID == uuid.Nil {
		return nil, err
	}
	return &tc, nil
}

func (r *TestCaseRepository) UpdateContent(ctx context.Context, tc *model.TestCase) (*model.TestCase, error) {
	res := r.db.WithContext(ctx).Model(&model.TestCase{}).Where("id = ? AND assignment_id = ?", tc.ID, tc.AssignmentID).
		Updates(map[string]interface{}{"input": tc.Input, "expected_output": tc.ExpectedOutput, "is_hidden": tc.IsHidden,
			"display_order": tc.DisplayOrder})
	if res.Error != nil || res.RowsAffected == 0 {
		return nil, res.Error
	}
	return r.GetFromAssignment(ctx, tc.AssignmentID, tc.ID)
}

func (r *TestCaseRepository) DeleteByAssignment(ctx context.Context, assignmentID uuid.UUID) error {
	return r.db.WithContext(ctx).Where("assignment_id = ?", assignmentID).Delete(&model.TestCase{}).Error
}

// assignmentOwnerJoinsAndCheck là phần SQL DÙNG CHUNG cho "ai là chủ": CanManage (assignment đã
// tồn tại, nguồn = bảng assignments) và CanManageTarget (assignment CHƯA tồn tại, nguồn = cặp
// session_id/class_id người gọi định gắn vào). Tách chung để hai đường không thể lệch định nghĩa
// "chủ" — lệch chính là cách một người tạo được assignment mà sau đó không sửa được, hoặc ngược
// lại tạo được assignment vào phiên của người khác.
// Nguồn phải có hai cột a.session_id và a.class_id.
const assignmentOwnerJoinsAndCheck = `
    LEFT JOIN livestream_sessions ls ON ls.id = a.session_id AND ls.deleted_at IS NULL
    LEFT JOIN classes c ON c.id = COALESCE(a.class_id, ls.class_id) AND c.deleted_at IS NULL
    LEFT JOIN courses co ON co.id = COALESCE(c.course_id, ls.course_id) AND co.deleted_at IS NULL
   WHERE %s
     AND (ls.host_id = @uid
          OR co.instructor_id = @uid
          OR EXISTS (SELECT 1 FROM teacher_classes tc WHERE tc.class_id = c.id AND tc.teacher_id = @uid))`

// CanManage (S2): true khi userID là "chủ" của assignment — dùng để quyết định ai được xem test
// case ẩn và ai được sửa. Chủ = (a) host của phiên livestream gắn assignment, (b) giảng viên
// được gán vào lớp (teacher_classes) của assignment/phiên, hoặc (c) giảng viên chủ khoá học của
// lớp/phiên đó. Một câu SQL duy nhất vì assignment có hai nguồn sở hữu loại trừ nhau (SessionID
// live coding, ClassID bài tập về nhà) và đi qua các bảng khác nhau (livestream_sessions, classes,
// courses); cố tình KHÔNG dùng ScheduleRepository.TeacherCanManageSession vì hàm đó tra bảng
// class_sessions còn assignment.session_id trỏ tới livestream_sessions.
func (r *AssignmentRepository) CanManage(ctx context.Context, assignmentID, userID uuid.UUID) (bool, error) {
	var ok bool
	err := r.db.WithContext(ctx).Raw(
		"SELECT EXISTS (SELECT 1 FROM assignments a"+
			fmt.Sprintf(assignmentOwnerJoinsAndCheck, "a.id = @aid AND a.deleted_at IS NULL")+")",
		sql.Named("aid", assignmentID), sql.Named("uid", userID)).Scan(&ok).Error
	return ok, err
}

// CanManageTarget (S3): userID có phải chủ của MỘT nơi (phiên hoặc lớp) mà assignment mới định
// gắn vào không. Chỉ truyền một trong hai; nil nghĩa là "không gắn vào đó". Create gọi hàm này
// riêng cho từng nơi được nêu để không thể lách bằng cách trộn lớp của mình với phiên của người
// khác (COALESCE ở trên ưu tiên lớp, nên truyền cả hai vào một lần kiểm sẽ chỉ xét lớp).
func (r *AssignmentRepository) CanManageTarget(ctx context.Context, sessionID, classID *uuid.UUID, userID uuid.UUID) (bool, error) {
	var ok bool
	err := r.db.WithContext(ctx).Raw(
		"SELECT EXISTS (SELECT 1 FROM (SELECT CAST(@sid AS uuid) AS session_id, CAST(@cid AS uuid) AS class_id) a"+
			fmt.Sprintf(assignmentOwnerJoinsAndCheck, "(a.session_id IS NOT NULL OR a.class_id IS NOT NULL)")+")",
		sql.Named("sid", sessionID), sql.Named("cid", classID), sql.Named("uid", userID)).Scan(&ok).Error
	return ok, err
}

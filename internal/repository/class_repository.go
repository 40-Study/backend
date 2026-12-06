package repository

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/model"
	"study.com/v1/internal/utils"
)

type ClassRepositoryInterface interface {
	Create(ctx context.Context, class *model.Class) error
	// CreateWithPrimaryTeacher: tạo lớp và (khi teacherID != nil) gán người đó làm giảng viên chính trong CÙNG transaction.
	CreateWithPrimaryTeacher(ctx context.Context, class *model.Class, teacherID *uuid.UUID) error
	GetAll(ctx context.Context, page, pageSize int, keyword string, status string) ([]model.Class, int64, error)
	// GetAllVisible (W2-A): như GetAll nhưng chỉ lớp userID xem được: giảng viên lớp, người tạo, chủ khoá, học viên
	// ĐANG học, hoặc lớp thuộc một tổ chức trong managedOrgIDs (tổ chức người đó quản trị).
	GetAllVisible(ctx context.Context, userID uuid.UUID, managedOrgIDs []uuid.UUID, page, pageSize int, keyword, status string) ([]model.Class, int64, error)
	// ActiveOrgIDsOfUser: các tổ chức CHƯA xoá mà userID giữ ít nhất một org role active.
	ActiveOrgIDsOfUser(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error)
	GetByID(ctx context.Context, id uuid.UUID) (*model.Class, error)
	Update(ctx context.Context, class *model.Class) error
	Delete(ctx context.Context, id uuid.UUID, hardDelete bool) error
	Exists(ctx context.Context, id uuid.UUID) (bool, error)
	GetByCourseID(ctx context.Context, courseID uuid.UUID) ([]model.Class, error)
	// GetByOrganization (B-02): lớp thuộc một tổ chức, lọc theo từ khoá và trạng thái lớp (draft/active/archived; rỗng = tất cả).
	GetByOrganization(ctx context.Context, orgID uuid.UUID, page, pageSize int, keyword, classStatus string) ([]model.Class, int64, error)

	// Class relationship checks
	TeacherClassExists(ctx context.Context, classID, teacherID uuid.UUID) (bool, error)
	StudentClassExists(ctx context.Context, classID, studentID uuid.UUID) (bool, error)
	// ActiveStudentSummary: số học viên đang học (status active) của lớp và bao nhiêu người trong đó đã thanh toán khoá của lớp.
	ActiveStudentSummary(ctx context.Context, classID uuid.UUID) (active, paid int64, err error)
	// StudentPaidForCourse: học viên có đơn đã thanh toán (completed, giá cuối > 0) cho khoá này — chặn gỡ khỏi lớp.
	StudentPaidForCourse(ctx context.Context, studentID, courseID uuid.UUID) (bool, error)
	// FindCourseClassConflict: học viên đang học lớp classID mà cũng đang học một lớp KHÁC của khoá courseID (luật một học viên
	// một lớp mỗi khoá). nil = không có. Dùng khi đổi khoá của lớp.
	FindCourseClassConflict(ctx context.Context, classID, courseID uuid.UUID) (*CourseClassConflict, error)
	IsUserRelatedToClass(ctx context.Context, classID, userID uuid.UUID) (bool, error)
	// ActiveOrgMemberExists / OrganizationExists: kiểm tra khi tạo lớp trong một tổ chức.
	ActiveOrgMemberExists(ctx context.Context, userID, orgID uuid.UUID) (bool, error)
	OrganizationExists(ctx context.Context, orgID uuid.UUID) (bool, error)
	// OrganizationActive / ActiveOrgRoleNamedExists (GD0 B0b): tổ chức chưa xoá và đang hoạt động (service.orgAllows);
	// user giữ vai tên roleName active trong tổ chức đó (tạo lớp: ORG_TEACHER).
	OrganizationActive(ctx context.Context, orgID uuid.UUID) (bool, error)
	ActiveOrgRoleNamedExists(ctx context.Context, userID, orgID uuid.UUID, roleName string) (bool, error)
	// ActiveOrgMemberStrictExists (GD1 B1c): như ActiveOrgMemberExists nhưng chặt hơn — user còn hoạt động, bản gán và vai
	// active chưa xoá, tổ chức chưa xoá và đang hoạt động. Dùng cho giảng viên chính khi tạo lớp và chủ lớp theo created_by.
	ActiveOrgMemberStrictExists(ctx context.Context, userID, orgID uuid.UUID) (bool, error)

	// Teacher-Class
	AssignTeacher(ctx context.Context, tc *model.TeacherClass) error
	AssignTeachers(ctx context.Context, tcs []*model.TeacherClass) error
	RemoveTeacher(ctx context.Context, classID, teacherID uuid.UUID) error
	// GetTeacherRole: vai (primary/assistant) của giảng viên trong lớp; "" khi chưa được phân công.
	GetTeacherRole(ctx context.Context, classID, teacherID uuid.UUID) (string, error)
	// ListSubstituteSessionsInClass / ListSubstituteSessionsForLivestream: buổi chưa huỷ trong [from, to] (ngày) mà userID dạy thay
	// (không thuộc teacher_classes). Cửa sổ giờ chính xác do service quyết định (substitute_access_window.go).
	ListSubstituteSessionsInClass(ctx context.Context, classID, userID uuid.UUID, from, to time.Time) ([]model.ClassSession, error)
	ListSubstituteSessionsForLivestream(ctx context.Context, livestreamSessionID, userID uuid.UUID, from, to time.Time) ([]model.ClassSession, error)
	// GetPrimaryTeacherID: giảng viên chính hiện tại của lớp; nil khi lớp chưa có.
	GetPrimaryTeacherID(ctx context.Context, classID uuid.UUID) (*uuid.UUID, error)
	// SwapPrimaryTeacher đặt teacherID làm giảng viên chính và hạ giảng viên chính cũ (nếu có) xuống trợ giảng trong MỘT transaction.
	SwapPrimaryTeacher(ctx context.Context, classID, teacherID uuid.UUID) error
	// CountOtherPrimaryTeachers: số giảng viên chính của lớp không kể teacherID (dữ liệu cũ có thể có nhiều hơn một).
	CountOtherPrimaryTeachers(ctx context.Context, classID, teacherID uuid.UUID) (int64, error)
	// SetTeacherRole đổi vai một giảng viên của lớp, không hoán vai; false khi giảng viên không thuộc lớp.
	SetTeacherRole(ctx context.Context, classID, teacherID uuid.UUID, role string) (bool, error)
	GetTeachers(ctx context.Context, classID uuid.UUID, page, pageSize int) ([]model.TeacherClass, int64, error)
	GetTeacherCount(ctx context.Context, classID uuid.UUID) (int64, error)

	// Student-Class
	EnrollStudent(ctx context.Context, sc *model.StudentClass) error
	EnrollStudentWithLock(ctx context.Context, sc *model.StudentClass, maxStudents *int) error
	RemoveStudent(ctx context.Context, classID, studentID uuid.UUID) error
	GetStudents(ctx context.Context, classID uuid.UUID, page, pageSize int) ([]model.StudentClass, int64, error)
	GetStudentCount(ctx context.Context, classID uuid.UUID) (int64, error)
	GetClassesByTeacher(ctx context.Context, teacherID uuid.UUID) ([]model.Class, error)

	// Danh sách lớp của tôi (class_repository_my_classes.go): dữ kiện quyền theo lô, lớp dạy thay, đọc nhiều lớp.
	ClassAccessFactsForUser(ctx context.Context, userID uuid.UUID, classIDs []uuid.UUID) (map[uuid.UUID]ClassAccessFacts, error)
	ListSubstituteOnlySessionsSince(ctx context.Context, userID uuid.UUID, from time.Time) ([]model.ClassSession, error)
	GetByIDs(ctx context.Context, ids []uuid.UUID) ([]model.Class, error)
}

type ClassRepository struct {
	db *gorm.DB
}

func NewClassRepository(db *gorm.DB) *ClassRepository {
	return &ClassRepository{db: db}
}

func (r *ClassRepository) Create(ctx context.Context, class *model.Class) error {
	return r.db.WithContext(ctx).Create(class).Error
}

// CreateWithPrimaryTeacher — xem comment interface. Lớp không có giảng viên không hiện trong GET /classes/me (liệt kê
// theo teacher_classes), nên gán người tạo ở đây chứ không để hai bước tách rời có thể chỉ xong một nửa.
func (r *ClassRepository) CreateWithPrimaryTeacher(ctx context.Context, class *model.Class, teacherID *uuid.UUID) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(class).Error; err != nil {
			return err
		}
		if teacherID == nil {
			return nil
		}
		return tx.Create(&model.TeacherClass{ID: uuid.New(), TeacherID: *teacherID, ClassID: class.ID, Role: "primary"}).Error
	})
}

func (r *ClassRepository) GetAll(ctx context.Context, page, pageSize int, keyword string, status string) ([]model.Class, int64, error) {
	var classes []model.Class
	var total int64

	query := r.db.WithContext(ctx).Model(&model.Class{})
	query = utils.ApplySoftDeleteStatus(query, status)
	query = utils.ApplyKeywordSearch(query, keyword, "classes.name", "classes.description")

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if err := utils.ApplyPagination(query, page, pageSize).
		Order("classes.created_at DESC").
		Find(&classes).Error; err != nil {
		return nil, 0, err
	}

	return classes, total, nil
}

func (r *ClassRepository) GetAllVisible(ctx context.Context, userID uuid.UUID, managedOrgIDs []uuid.UUID, page, pageSize int, keyword, status string) ([]model.Class, int64, error) {
	var classes []model.Class
	var total int64

	visible := `(classes.created_by = @u
		OR EXISTS (SELECT 1 FROM teacher_classes tc WHERE tc.class_id = classes.id AND tc.teacher_id = @u)
		OR EXISTS (SELECT 1 FROM courses c WHERE c.id = classes.course_id AND c.instructor_id = @u)
		OR EXISTS (SELECT 1 FROM student_classes sc WHERE sc.class_id = classes.id AND sc.student_id = @u AND ` + StudentClassActiveCondition + `)`
	args := map[string]interface{}{"u": userID}
	if len(managedOrgIDs) > 0 {
		visible += ` OR classes.organization_id IN @orgs`
		args["orgs"] = managedOrgIDs
	}
	visible += `)`

	query := r.db.WithContext(ctx).Model(&model.Class{}).Where(visible, args)
	query = utils.ApplySoftDeleteStatus(query, status)
	query = utils.ApplyKeywordSearch(query, keyword, "classes.name", "classes.description")
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err := utils.ApplyPagination(query, page, pageSize).Order("classes.created_at DESC").Find(&classes).Error; err != nil {
		return nil, 0, err
	}
	return classes, total, nil
}

func (r *ClassRepository) ActiveOrgIDsOfUser(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := r.db.WithContext(ctx).Model(&model.UserOrganizationRole{}).
		Joins("JOIN organizations ON organizations.id = user_organization_roles.organization_id AND organizations.deleted_at IS NULL").
		Where("user_organization_roles.user_id = ? AND user_organization_roles.status = ?", userID, model.UserOrgRoleStatusActive).
		Distinct().Pluck("user_organization_roles.organization_id", &ids).Error
	return ids, err
}

func (r *ClassRepository) GetByOrganization(ctx context.Context, orgID uuid.UUID, page, pageSize int, keyword, classStatus string) ([]model.Class, int64, error) {
	var classes []model.Class
	var total int64

	query := r.db.WithContext(ctx).Model(&model.Class{}).Where("classes.organization_id = ?", orgID)
	if classStatus != "" {
		query = query.Where("classes.status = ?", classStatus)
	}
	query = utils.ApplyKeywordSearch(query, keyword, "classes.name", "classes.description")

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err := utils.ApplyPagination(query, page, pageSize).
		Order("classes.created_at DESC").
		Find(&classes).Error; err != nil {
		return nil, 0, err
	}
	return classes, total, nil
}

func (r *ClassRepository) GetByID(ctx context.Context, id uuid.UUID) (*model.Class, error) {
	var class model.Class
	err := r.db.WithContext(ctx).Where("id = ?", id).First(&class).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &class, nil
}

func (r *ClassRepository) Update(ctx context.Context, class *model.Class) error {
	return r.db.WithContext(ctx).Save(class).Error
}

func (r *ClassRepository) Delete(ctx context.Context, id uuid.UUID, hardDelete bool) error {
	if hardDelete {
		return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := tx.Where("class_id = ?", id).Delete(&model.TeacherClass{}).Error; err != nil {
				return err
			}
			if err := tx.Where("class_id = ?", id).Delete(&model.StudentClass{}).Error; err != nil {
				return err
			}
			if err := tx.Where("class_id = ?", id).Delete(&model.ClassLessonContent{}).Error; err != nil {
				return err
			}
			if err := tx.Where("class_id = ?", id).Delete(&model.Attendance{}).Error; err != nil {
				return err
			}
			return tx.Unscoped().Delete(&model.Class{}, "id = ?", id).Error
		})
	}
	return r.db.WithContext(ctx).Delete(&model.Class{}, "id = ?", id).Error
}

func (r *ClassRepository) Exists(ctx context.Context, id uuid.UUID) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&model.Class{}).Where("id = ?", id).Count(&count).Error
	return count > 0, err
}

func (r *ClassRepository) GetByCourseID(ctx context.Context, courseID uuid.UUID) ([]model.Class, error) {
	var classes []model.Class
	err := r.db.WithContext(ctx).
		Where("course_id = ?", courseID).
		Order("created_at DESC").
		Find(&classes).Error
	return classes, err
}

// Class relationship checks

func (r *ClassRepository) TeacherClassExists(ctx context.Context, classID, teacherID uuid.UUID) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).
		Model(&model.TeacherClass{}).
		Where("class_id = ? AND teacher_id = ?", classID, teacherID).
		Count(&count).Error
	return count > 0, err
}

// StudentClassActiveCondition (D6, issue #58 review vòng 3): "thành viên lớp" (dùng để vào phiên
// livestream/đọc-gửi chat) CHỈ tính học sinh đang HOẠT ĐỘNG trong lớp — status 'dropped'/
// 'completed'/'pending' (model.StudentClass) không còn là thành viên. Dữ liệu cũ trước khi cột có
// default 'active' có thể mang status rỗng/NULL — coi là active (không tự động loại học sinh cũ
// ra khỏi lớp họ đang học chỉ vì thiếu dữ liệu). Dùng chung ở StudentClassExists,
// IsUserRelatedToClass, và LivestreamRepository.GetAll (F-1) để tránh 3 nơi định nghĩa "active"
// khác nhau (xem R2-9: hai định nghĩa "thành viên phiên" đã tồn tại song song, thêm nơi thứ ba tự
// định nghĩa lại là chính cách chúng lệch nhau lặng lẽ).
const StudentClassActiveCondition = "(status = 'active' OR status = '' OR status IS NULL)"

// buildStudentClassExistsQuery (D6/R2-7, issue #58 review vòng 3): tách phần XÂY câu Count ra
// khỏi phần đọc .Error, để test DryRun (class_repository_authz_test.go) gọi được ĐÚNG hàm sản
// xuất thật thay vì hand-roll lại câu query trong test — xoá/sửa sai điều kiện lọc status ở đây
// sẽ làm test đỏ, theo đúng pattern buildRestoreAndReactivateQuery (enrollment_repository.go).
func buildStudentClassExistsQuery(db *gorm.DB, classID, studentID uuid.UUID, count *int64) *gorm.DB {
	return db.Model(&model.StudentClass{}).
		Where("class_id = ? AND student_id = ? AND "+StudentClassActiveCondition, classID, studentID).
		Count(count)
}

func (r *ClassRepository) StudentClassExists(ctx context.Context, classID, studentID uuid.UUID) (bool, error) {
	var count int64
	tx := buildStudentClassExistsQuery(r.db.WithContext(ctx), classID, studentID, &count)
	return count > 0, tx.Error
}

// StudentPaidForCourse: có đơn completed của chính học viên (orders.user_id luôn là người được ghi danh, kể cả khi phụ huynh
// mua hộ) với một dòng của khoá này có giá cuối > 0. Đơn miễn phí (0 đồng) không tính là đã trả tiền.
func (r *ClassRepository) StudentPaidForCourse(ctx context.Context, studentID, courseID uuid.UUID) (bool, error) {
	var paid bool
	err := r.db.WithContext(ctx).Raw(`
		SELECT EXISTS (
			SELECT 1 FROM orders o JOIN order_items oi ON oi.order_id = o.id
			WHERE o.user_id = ? AND o.status = 'completed' AND oi.course_id = ? AND oi.final_price > 0
		)`, studentID, courseID).Scan(&paid).Error
	return paid, err
}

// ActiveStudentSummary: đếm học viên active của lớp; "đã thanh toán" cùng luật StudentPaidForCourse (đơn completed của chính học
// viên, dòng của khoá của lớp có giá cuối > 0). Lớp không gắn khoá thì không ai tính là đã thanh toán.
func (r *ClassRepository) ActiveStudentSummary(ctx context.Context, classID uuid.UUID) (active, paid int64, err error) {
	var row struct{ Active, Paid int64 }
	err = r.db.WithContext(ctx).Raw(`
		SELECT count(*) AS active,
		       count(*) FILTER (WHERE EXISTS (
		           SELECT 1 FROM orders o JOIN order_items oi ON oi.order_id = o.id
		           WHERE o.user_id = sc.student_id AND o.status = 'completed' AND oi.course_id = c.course_id AND oi.final_price > 0
		       )) AS paid
		FROM student_classes sc JOIN classes c ON c.id = sc.class_id
		WHERE sc.class_id = ? AND sc.status = 'active'`, classID).Scan(&row).Error
	return row.Active, row.Paid, err
}

// buildIsUserRelatedToClassQuery (D6/R2-7, cùng lý do với buildStudentClassExistsQuery ở trên).
func buildIsUserRelatedToClassQuery(db *gorm.DB, classID, userID uuid.UUID, exists *bool) *gorm.DB {
	return db.Raw(`
		SELECT EXISTS(
			SELECT 1 FROM teacher_classes WHERE class_id = ? AND teacher_id = ?
			UNION
			SELECT 1 FROM student_classes WHERE class_id = ? AND student_id = ? AND `+StudentClassActiveCondition+`
			UNION
			SELECT 1 FROM classes c JOIN courses co ON co.id = c.course_id
				WHERE c.id = ? AND co.instructor_id = ?
		)
	`, classID, userID, classID, userID, classID, userID).Scan(exists)
}

// IsUserRelatedToClass (F-8, issue #58 review vòng 2): gộp GV lớp / học sinh lớp / instructor
// khoá chứa lớp vào MỘT truy vấn thay vì 3 lời gọi riêng (TeacherClassExists + StudentClassExists
// + course.GetByID) — dùng cho đường kiểm quyền NÓNG (EnsureSessionMember, chạy trên mỗi tin
// nhắn chat/sự kiện bảng trắng), nơi chỉ cần biết CÓ/KHÔNG, không cần phân biệt vai trò chính
// xác như resolveJoinRole.
func (r *ClassRepository) IsUserRelatedToClass(ctx context.Context, classID, userID uuid.UUID) (bool, error) {
	var exists bool
	tx := buildIsUserRelatedToClassQuery(r.db.WithContext(ctx), classID, userID, &exists)
	return exists, tx.Error
}

// ActiveOrgMemberExists: userID đang giữ ít nhất một org role ACTIVE trong tổ chức orgID, và tổ chức CHƯA bị xoá
// mềm. Xoá mềm (DeleteOrganization mặc định) không chạy FK SET NULL và không gỡ user_organization_roles, nên nếu
// không join organizations thì chủ cũ vẫn tạo được lớp vào tổ chức đã xoá.
func (r *ClassRepository) ActiveOrgMemberExists(ctx context.Context, userID, orgID uuid.UUID) (bool, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.UserOrganizationRole{}).
		Joins("JOIN organizations ON organizations.id = user_organization_roles.organization_id AND organizations.deleted_at IS NULL").
		Where("user_organization_roles.user_id = ? AND user_organization_roles.organization_id = ? AND user_organization_roles.status = ?",
			userID, orgID, model.UserOrgRoleStatusActive).
		Count(&n).Error
	return n > 0, err
}

func (r *ClassRepository) OrganizationExists(ctx context.Context, orgID uuid.UUID) (bool, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.Organization{}).Where("id = ?", orgID).Count(&n).Error
	return n > 0, err
}

// OrganizationActive: tổ chức chưa xoá mềm và status = active. Tổ chức bị đình chỉ không cấp quyền tổ chức nào.
func (r *ClassRepository) OrganizationActive(ctx context.Context, orgID uuid.UUID) (bool, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.Organization{}).
		Where("id = ? AND status = ?", orgID, model.OrganizationStatusActive).Count(&n).Error
	return n > 0, err
}

// ActiveOrgRoleNamedExists: userID giữ vai TÊN roleName (role active, chưa xoá, thuộc chính tổ chức) qua bản gán active, trong
// tổ chức orgID chưa xoá và đang hoạt động.
func (r *ClassRepository) ActiveOrgRoleNamedExists(ctx context.Context, userID, orgID uuid.UUID, roleName string) (bool, error) {
	var ok bool
	err := r.db.WithContext(ctx).Raw(`SELECT EXISTS (
  SELECT 1 FROM user_organization_roles uor
  JOIN roles r ON r.id = uor.role_id AND r.deleted_at IS NULL AND r.status = ? AND r.name = ?
              AND r.organization_id = uor.organization_id
  JOIN organizations o ON o.id = uor.organization_id AND o.deleted_at IS NULL AND o.status = ?
  WHERE uor.user_id = ? AND uor.organization_id = ? AND uor.status = ? AND uor.deleted_at IS NULL)`,
		model.RoleStatusActive, roleName, model.OrganizationStatusActive, userID, orgID, model.UserOrgRoleStatusActive).Scan(&ok).Error
	return ok, err
}

// ActiveOrgMemberStrictExists: xem ClassRepositoryInterface.
func (r *ClassRepository) ActiveOrgMemberStrictExists(ctx context.Context, userID, orgID uuid.UUID) (bool, error) {
	var ok bool
	err := r.db.WithContext(ctx).Raw(`SELECT EXISTS (
  SELECT 1 FROM user_organization_roles uor
  JOIN users u ON u.id = uor.user_id AND u.deleted_at IS NULL AND u.is_active
  JOIN roles r ON r.id = uor.role_id AND r.deleted_at IS NULL AND r.status = ? AND r.organization_id = uor.organization_id
  JOIN organizations o ON o.id = uor.organization_id AND o.deleted_at IS NULL AND o.status = ?
  WHERE uor.user_id = ? AND uor.organization_id = ? AND uor.status = ? AND uor.deleted_at IS NULL)`,
		model.RoleStatusActive, model.OrganizationStatusActive, userID, orgID, model.UserOrgRoleStatusActive).Scan(&ok).Error
	return ok, err
}

// Teacher-Class

func (r *ClassRepository) AssignTeacher(ctx context.Context, tc *model.TeacherClass) error {
	return r.db.WithContext(ctx).Create(tc).Error
}

func (r *ClassRepository) AssignTeachers(ctx context.Context, tcs []*model.TeacherClass) error {
	if len(tcs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Create(&tcs).Error
}

// RemoveTeacher gỡ giảng viên khỏi lớp. Gỡ giảng viên chính thì ghi trước người dạy của các buổi đã dạy chưa ghi (class_sessions.taught_by)
// cho người đó, để bảng công không mất công của họ hoặc chuyển sang người chính mới.
func (r *ClassRepository) RemoveTeacher(ctx context.Context, classID, teacherID uuid.UUID) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var primary int64
		if err := tx.Model(&model.TeacherClass{}).
			Where("class_id = ? AND teacher_id = ? AND role = ?", classID, teacherID, TeacherRolePrimary).Count(&primary).Error; err != nil {
			return err
		}
		if primary > 0 {
			if err := stampPastSessionsTaughtBy(tx, classID); err != nil {
				return err
			}
		}
		return tx.Where("class_id = ? AND teacher_id = ?", classID, teacherID).Delete(&model.TeacherClass{}).Error
	})
}

func (r *ClassRepository) GetTeachers(ctx context.Context, classID uuid.UUID, page, pageSize int) ([]model.TeacherClass, int64, error) {
	var teachers []model.TeacherClass
	var total int64

	query := r.db.WithContext(ctx).Model(&model.TeacherClass{}).Where("class_id = ?", classID)

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	err := r.db.WithContext(ctx).
		Preload("Teacher").
		Where("class_id = ?", classID).
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Order("assigned_at DESC").
		Find(&teachers).Error

	return teachers, total, err
}

func (r *ClassRepository) GetTeacherCount(ctx context.Context, classID uuid.UUID) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&model.TeacherClass{}).Where("class_id = ?", classID).Count(&count).Error
	return count, err
}

// Student-Class

// ErrStudentInOtherCourseClass: học viên đã học một lớp khác của cùng khoá (một học viên một lớp mỗi khoá). Mang lớp hiện tại để
// báo cho người thêm.
type ErrStudentInOtherCourseClass struct {
	CourseID  uuid.UUID
	ClassID   uuid.UUID
	ClassName string
}

func (e *ErrStudentInOtherCourseClass) Error() string {
	return "student already belongs to another class of this course: " + e.ClassName
}

// CourseClassConflict: một học viên của lớp đang bị đổi khoá và lớp khác của khoá đích mà họ đang học.
type CourseClassConflict struct {
	StudentID uuid.UUID
	ClassID   uuid.UUID
	ClassName string
}

// memberClassesInCourse: SSOT của "các lớp của khoá courseID mà userID đang học" (đọc qua db, có thể là transaction).
func memberClassesInCourse(db *gorm.DB, userID, courseID uuid.UUID) ([]model.Class, error) {
	var out []model.Class
	err := db.Table("classes AS c").
		Select("c.*").
		Joins("JOIN student_classes sc ON sc.class_id = c.id").
		Where("c.deleted_at IS NULL AND c.course_id = ? AND sc.student_id = ? AND "+
			"(sc.status = 'active' OR sc.status = '' OR sc.status IS NULL)", courseID, userID).
		Order("sc.enrolled_at DESC, sc.created_at DESC, c.id ASC").
		Scan(&out).Error
	return out, err
}

func (r *ClassRepository) FindCourseClassConflict(ctx context.Context, classID, courseID uuid.UUID) (*CourseClassConflict, error) {
	var rows []CourseClassConflict
	err := r.db.WithContext(ctx).Raw(`SELECT mine.student_id AS student_id, c.id AS class_id, c.name AS class_name
		FROM student_classes mine
		JOIN student_classes other ON other.student_id = mine.student_id AND other.class_id <> mine.class_id
		JOIN classes c ON c.id = other.class_id AND c.deleted_at IS NULL AND c.course_id = ?
		WHERE mine.class_id = ?
		  AND (mine.status = 'active' OR mine.status = '' OR mine.status IS NULL)
		  AND (other.status = 'active' OR other.status = '' OR other.status IS NULL)
		ORDER BY mine.student_id, c.id LIMIT 1`, courseID, classID).Scan(&rows).Error
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

func (r *ClassRepository) EnrollStudent(ctx context.Context, sc *model.StudentClass) error {
	return r.db.WithContext(ctx).Create(sc).Error
}

// EnrollStudentWithLock enrolls a student with a transaction lock to prevent race conditions
// when checking MaxStudents limit. This ensures that concurrent enrollments don't exceed the limit.
func (r *ClassRepository) EnrollStudentWithLock(ctx context.Context, sc *model.StudentClass, maxStudents *int) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Lock the class row to prevent concurrent enrollments. (Trước đây dùng tuỳ chọn "gorm:query_option" của gorm v1:
		// gorm v2 bỏ qua nó nên KHÔNG có khoá hàng nào và hai lượt xếp lớp đồng thời cùng thấy còn chỗ.)
		var class model.Class
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", sc.ClassID).First(&class).Error; err != nil {
			return err
		}

		// Một học viên một lớp mỗi khoá: kiểm dưới khoá lớp và khoá tư vấn theo (học viên, khoá), nên hai lượt thêm đồng thời vào
		// hai lớp của cùng khoá không cùng qua được. Lớp không gắn khoá không bị ràng buộc.
		if class.CourseID != nil {
			if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", "student-course-class:"+sc.StudentID.String()+":"+class.CourseID.String()).Error; err != nil {
				return err
			}
			member, err := memberClassesInCourse(tx, sc.StudentID, *class.CourseID)
			if err != nil {
				return err
			}
			for _, m := range member {
				if m.ID != sc.ClassID {
					return &ErrStudentInOtherCourseClass{CourseID: *class.CourseID, ClassID: m.ID, ClassName: m.Name}
				}
			}
		}

		// Check current student count
		if maxStudents != nil {
			var count int64
			if err := tx.Model(&model.StudentClass{}).Where("class_id = ? AND "+StudentClassSeatCondition, sc.ClassID).Count(&count).Error; err != nil {
				return err
			}
			if count >= int64(*maxStudents) {
				return ErrClassFull
			}
		}

		// Dòng cũ của chính học viên trong lớp (đã rời lớp hoặc học xong): bật lại thay vì INSERT (unique học viên+lớp). Đã qua kiểm
		// chỗ ở trên (dòng 'dropped' không giữ chỗ nên bật lại phải còn chỗ). Dòng đang active thì rơi xuống Create và nhận lỗi trùng.
		res := tx.Model(&model.StudentClass{}).
			Where("class_id = ? AND student_id = ? AND NOT "+StudentClassActiveCondition, sc.ClassID, sc.StudentID).
			Update("status", "active")
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected > 0 {
			return nil
		}

		// Enroll the student
		return tx.Create(sc).Error
	})
}

func (r *ClassRepository) RemoveStudent(ctx context.Context, classID, studentID uuid.UUID) error {
	return r.db.WithContext(ctx).
		Where("class_id = ? AND student_id = ?", classID, studentID).
		Delete(&model.StudentClass{}).Error
}

func (r *ClassRepository) GetStudents(ctx context.Context, classID uuid.UUID, page, pageSize int) ([]model.StudentClass, int64, error) {
	var students []model.StudentClass
	var total int64

	// Danh sách lớp chỉ gồm học viên còn trong lớp: người đã rời (dropped) không hiện.
	query := r.db.WithContext(ctx).Model(&model.StudentClass{}).Where("class_id = ? AND "+StudentClassSeatCondition, classID)

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	err := r.db.WithContext(ctx).
		Preload("Student").
		Where("class_id = ? AND "+StudentClassSeatCondition, classID).
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Order("enrolled_at DESC").
		Find(&students).Error

	return students, total, err
}

func (r *ClassRepository) GetStudentCount(ctx context.Context, classID uuid.UUID) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&model.StudentClass{}).Where("class_id = ? AND "+StudentClassSeatCondition, classID).Count(&count).Error
	return count, err
}

func (r *ClassRepository) GetClassesByTeacher(ctx context.Context, teacherID uuid.UUID) ([]model.Class, error) {
	var classes []model.Class
	if err := r.db.WithContext(ctx).
		Model(&model.Class{}).
		Joins("JOIN teacher_classes ON teacher_classes.class_id = classes.id").
		Where("teacher_classes.teacher_id = ?", teacherID).
		Order("classes.created_at DESC").
		Find(&classes).Error; err != nil {
		return nil, err
	}
	return classes, nil
}

package service

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/socket"
)

// StudentInsightService: quản lý học viên của giảng viên — ngưỡng và trạng thái cảnh báo, danh sách học viên kèm chỉ số,
// hồ sơ học tập, chuỗi ngày học và nhắc học kiểu Duolingo.
//
// Phạm vi quyền (một luật duy nhất): giảng viên chỉ thấy học viên của lớp mình QUẢN LÝ — đúng tập người có quyền ghi vào
// lớp của ensureClassManageWrite: giảng viên được phân công (teacher_classes, cả trợ giảng), người tạo lớp, giảng viên
// chủ khoá của lớp, người có TRACKING_VIEW_ORG_STUDENTS hoặc ORG_STUDENTS_VIEW ở tổ chức sở hữu lớp (ghi cảnh báo / ngưỡng: ORG_STUDENT_ALERTS_MANAGE). Admin hệ thống KHÔNG được nâng quyền ở tính
// năng này (đây là màn làm việc của giảng viên, không phải màn quản trị). Lớp của đối tác hết hạn phí sàn bị loại. Người
// ngoài phạm vi luôn nhận 404 (không dò được id lớp/học viên/cảnh báo).
type StudentInsightService struct {
	db         *gorm.DB
	classRepo  repository.ClassRepositoryInterface
	courseRepo repository.CourseRepositoryInterface
	authz      ClassAuthorizer
	notifier   *socket.Notifier
	locker     SweepLocker
	now        func() time.Time
	// courseOrgColumn: đã thấy cột courses.organization_id (xem hasCourseOrgColumn).
	courseOrgColumn atomic.Bool
	// enqueueOrgRecompute: xếp task tính lại cảnh báo toàn tổ chức vào Asynq; nil = chạy đồng bộ (xem RecomputeOrgAlerts).
	enqueueOrgRecompute OrgAlertRecomputeEnqueuer
}

func NewStudentInsightService(db *gorm.DB, classRepo repository.ClassRepositoryInterface, courseRepo repository.CourseRepositoryInterface,
	authz ClassAuthorizer, notifier *socket.Notifier) *StudentInsightService {
	return &StudentInsightService{db: db, classRepo: classRepo, courseRepo: courseRepo, authz: authz, notifier: notifier, now: time.Now}
}

// SetSweepLocker gắn khoá phân tán (Redis) cho hai job nền; không gắn thì chỉ dựa vào chống trùng bằng DB.
func (s *StudentInsightService) SetSweepLocker(l SweepLocker) { s.locker = l }

var (
	errInsightClassNotFound = apperr.NotFound("Không tìm thấy lớp học trong các lớp bạn quản lý.")
	errInsightAlertNotFound = apperr.NotFound("Không tìm thấy cảnh báo.")
	// ErrStudentAlertNotOpen: bỏ qua một cảnh báo đã đóng (tự đóng hoặc đã bỏ qua).
	ErrStudentAlertNotOpen  = apperr.ConflictCode("STUDENT_ALERT_NOT_OPEN", "Cảnh báo này đã đóng.")
	errInsightClassArchived = apperr.ConflictCode("CLASS_ARCHIVED", "Lớp đã lưu trữ, chỉ được xem.")
	// errInsightNotTeacher: lưu ngưỡng cấp giảng viên khi không dạy/quản lý lớp nào và không có vai TEACHER.
	errInsightNotTeacher = apperr.ForbiddenCode("NOT_TEACHER", "Chỉ giảng viên mới cài đặt được ngưỡng cảnh báo.")
	// errInsightRecomputeRateLimited: tính lại tay quá dày (mỗi lớp tối đa 1 lần/phút).
	errInsightRecomputeRateLimited = apperr.TooManyRequestsCode("ERR_RATE_LIMITED", "Lớp này vừa được tính lại, vui lòng thử lại sau 1 phút.")
	// InvalidInsightFilterCode: tham số lọc/sắp xếp không hợp lệ.
	errInsightBadFilter = func(msg string) error { return apperr.BadRequestCode(InvalidInsightFilterCode, msg) }
)

const InvalidInsightFilterCode = "INVALID_INSIGHT_FILTER"

// insightActiveMembership: repository.StudentClassActiveCondition viết với alias sc (câu có JOIN).
const insightActiveMembership = "(sc.status = 'active' OR sc.status = '' OR sc.status IS NULL)"

// Lớp nằm trong phạm vi: active (đang dạy) cho danh sách/cảnh báo; thêm archived cho hồ sơ (xem lại lịch sử).
var (
	insightListClassStatuses    = []string{"active"}
	insightProfileClassStatuses = []string{"active", "archived"}
)

// managedClassIDs: lớp người gọi quản lý (luật ở chú thích kiểu), lọc theo trạng thái lớp. Lớp của đối tác hết hạn bị bỏ,
// TRỪ lớp thuộc tổ chức mà người gọi có quyền tổ chức orgPerms: với vai tổ chức lớp khoá là chỉ đọc (quyết định 04/12).
func (s *StudentInsightService) managedClassIDs(ctx context.Context, actorID uuid.UUID, statuses []string) ([]uuid.UUID, error) {
	return s.managedClassIDsOrg(ctx, actorID, statuses, orgInsightReadPerms)
}

func (s *StudentInsightService) managedClassIDsOrg(ctx context.Context, actorID uuid.UUID, statuses []string, orgPerms []string) ([]uuid.UUID, error) {
	// Phạm vi tổ chức (route /organizations/:id/...): chỉ lớp của đúng tổ chức đó qua quyền tổ chức, KHÔNG lẫn lớp cá nhân
	// của người gọi (xem student_insight_org_scope.go).
	scopedOrg, scoped := insightOrgScopeOf(ctx)
	var onlyOrg *uuid.UUID
	if scoped {
		onlyOrg = &scopedOrg
	}
	orgs, err := managedOrgIDsOf(ctx, s.classRepo, s.authz, actorID, onlyOrg, orgPerms...)
	if err != nil {
		return nil, fmt.Errorf("load managed organizations: %w", err)
	}
	cond := `c.created_by = @u
   OR EXISTS (SELECT 1 FROM teacher_classes tc WHERE tc.class_id = c.id AND tc.teacher_id = @u)
   OR EXISTS (SELECT 1 FROM courses co WHERE co.id = c.course_id AND co.instructor_id = @u)`
	args := map[string]interface{}{"u": actorID, "statuses": statuses}
	if scoped {
		if len(orgs) == 0 {
			return []uuid.UUID{}, nil
		}
		cond = `FALSE`
	}
	if len(orgs) > 0 {
		cond += ` OR c.organization_id IN @orgs`
		args["orgs"] = orgs
	}
	var rows []struct {
		ID             uuid.UUID
		OrganizationID *uuid.UUID
	}
	if err := s.db.WithContext(ctx).Raw(`SELECT c.id, c.organization_id FROM classes c WHERE c.deleted_at IS NULL AND c.status IN @statuses AND (`+cond+`)
  ORDER BY c.id`, args).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("load managed classes: %w", err)
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	orgRead := make(map[uuid.UUID]bool, len(orgs))
	for _, o := range orgs {
		orgRead[o] = true
	}
	locked := classesPartnerLocked(ctx, ids) // một lượt cho cả danh sách (không N+1)
	out := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		if !locked[r.ID] || (r.OrganizationID != nil && orgRead[*r.OrganizationID]) {
			out = append(out, r.ID)
		}
	}
	return out, nil
}

// ensureManagesClass: người gọi quản lý lớp (cùng luật ghi lớp ensureClassManageWrite, không nâng quyền admin); nhánh tổ
// chức theo orgPerms (ghi cảnh báo / ngưỡng: orgAlertWritePerms). Kiểm QUYỀN trước, khoá phí sàn sau: người ngoài phạm vi
// luôn 404 (không dò được lớp nào đang bị khoá), người quản lý lớp của đối tác hết hạn nhận 403 PLATFORM_FEE_EXPIRED như
// mọi thao tác quản lý lớp.
func (s *StudentInsightService) ensureManagesClass(ctx context.Context, actorID, classID uuid.UUID, orgPerms []string) error {
	// Phạm vi tổ chức: lớp ngoài tổ chức (lớp cá nhân, lớp tổ chức khác) là 404, không dò được.
	if org, scoped := insightOrgScopeOf(ctx); scoped {
		var inOrg bool
		if err := s.db.WithContext(ctx).Raw(`SELECT EXISTS (SELECT 1 FROM classes WHERE id = ? AND organization_id = ? AND deleted_at IS NULL)`, classID, org).
			Scan(&inOrg).Error; err != nil {
			return fmt.Errorf("check class organization: %w", err)
		}
		if !inOrg {
			return errInsightClassNotFound
		}
	}
	err := ensureClassManageWriteOrg(WithPartnerGate(ctx, nil), s.classRepo, s.courseRepo, s.authz, actorID, classID, false, orgPerms)
	switch {
	case err == nil:
		return ensureClassPartnerActive(ctx, classID, ErrPartnerFeeExpiredManage)
	case errors.Is(err, ErrClassNotFound), errors.Is(err, ErrNotClassTeacher), errors.Is(err, ErrNotClassMember):
		return errInsightClassNotFound
	}
	return err
}

// ensureReadsClass: quyền ĐỌC dữ liệu học viên / ngưỡng của lớp: như ensureManagesClass với orgInsightReadPerms, nhưng vai
// tổ chức có quyền đọc vẫn đọc được lớp khoá phí sàn (chỉ đọc, quyết định 04/12). Giảng viên lớp khoá vẫn 403.
func (s *StudentInsightService) ensureReadsClass(ctx context.Context, actorID, classID uuid.UUID) error {
	err := s.ensureManagesClass(ctx, actorID, classID, orgInsightReadPerms)
	if !errors.Is(err, ErrPartnerFeeExpiredManage) {
		return err
	}
	class, cerr := s.classRepo.GetByID(ctx, classID)
	if cerr != nil {
		return fmt.Errorf("failed to load class: %w", cerr)
	}
	orgRead, oerr := orgReadsClass(ctx, s.classRepo, s.authz, actorID, class, orgInsightReadPerms...)
	if oerr != nil {
		return oerr
	}
	if orgRead {
		return nil
	}
	return err
}

// ensureTeacherCapable: người gọi được lưu ngưỡng cảnh báo mặc định của mình — giữ vai hệ thống TEACHER đang hoạt động,
// hoặc đang quản lý ít nhất một lớp (giảng viên được phân công, người tạo lớp, chủ khoá, hoặc lớp của tổ chức mà người gọi
// có ORG_STUDENT_ALERTS_MANAGE). Chỉ có quyền xem học viên của tổ chức thì không. Không thì 403 NOT_TEACHER.
func (s *StudentInsightService) ensureTeacherCapable(ctx context.Context, actorID uuid.UUID) error {
	var hasRole bool
	if err := s.db.WithContext(ctx).Raw(`SELECT EXISTS (SELECT 1 FROM user_system_roles usr JOIN system_roles sr ON sr.id = usr.system_role_id
  WHERE usr.user_id = ? AND usr.status = 'active' AND usr.deleted_at IS NULL AND sr.name = 'TEACHER')`, actorID).Scan(&hasRole).Error; err != nil {
		return fmt.Errorf("check teacher role: %w", err)
	}
	if hasRole {
		return nil
	}
	managed, err := s.managedClassIDsOrg(ctx, actorID, insightProfileClassStatuses, orgAlertWritePerms)
	if err != nil {
		return err
	}
	if len(managed) == 0 {
		return errInsightNotTeacher
	}
	return nil
}

// ensureCanWriteClass: quản lý lớp và lớp chưa lưu trữ (lưu cấu hình ngưỡng là thao tác ghi vào lớp).
func (s *StudentInsightService) ensureCanWriteClass(ctx context.Context, actorID, classID uuid.UUID) error {
	if err := s.ensureManagesClass(ctx, actorID, classID, orgAlertWritePerms); err != nil {
		return err
	}
	if err := ensureClassWritable(ctx, s.classRepo, classID); err != nil {
		if errors.Is(err, ErrClassArchived) {
			return errInsightClassArchived
		}
		if errors.Is(err, ErrClassNotFound) {
			return errInsightClassNotFound
		}
		return err
	}
	return nil
}

// ensureStudentInClass: học viên đang học lớp (student_classes active). Không thì 404.
func (s *StudentInsightService) ensureStudentInClass(ctx context.Context, classID, studentID uuid.UUID) error {
	ok, err := s.classRepo.StudentClassExists(ctx, classID, studentID)
	if err != nil {
		return fmt.Errorf("verify class membership: %w", err)
	}
	if !ok {
		return errInsightStudentNotFound
	}
	return nil
}

// studentClassesInScope: lớp (trong phạm vi hồ sơ của người gọi) mà học viên đang học. classID != nil thu hẹp về đúng lớp
// đó. Rỗng -> 404 (học viên không thuộc lớp nào người gọi quản lý).
func (s *StudentInsightService) studentClassesInScope(ctx context.Context, actorID, studentID uuid.UUID, classID *uuid.UUID) ([]uuid.UUID, error) {
	managed, err := s.managedClassIDs(ctx, actorID, insightProfileClassStatuses)
	if err != nil {
		return nil, err
	}
	if classID != nil {
		found := false
		for _, id := range managed {
			if id == *classID {
				found = true
				break
			}
		}
		if !found {
			return nil, errInsightStudentNotFound
		}
		managed = []uuid.UUID{*classID}
	}
	if len(managed) == 0 {
		return nil, errInsightStudentNotFound
	}
	var ids []uuid.UUID
	if err := s.db.WithContext(ctx).Raw(`SELECT sc.class_id FROM student_classes sc JOIN users u ON u.id = sc.student_id AND u.deleted_at IS NULL
  WHERE sc.student_id = ? AND sc.class_id IN ? AND `+insightActiveMembership+` ORDER BY sc.enrolled_at`, studentID, managed).
		Scan(&ids).Error; err != nil {
		return nil, fmt.Errorf("load student classes: %w", err)
	}
	if len(ids) == 0 {
		return nil, errInsightStudentNotFound
	}
	return ids, nil
}

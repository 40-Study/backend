package service

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

type ClassServiceInterface interface {
	// CreateClass (S4, GD1 B1c): chỉ admin, giảng viên chủ khoá (khi có course_id), người có quyền tạo lớp của tổ chức (lớp
	// tổ chức) hoặc giảng viên (lớp cá nhân); người tạo thành chủ lớp, giảng viên chính theo createPrimaryTeacher.
	CreateClass(ctx context.Context, actorUserID uuid.UUID, isAdmin bool, req dto.CreateClassDTO) (*dto.ClassResponseDTO, error)
	GetAllClasses(ctx context.Context, actorUserID uuid.UUID, isAdmin bool, page, pageSize int, keyword string, status string) (*dto.ClassListResponseDTO, error)
	// GetClassByID (S4): chỉ thành viên lớp, người quản lý lớp và admin; người khác ErrClassNotFound (404).
	GetClassByID(ctx context.Context, id, actorUserID uuid.UUID, isAdmin bool) (*dto.ClassResponseDTO, error)
	UpdateClass(ctx context.Context, id, actorUserID uuid.UUID, isAdmin bool, req dto.UpdateClassDTO) (*dto.ClassResponseDTO, error)
	DeleteClass(ctx context.Context, id, actorUserID uuid.UUID, isAdmin, hardDelete bool) error
	GetClassesByCourseID(ctx context.Context, courseID uuid.UUID) ([]dto.ClassResponseDTO, error)
	// GetOrganizationClasses (B-02): lớp của một tổ chức. Quyền theo tổ chức kiểm ở router (RequireOrgPermission), không kiểm ở đây.
	GetOrganizationClasses(ctx context.Context, orgID uuid.UUID, page, pageSize int, keyword, classStatus string) (*dto.ClassListResponseDTO, error)
	// SearchEnrollableStudents (B-12): ô chọn học viên để ghi danh; chỉ người quản lý lớp (404 nếu không xem được, 403 nếu xem được mà không quản lý).
	SearchEnrollableStudents(ctx context.Context, classID, actorUserID uuid.UUID, isAdmin bool, keyword string) ([]dto.EnrollableStudentDTO, error)

	// SearchAssignableTeachers (W2-A): ô chọn giảng viên để gán. Cùng quyền với AssignTeacherToClass (chủ lớp/admin; 404 nếu không xem được, 403 nếu xem được mà không phải chủ); lớp của tổ chức chỉ liệt kê giảng viên là thành viên tổ chức (admin hệ thống thấy mọi giảng viên).
	SearchAssignableTeachers(ctx context.Context, classID, actorUserID uuid.UUID, isAdmin bool, keyword string) ([]dto.AssignableTeacherDTO, error)

	// Gán/gỡ giảng viên (S4): chỉ chủ lớp (người tạo hoặc chủ khoá) và admin. Người không xem được lớp: ErrClassNotFound; xem được nhưng không phải chủ: ErrNotClassOwner.
	AssignTeacherToClass(ctx context.Context, classID, actorUserID uuid.UUID, isAdmin bool, req dto.AssignTeacherDTO) (*dto.TeacherClassResponseDTO, error)
	AssignTeachersToClass(ctx context.Context, classID, actorUserID uuid.UUID, isAdmin bool, req dto.AssignTeachersDTO) ([]dto.TeacherClassResponseDTO, error)
	RemoveTeacherFromClass(ctx context.Context, classID, teacherID, actorUserID uuid.UUID, isAdmin bool) error
	// ChangeTeacherRole: đổi vai giảng viên đã gán; nâng lên giảng viên chính thì hoán vai với giảng viên chính cũ trong một transaction (xem class_teacher_primary.go).
	ChangeTeacherRole(ctx context.Context, classID, teacherID, actorUserID uuid.UUID, isAdmin bool, role string) (*dto.TeacherClassResponseDTO, error)
	GetTeachersByClass(ctx context.Context, classID, actorUserID uuid.UUID, isAdmin bool, page, pageSize int) (*dto.TeacherClassListResponseDTO, error)

	EnrollStudentToClass(ctx context.Context, classID, actorUserID uuid.UUID, isAdmin bool, req dto.EnrollStudentDTO) (*dto.StudentClassResponseDTO, error)
	RemoveStudentFromClass(ctx context.Context, classID, studentID, actorUserID uuid.UUID, isAdmin bool) error
	GetStudentsByClass(ctx context.Context, classID, actorUserID uuid.UUID, isAdmin bool, page, pageSize int) (*dto.StudentClassListResponseDTO, error)
	// GetMyClasses: lớp người gọi dạy (teacher_classes) và lớp có buổi người đó dạy thay đang trong cửa sổ truy cập, mỗi
	// dòng kèm teacher_role và cờ quyền tính theo lô (xem class_my_classes.go).
	GetMyClasses(ctx context.Context, teacherID uuid.UUID, isAdmin bool) ([]dto.ClassResponseDTO, error)
}

// requireClassTeacherOrAdmin (H-11, audit 260909 vòng 2): UpdateClass/DeleteClass/
// EnrollStudentToClass/RemoveStudentFromClass/GetStudentsByClass trước đây không kiểm tra
// actor có liên quan gì tới lớp không — bất kỳ user đăng nhập nào cũng sửa/xóa lớp, thêm/xóa
// học sinh, hoặc xem danh sách học sinh (rò rỉ email/tên) của LỚP BẤT KỲ.
//
// isAdmin được tính sẵn ở tầng handler (qua middleware.PermissionChecker, permission
// "SYSTEM_SETTINGS_MANAGE") rồi truyền xuống — ClassService không tiêm PermissionChecker
// trực tiếp vì đã có 2 instance ClassService khác nhau được khởi tạo trong app/services.go
// (một cho teacherSvc, một cho Services.Class); tiêm permChecker vào constructor sẽ phải sửa
// cả 2 nơi trong khi chỉ Services.Class thực sự cần dùng.
func (s *ClassService) requireClassTeacherOrAdmin(ctx context.Context, classID, actorUserID uuid.UUID, isAdmin bool) error {
	// S4: một định nghĩa "quản lý lớp" duy nhất (class_access.go): giảng viên lớp, chủ khoá, người
	// tạo lớp, admin. Trước đây chỉ tra teacher_classes nên chủ khoá không sửa được lớp của khoá mình.
	// B-12: cộng chủ/quản trị tổ chức của lớp (classAccessAsAdmin).
	// W2-A: người không xem được lớp nhận 404 (không phải 403), như các route đọc. Nâng quyền cho chủ tổ chức nằm
	// trong ensureClassManageWrite (luật ghi vào lớp duy nhất).
	return ensureClassManageWrite(ctx, s.classRepo, s.courseRepo, s.authz, actorUserID, classID, isAdmin)
}

// requireClassWritable: quyền quản lý lớp (requireClassTeacherOrAdmin) rồi lớp chưa lưu trữ. Dùng cho thao tác GHI;
// requireClassTeacherOrAdmin trần vẫn dùng cho CanManage và các route đọc, vì lớp lưu trữ vẫn phải mở lại được.
func (s *ClassService) requireClassWritable(ctx context.Context, classID, actorUserID uuid.UUID, isAdmin bool) error {
	if err := s.requireClassTeacherOrAdmin(ctx, classID, actorUserID, isAdmin); err != nil {
		return err
	}
	return ensureClassWritable(ctx, s.classRepo, classID)
}

// ensureOwnerWritable: chủ lớp (ensureOwner) rồi lớp chưa lưu trữ; cho gán/gỡ giảng viên.
func (s *ClassService) ensureOwnerWritable(ctx context.Context, classID, actorUserID uuid.UUID, isAdmin bool) error {
	if err := s.ensureOwner(ctx, classID, actorUserID, isAdmin); err != nil {
		return err
	}
	return ensureClassWritable(ctx, s.classRepo, classID)
}

// ensureVisible / ensureOwner: ensureClassVisible / ensureClassOwner với quyền đã nâng cho người có quyền tổ chức trên lớp
// (đọc: orgClassReadPerms, lớp khoá phí sàn vẫn xem được; ghi: orgClassWritePerms, lớp khoá thì không nâng quyền).
func (s *ClassService) ensureVisible(ctx context.Context, classID, actorUserID uuid.UUID, isAdmin bool) error {
	elevated, err := classReadAccessAsAdmin(ctx, s.classRepo, s.authz, actorUserID, classID, isAdmin, orgClassReadPerms)
	if err != nil {
		return err
	}
	return ensureClassVisible(ctx, s.classRepo, s.courseRepo, actorUserID, classID, elevated)
}

func (s *ClassService) ensureOwner(ctx context.Context, classID, actorUserID uuid.UUID, isAdmin bool) error {
	elevated, err := classAccessAsAdmin(ctx, s.classRepo, s.authz, actorUserID, classID, isAdmin, orgClassWritePerms)
	if err != nil {
		return err
	}
	return ensureClassOwner(ctx, s.classRepo, s.courseRepo, actorUserID, classID, elevated)
}

// ensureOrgClassStaffing (GD1 B1c): lớp TỔ CHỨC — gán / gỡ / đổi vai giảng viên là việc của admin hệ thống hoặc người có
// ORG_CLASSES_MANAGE trong tổ chức của lớp. Chủ lớp khác (người tạo lớp, chủ khoá; đã qua ensureOwnerWritable) chỉ giữ quyền này
// khi chính họ là giảng viên chính của lớp (hoặc chủ khoá của lớp, giữ luật S4), và không bao giờ đặt ai làm giảng viên chính
// (setsPrimary) -> ErrPrimaryTeacherForbidden.
// Nhờ vậy ORG_TEACHER không vòng qua PRIMARY_TEACHER_FORBIDDEN bằng cách tạo lớp rồi gán / nâng người khác làm chính. Lớp cá
// nhân không đổi.
func (s *ClassService) ensureOrgClassStaffing(ctx context.Context, classID, actorUserID uuid.UUID, isAdmin, setsPrimary bool) error {
	if isAdmin {
		return nil
	}
	class, err := s.classRepo.GetByID(ctx, classID)
	if err != nil {
		return err
	}
	if class == nil || class.OrganizationID == nil {
		return nil
	}
	manage, err := orgManagesClass(ctx, s.classRepo, s.authz, actorUserID, class, orgClassWritePerms...)
	if err != nil || manage {
		return err
	}
	if setsPrimary {
		return ErrPrimaryTeacherForbidden
	}
	role, err := s.classRepo.GetTeacherRole(ctx, classID, actorUserID)
	if err != nil || role == repository.TeacherRolePrimary {
		return err
	}
	// Chủ khoá của lớp giữ quyền S4 như trước (luật lớp tổ chức gắn khoá do B1a xem lại).
	instructor, err := courseInstructorOf(ctx, s.courseRepo, actorUserID, class.CourseID)
	if err != nil || instructor {
		return err
	}
	return ErrNotClassOwner
}

// requireOrgMemberTeacher (quyết định 04/10): lớp thuộc một tổ chức chỉ nhận giảng viên đã là thành viên active của
// tổ chức đó. Lớp cá nhân (organization_id NULL) không bị giới hạn. Admin hệ thống (cờ gốc, KHÔNG phải quyền đã
// nâng cho chủ tổ chức) được gán bất kỳ giảng viên nào. Ghi danh học viên không qua hàm này: học viên mua lẻ B2C.
func (s *ClassService) requireOrgMemberTeacher(ctx context.Context, classID, teacherID uuid.UUID, isAdmin bool) error {
	if isAdmin {
		return nil
	}
	class, err := s.classRepo.GetByID(ctx, classID)
	if err != nil {
		return err
	}
	if class == nil || class.OrganizationID == nil {
		return nil
	}
	member, err := s.classRepo.ActiveOrgMemberExists(ctx, teacherID, *class.OrganizationID)
	if err != nil {
		return err
	}
	if !member {
		return ErrTeacherNotOrgMember
	}
	return nil
}

// WithTimetableCache nối Redis để xoá cache thời khoá biểu của người vào/ra lớp (setter như WithAuthorizer).
func (s *ClassService) WithTimetableCache(rdb *redis.Client) *ClassService {
	s.timetableCache = rdb
	return s
}

// invalidateTimetables xoá cache thời khoá biểu của userIDs cho một lớp (org của lớp quyết định khoá bộ lọc cần xoá).
func (s *ClassService) invalidateTimetables(ctx context.Context, class *model.Class, userIDs ...uuid.UUID) {
	if class != nil {
		invalidateUserTimetables(ctx, s.timetableCache, class.OrganizationID, userIDs...)
	}
}

// WithAuthorizer gắn PermissionChecker để chủ/quản trị tổ chức quản lý được lớp của tổ chức mình (B-05/B-12).
// Không gắn thì không ai được nâng quyền (fail-closed).
func (s *ClassService) WithAuthorizer(authz ClassAuthorizer) *ClassService {
	s.authz = authz
	return s
}

// ErrNotOrgMember: tạo lớp trong một tổ chức mà người gọi không có ORG_CLASSES_MANAGE / vai ORG_TEACHER (và không phải
// admin). Handler: 403 NOT_ORG_MEMBER.
var ErrNotOrgMember = errors.New("forbidden: not an active member of this organization")

// ErrStudentNotEnrolledInCourse (QA-B-10): ghi danh vào lớp GẮN KHOÁ một học viên chưa mua/chưa ghi danh khoá đó. Trước
// đây giảng viên đưa được người chưa trả tiền vào lớp của khoá có phí. Lớp không gắn khoá không áp luật này. Handler trả
// 400 STUDENT_NOT_ENROLLED_IN_COURSE. Ghi danh đã hết hạn (expires_at đã qua) cũng tính là chưa ghi danh, cùng mã: với
// giảng viên hai trường hợp xử lý như nhau (học viên phải mua/gia hạn khoá trước), nên web không cần thêm câu mới.
var ErrStudentNotEnrolledInCourse = errors.New("student is not enrolled in the course of this class or the enrollment has expired")

// orgEnrollNeedsMembership: lớp tổ chức không gắn khoá thì không có điều kiện mua khoá nào ràng buộc học viên, nên phải là thành viên.
func orgEnrollNeedsMembership(class *model.Class) bool {
	return class.OrganizationID != nil && class.CourseID == nil
}

// enrollableOrgScope: tổ chức để lọc ô chọn học viên (cùng điều kiện orgEnrollNeedsMembership); nil = không lọc theo tổ chức.
func enrollableOrgScope(class *model.Class) *uuid.UUID {
	if orgEnrollNeedsMembership(class) {
		return class.OrganizationID
	}
	return nil
}

// ErrStudentNotOrgMember: ghi danh vào lớp tổ chức không gắn khoá một học viên không phải thành viên tổ chức. 400 STUDENT_NOT_ORG_MEMBER.
var ErrStudentNotOrgMember = apperr.BadRequestCode("STUDENT_NOT_ORG_MEMBER",
	"Học viên chưa là thành viên của tổ chức. Hãy thêm học viên vào tổ chức trước khi ghi danh vào lớp.")

// ErrNotTeacher (S4): tạo lớp cá nhân không gắn khoá mà người gọi không phải giảng viên (và không phải admin).
// Handler: 403 NOT_TEACHER.
var ErrNotTeacher = errors.New("forbidden: only teachers can create classes")

// ErrInvalidPrimaryTeacher (GD1 B1c): primary_teacher_id không phải giảng viên đang là thành viên active của tổ chức của
// lớp, hoặc gửi cho lớp cá nhân. Handler: 400 INVALID_PRIMARY_TEACHER.
var ErrInvalidPrimaryTeacher = errors.New("primary_teacher_id must be a teacher with an active role in the class's organization")

// ErrPrimaryTeacherForbidden (GD1 B1c): chọn giảng viên chính hộ mà không có ORG_CLASSES_MANAGE (vd ORG_TEACHER tự mở
// lớp). Handler: 403 PRIMARY_TEACHER_FORBIDDEN.
var ErrPrimaryTeacherForbidden = errors.New("forbidden: only organization class managers can choose the primary teacher")

// ErrOrgNotFound: admin tạo lớp vào organization_id không tồn tại. Handler: 400 ORG_NOT_FOUND (giữ status 400 như trước).
// Người không phải admin nhận ErrNotOrgMember để không dò được tổ chức.
var ErrOrgNotFound = errors.New("organization not found")

// IsCourseNotFoundForClass: tạo / sửa lớp với course_id không tồn tại (handler: 400 COURSE_NOT_FOUND).
func IsCourseNotFoundForClass(err error) bool { return errors.Is(err, errCourseNotFoundForClass) }

type ClassService struct {
	classRepo         repository.ClassRepositoryInterface
	courseRepo        repository.CourseRepositoryInterface
	teacherRepo       repository.TeacherRepositoryInterface
	studentRepo       repository.StudentRepositoryInterface
	parentStudentRepo repository.ParentStudentRepositoryInterface
	authz             ClassAuthorizer
	// joinNotifier: báo học viên khi được thêm tay vào lớp (nil = không báo). Xem WithJoinNotifier.
	joinNotifier ClassJoinNotifier
	// timetableCache: xoá cache GET /me/timetable khi tập lớp của một người đổi (nil = không cache). Xem WithTimetableCache.
	timetableCache *redis.Client
	// openNotifier: báo người chờ khai giảng khi khoá có lớp mở còn chỗ (nil = không báo). Xem WithOpenNotifier.
	openNotifier ClassOpenedNotifier
	// rooms: phòng học của tổ chức (GD1 B1d, org_room_assign.go). Nil = không gắn được phòng.
	rooms OrgRoomLookup
}

// ClassOpenedNotifier: báo học viên đã đăng ký nhận thông báo khai giảng khi khoá GIỜ mua được (CourseIntakeService). Tự kiểm
// "có lớp mở còn chỗ" và idempotent, nên gọi sau mọi thao tác có thể mở lớp hoặc nhả chỗ.
type ClassOpenedNotifier interface {
	NotifyIfCourseOpen(ctx context.Context, courseID uuid.UUID)
}

// WithOpenNotifier nối bộ báo khai giảng cho tạo/sửa lớp và gỡ học viên khỏi lớp (setter như WithJoinNotifier).
func (s *ClassService) WithOpenNotifier(n ClassOpenedNotifier) *ClassService {
	s.openNotifier = n
	return s
}

// notifyIntakeIfCourseOpen: sau khi thao tác lớp đã ghi xong, báo người chờ khai giảng nếu khoá của lớp giờ có lớp mở còn chỗ.
func (s *ClassService) notifyIntakeIfCourseOpen(ctx context.Context, class *model.Class) {
	if s.openNotifier != nil && class != nil && class.CourseID != nil {
		s.openNotifier.NotifyIfCourseOpen(ctx, *class.CourseID)
	}
}

// ClassJoinNotifier: thông báo "đã được xếp vào lớp" cho học viên được giáo viên/tổ chức thêm tay (ClassSelectionService).
type ClassJoinNotifier interface {
	NotifyStudentJoinedClass(ctx context.Context, studentID uuid.UUID, class *model.Class)
}

// WithJoinNotifier nối bộ báo xếp lớp cho POST /classes/:id/students (setter như WithAuthorizer).
func (s *ClassService) WithJoinNotifier(n ClassJoinNotifier) *ClassService {
	s.joinNotifier = n
	return s
}

func NewClassService(
	classRepo repository.ClassRepositoryInterface,
	courseRepo repository.CourseRepositoryInterface,
	teacherRepo repository.TeacherRepositoryInterface,
	studentRepo repository.StudentRepositoryInterface,
	parentStudentRepo repository.ParentStudentRepositoryInterface,
) *ClassService {
	return &ClassService{
		classRepo:         classRepo,
		courseRepo:        courseRepo,
		teacherRepo:       teacherRepo,
		studentRepo:       studentRepo,
		parentStudentRepo: parentStudentRepo,
	}
}

func (s *ClassService) CreateClass(ctx context.Context, actorUserID uuid.UUID, isAdmin bool, req dto.CreateClassDTO) (*dto.ClassResponseDTO, error) {
	// Validate CourseID exists if provided
	if req.CourseID != nil {
		exists, err := s.courseRepo.Exists(ctx, *req.CourseID)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, errCourseNotFoundForClass
		}
	}

	// S4: trước đây ai đăng nhập cũng tạo được lớp vào khoá của người khác. Lớp vào khoá phải do
	// chủ khoá (hoặc admin) tạo; lớp cá nhân không gắn khoá phải do giảng viên (hoặc admin) tạo. Lớp TỔ CHỨC không gắn
	// khoá (GD1 B1c) không đòi hồ sơ giảng viên: quyền tạo lớp của tổ chức (bên dưới) thay thế, nên ORG_OWNER/ORG_ADMIN/
	// ORG_ACADEMIC không phải giảng viên vẫn mở lớp được.
	if !isAdmin {
		if req.CourseID != nil {
			owner, err := courseInstructorOf(ctx, s.courseRepo, actorUserID, req.CourseID)
			if err != nil {
				return nil, err
			}
			if !owner {
				return nil, ErrNotCourseInstructor
			}
		} else if req.OrganizationID == nil {
			isTeacher, err := s.teacherRepo.Exists(ctx, actorUserID)
			if err != nil {
				return nil, err
			}
			if !isTeacher {
				return nil, ErrNotTeacher
			}
		}
	}

	// Lớp trong tổ chức (GD0 B0b): người tạo phải có ORG_CLASSES_MANAGE trong tổ chức đó, hoặc là giảng viên của tổ chức
	// (vai ORG_TEACHER active) — luồng giảng viên tự mở lớp giữ nguyên. Chỉ là thành viên (kế toán, học viên, vai không quyền)
	// thì không: người tạo lớp thành người quản lý lớp qua created_by. Admin hệ thống thì chỉ cần tổ chức tồn tại. Lớp cá nhân
	// (không gửi organization_id) để NULL. Không suy luận tổ chức từ nơi nào khác.
	// canManageOrg: được chọn giảng viên chính hộ (primary_teacher_id) — admin hoặc ORG_CLASSES_MANAGE.
	canManageOrg := isAdmin
	if req.OrganizationID != nil {
		if isAdmin {
			exists, err := s.classRepo.OrganizationExists(ctx, *req.OrganizationID)
			if err != nil {
				return nil, err
			}
			if !exists {
				return nil, ErrOrgNotFound
			}
		} else {
			manage, allowed, err := s.orgClassCreateRights(ctx, actorUserID, *req.OrganizationID)
			if err != nil {
				return nil, err
			}
			if !allowed {
				return nil, ErrNotOrgMember
			}
			canManageOrg = manage
			// Khoá phí sàn theo TỔ CHỨC ĐÍCH (GD1 B1c): middleware chỉ chặn theo active_org_id của token, nên người đang ở
			// ngữ cảnh tổ chức khác (hoặc vai khác) vẫn lọt tới đây. Vai tổ chức trên tổ chức hết hạn là chỉ đọc.
			if orgFeeLocked(ctx, *req.OrganizationID) {
				return nil, ErrPartnerFeeExpiredManage
			}
		}
	}

	primaryTeacher, err := s.createPrimaryTeacher(ctx, actorUserID, isAdmin, canManageOrg, req)
	if err != nil {
		return nil, err
	}

	// Khoá tự học không có lớp (xét SAU quyền để người ngoài không dò được hình thức học của khoá người khác).
	if req.CourseID != nil {
		if err := ensureCourseAcceptsClasses(ctx, s.courseRepo, *req.CourseID); err != nil {
			return nil, err
		}
	}

	// GD1 B1d: phòng mặc định chỉ cho lớp tổ chức, phòng của đúng tổ chức đó (xét sau quyền tạo lớp trong tổ chức).
	if req.RoomID != nil {
		if err := validateRoomForOrg(ctx, s.rooms, req.OrganizationID, *req.RoomID); err != nil {
			return nil, err
		}
	}

	// Class luôn bắt đầu với status "draft".
	// Để chuyển sang "active" (lớp thật), cần gọi API Update với status = "active"
	// khi lớp đã sẵn sàng hoạt động (có đủ giáo viên, lịch học, etc.)
	class := &model.Class{
		Name:        req.Name,
		Description: req.Description,
		CourseID:    req.CourseID,
		Status:      "draft",
		MaxStudents: req.MaxStudents,
		CreatedBy:   &actorUserID,

		OrganizationID: req.OrganizationID,
		RoomID:         req.RoomID,
	}

	if req.StartDate != nil {
		t, err := time.Parse("2006-01-02", *req.StartDate)
		if err != nil {
			return nil, errors.New("invalid start_date format, expected YYYY-MM-DD")
		}
		class.StartDate = &t
	}
	if req.EndDate != nil {
		t, err := time.Parse("2006-01-02", *req.EndDate)
		if err != nil {
			return nil, errors.New("invalid end_date format, expected YYYY-MM-DD")
		}
		class.EndDate = &t
	}

	if err := s.classRepo.CreateWithPrimaryTeacher(ctx, class, primaryTeacher); err != nil {
		return nil, err
	}
	s.notifyIntakeIfCourseOpen(ctx, class)

	return s.toClassResponseDTO(ctx, class), nil
}

// GetAllClasses (W2-A): trước đây liệt kê MỌI lớp cho bất kỳ người đăng nhập nào. Nay admin hệ thống thấy hết; người
// khác chỉ thấy lớp xem được (cùng định nghĩa với ensureClassView/orgManagesClass: giảng viên, người tạo, chủ khoá,
// học viên đang học, hoặc lớp thuộc tổ chức họ quản trị).
func (s *ClassService) GetAllClasses(ctx context.Context, actorUserID uuid.UUID, isAdmin bool, page, pageSize int, keyword string, status string) (*dto.ClassListResponseDTO, error) {
	// Kẹp (không reset) page_size quá trần về 100 và trả đúng giá trị đã kẹp trong metadata.
	page, pageSize = utils.NormalizePagination(page, pageSize)

	var classes []model.Class
	var total int64
	var err error
	if isAdmin {
		classes, total, err = s.classRepo.GetAll(ctx, page, pageSize, keyword, status)
	} else {
		var managed []uuid.UUID
		if managed, err = s.managedOrgIDs(ctx, actorUserID); err != nil {
			return nil, err
		}
		classes, total, err = s.classRepo.GetAllVisible(ctx, actorUserID, managed, page, pageSize, keyword, status)
	}
	if err != nil {
		return nil, err
	}

	classDTOs := make([]dto.ClassResponseDTO, len(classes))
	for i, c := range classes {
		classDTOs[i] = *s.toClassResponseDTO(ctx, &c)
	}

	return &dto.ClassListResponseDTO{
		Classes:  classDTOs,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}, nil
}

// orgClassCreateRights: quyền tạo lớp trong tổ chức orgID. manage = ORG_CLASSES_MANAGE (orgAllows); allowed = manage hoặc vai
// ORG_TEACHER active trong tổ chức chưa xoá và đang hoạt động.
func (s *ClassService) orgClassCreateRights(ctx context.Context, actorUserID, orgID uuid.UUID) (manage, allowed bool, err error) {
	manage, err = orgAllows(ctx, s.classRepo, s.authz, actorUserID, &orgID, orgClassWritePerms...)
	if err != nil || manage {
		return manage, manage, err
	}
	allowed, err = s.classRepo.ActiveOrgRoleNamedExists(ctx, actorUserID, orgID, repository.OrgTeacherRoleName)
	return false, allowed, err
}

// orgFeeLocked: tổ chức đang hết hạn phí sàn, hỏi qua cổng phí sàn đang dùng (PlatformFeeLock có OwnerLocked). Cổng không
// có hoặc không trả lời được theo chủ đăng ký thì không khoá (như classPartnerLocked).
func orgFeeLocked(ctx context.Context, orgID uuid.UUID) bool {
	g, ok := activePartnerGate(ctx).(interface {
		OwnerLocked(ctx context.Context, ownerType string, ownerID uuid.UUID) (bool, *time.Time)
	})
	if !ok {
		return false
	}
	locked, _ := g.OwnerLocked(ctx, model.PlatformFeeTargetOrg, orgID)
	return locked
}

// createPrimaryTeacher (Q3-06, GD1 B1c): giảng viên chính của lớp mới (cùng transaction với việc tạo), nil = lớp chưa có
// giảng viên chính (như admin tạo hộ; gán sau bằng POST /classes/:id/teachers, giảng viên đầu tiên thành chính).
//   - primary_teacher_id: chỉ cho lớp tổ chức và chỉ người có ORG_CLASSES_MANAGE (hoặc admin). Phải là giảng viên (vai hệ
//     thống TEACHER active) VÀ là thành viên active của chính tổ chức đó theo luật chặt ActiveOrgMemberStrictExists (tài
//     khoản còn hoạt động, bản gán + vai active chưa xoá, tổ chức đang hoạt động). Sai -> ErrInvalidPrimaryTeacher.
//   - Không gửi: người tạo là giảng viên chính nếu là giảng viên. Lớp cá nhân / lớp theo khoá của người không phải admin đã
//     kiểm giảng viên / chủ khoá ở trên nên gán luôn; lớp tổ chức không gắn khoá và admin thì tra hồ sơ giảng viên.
func (s *ClassService) createPrimaryTeacher(ctx context.Context, actorUserID uuid.UUID, isAdmin, canManageOrg bool, req dto.CreateClassDTO) (*uuid.UUID, error) {
	if req.PrimaryTeacherID != nil {
		if req.OrganizationID == nil || *req.PrimaryTeacherID == uuid.Nil {
			return nil, ErrInvalidPrimaryTeacher
		}
		if !canManageOrg {
			return nil, ErrPrimaryTeacherForbidden
		}
		id := *req.PrimaryTeacherID
		isTeacher, err := s.teacherRepo.Exists(ctx, id)
		if err != nil {
			return nil, err
		}
		if !isTeacher {
			return nil, ErrInvalidPrimaryTeacher
		}
		member, err := s.classRepo.ActiveOrgMemberStrictExists(ctx, id, *req.OrganizationID)
		if err != nil {
			return nil, err
		}
		if !member {
			return nil, ErrInvalidPrimaryTeacher
		}
		return &id, nil
	}
	if !isAdmin && (req.CourseID != nil || req.OrganizationID == nil) {
		return &actorUserID, nil
	}
	isTeacher, err := s.teacherRepo.Exists(ctx, actorUserID)
	if err != nil {
		return nil, err
	}
	if !isTeacher {
		return nil, nil
	}
	return &actorUserID, nil
}

// managedOrgIDs: tổ chức mà actor XEM được lớp (orgClassReadPerms, cùng tập quyền với ensureVisible). authz nil = không ai.
func (s *ClassService) managedOrgIDs(ctx context.Context, actorUserID uuid.UUID) ([]uuid.UUID, error) {
	return managedOrgIDsOf(ctx, s.classRepo, s.authz, actorUserID, nil, orgClassReadPerms...)
}

func (s *ClassService) GetOrganizationClasses(ctx context.Context, orgID uuid.UUID, page, pageSize int, keyword, classStatus string) (*dto.ClassListResponseDTO, error) {
	// Kẹp (không reset) page_size quá trần về 100 và trả đúng giá trị đã kẹp trong metadata.
	page, pageSize = utils.NormalizePagination(page, pageSize)
	classes, total, err := s.classRepo.GetByOrganization(ctx, orgID, page, pageSize, keyword, classStatus)
	if err != nil {
		return nil, err
	}
	classDTOs := make([]dto.ClassResponseDTO, len(classes))
	for i, c := range classes {
		classDTOs[i] = *s.toClassResponseDTO(ctx, &c)
	}
	return &dto.ClassListResponseDTO{Classes: classDTOs, Total: total, Page: page, PageSize: pageSize}, nil
}

func (s *ClassService) GetClassByID(ctx context.Context, id, actorUserID uuid.UUID, isAdmin bool) (*dto.ClassResponseDTO, error) {
	if err := s.ensureVisible(ctx, id, actorUserID, isAdmin); err != nil {
		// Người dạy thay xem được lớp (chỉ đọc) trong cửa sổ truy cập của buổi mình dạy; không được thêm vào teacher_classes.
		if !errors.Is(err, ErrClassNotFound) {
			return nil, err
		}
		if sub, subErr := hasOpenSubstituteInClass(ctx, s.classRepo, id, actorUserID, time.Now()); subErr != nil || !sub {
			if subErr != nil {
				return nil, subErr
			}
			return nil, err
		}
	}
	class, err := s.classRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if class == nil {
		return nil, errors.New("class not found")
	}
	out := s.toClassResponseDTO(ctx, class)
	// B-12: quyền ghi tính bằng chính hàm kiểm của các thao tác ghi, nên nút ẩn/hiện không thể lệch với API.
	out.CanManage = s.requireClassTeacherOrAdmin(ctx, id, actorUserID, isAdmin) == nil
	out.CanAssignTeachers = s.ensureOwner(ctx, id, actorUserID, isAdmin) == nil && s.ensureOrgClassStaffing(ctx, id, actorUserID, isAdmin, false) == nil
	return out, nil
}

// SearchEnrollableStudents: quyền như EnrollStudentToClass (quản lý lớp); người xem không được lớp nhận 404 để không dò
// được lớp. keyword rỗng vẫn trả tối đa maxEnrollableResults học viên đầu tiên.
func (s *ClassService) SearchEnrollableStudents(ctx context.Context, classID, actorUserID uuid.UUID, isAdmin bool, keyword string) ([]dto.EnrollableStudentDTO, error) {
	if err := s.requireClassTeacherOrAdmin(ctx, classID, actorUserID, isAdmin); err != nil {
		return nil, err
	}
	class, err := s.classRepo.GetByID(ctx, classID)
	if err != nil {
		return nil, err
	}
	if class == nil {
		return nil, ErrClassNotFound
	}
	students, err := s.studentRepo.SearchEnrollable(ctx, classID, class.CourseID, enrollableOrgScope(class), strings.TrimSpace(keyword), maxEnrollableResults)
	if err != nil {
		return nil, err
	}
	out := make([]dto.EnrollableStudentDTO, len(students))
	for i, st := range students {
		out[i] = dto.EnrollableStudentDTO{ID: st.ID, UserName: st.UserName, FullName: st.FullName, AvatarURL: st.AvatarURL}
	}
	return out, nil
}

// SearchAssignableTeachers: điều kiện thành viên lấy từ cùng nguồn với requireOrgMemberTeacher (ActiveOrgMemberExists
// là truy vấn một người, ở đây là truy vấn danh sách trên cùng bảng/điều kiện), nên ô chọn không hiện người mà gán sẽ bị từ chối.
func (s *ClassService) SearchAssignableTeachers(ctx context.Context, classID, actorUserID uuid.UUID, isAdmin bool, keyword string) ([]dto.AssignableTeacherDTO, error) {
	if err := s.ensureOwner(ctx, classID, actorUserID, isAdmin); err != nil {
		return nil, err
	}
	class, err := s.classRepo.GetByID(ctx, classID)
	if err != nil {
		return nil, err
	}
	if class == nil {
		return nil, ErrClassNotFound
	}
	var orgID *uuid.UUID
	if !isAdmin {
		orgID = class.OrganizationID
	}
	teachers, err := s.teacherRepo.SearchAssignable(ctx, orgID, strings.TrimSpace(keyword), maxEnrollableResults)
	if err != nil {
		return nil, err
	}
	out := make([]dto.AssignableTeacherDTO, len(teachers))
	for i, t := range teachers {
		out[i] = dto.AssignableTeacherDTO{ID: t.ID, UserName: t.UserName, FullName: t.FullName, AvatarURL: t.AvatarURL}
	}
	return out, nil
}

// maxEnrollableResults: trần số dòng của ô chọn học viên (SearchEnrollableStudents).
const maxEnrollableResults = 20

func (s *ClassService) UpdateClass(ctx context.Context, id, actorUserID uuid.UUID, isAdmin bool, req dto.UpdateClassDTO) (*dto.ClassResponseDTO, error) {
	if err := s.requireClassTeacherOrAdmin(ctx, id, actorUserID, isAdmin); err != nil {
		return nil, err
	}

	class, err := s.classRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if class == nil {
		return nil, errors.New("class not found")
	}

	// W3-BE: lớp đã lưu trữ chỉ nhận đúng thao tác MỞ LẠI (đặt status khác archived); sửa thông tin khác khi vẫn
	// lưu trữ bị 409. Kiểm sau quyền nên người ngoài vẫn nhận 404/403.
	if class.Status == classStatusArchived && (req.Status == nil || *req.Status == classStatusArchived) {
		return nil, ErrClassArchived
	}
	wasArchived := class.Status == classStatusArchived

	// Validate CourseID exists if being updated
	if req.CourseID != nil {
		exists, err := s.courseRepo.Exists(ctx, *req.CourseID)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, errCourseNotFoundForClass
		}
		// S4: đổi khoá chuyển quyền sở hữu lớp (chủ khoá là chủ lớp), nên đòi CẢ HAI: người gọi là chủ lớp
		// hiện tại (người tạo, chủ khoá cũ, admin) VÀ là chủ khoá đích. Chỉ kiểm khoá đích thì giảng viên
		// được gán vào lớp vẫn kéo lớp khỏi khoá của chủ cũ sang khoá của chính mình. Đặt lại đúng khoá
		// hiện tại thì không đổi gì, không đòi thêm (form sửa lớp luôn gửi course_id).
		if !isAdmin && (class.CourseID == nil || *class.CourseID != *req.CourseID) {
			if err := ensureClassOwner(ctx, s.classRepo, s.courseRepo, actorUserID, id, false); err != nil {
				return nil, err
			}
			owner, err := courseInstructorOf(ctx, s.courseRepo, actorUserID, req.CourseID)
			if err != nil {
				return nil, err
			}
			if !owner {
				return nil, ErrNotCourseInstructor
			}
		}
		// Chuyển lớp sang một khoá KHÁC cũng là đưa lớp vào khoá: khoá đích phải là khoá theo lớp. Đặt lại đúng khoá hiện tại
		// (form sửa lớp luôn gửi course_id) không đổi gì nên không kiểm, để lớp cũ của khoá tự học vẫn sửa được tên/lịch.
		if class.CourseID == nil || *class.CourseID != *req.CourseID {
			if err := ensureCourseAcceptsClasses(ctx, s.courseRepo, *req.CourseID); err != nil {
				return nil, err
			}
		}
		// Đổi khoá không được tạo ra học viên học hai lớp của khoá đích.
		if class.CourseID == nil || *class.CourseID != *req.CourseID {
			conflict, err := s.classRepo.FindCourseClassConflict(ctx, id, *req.CourseID)
			if err != nil {
				return nil, err
			}
			if conflict != nil {
				return nil, alreadyInCourseClassErr(*req.CourseID, conflict.ClassID, conflict.ClassName, map[string]any{"student_id": conflict.StudentID})
			}
		}
		class.CourseID = req.CourseID
	}

	// Chốt 05/12/2026 (class_close_rules.go): lớp còn học viên không đóng được (trừ lưu trữ lớp đã kết thúc) và không đặt được
	// ngày kết thúc về quá khứ. Xét trên trạng thái/ngày ĐÃ LƯU, trước khi áp request.
	now := time.Now()
	if req.Status != nil && isClosingTransition(class.Status, *req.Status) {
		archiveEnded := *req.Status == classStatusArchived && req.EndDate == nil && classEndedBeforeUpdate(*class, now)
		if err := s.guardClassWithStudents(ctx, id, isAdmin, archiveEnded); err != nil {
			return nil, err
		}
	}
	if req.EndDate != nil && *req.EndDate < now.In(vnZone).Format("2006-01-02") &&
		(class.EndDate == nil || class.EndDate.Format("2006-01-02") != *req.EndDate) {
		active, _, err := s.classRepo.ActiveStudentSummary(ctx, id)
		if err != nil {
			return nil, err
		}
		if active > 0 {
			return nil, ErrClassEndDatePastWithStudents
		}
	}

	if req.Name != nil {
		class.Name = *req.Name
	}
	if req.Description != nil {
		class.Description = req.Description
	}
	if req.Status != nil {
		class.Status = *req.Status
	}
	if req.MaxStudents != nil {
		// Số chỗ mới không được thấp hơn số học viên đang giữ chỗ (cùng cách đếm với lúc xếp lớp, EnrollStudentWithLock). Chỉ kiểm khi
		// request gửi max_students, để lớp cũ đã vượt sĩ số vẫn sửa được các trường khác.
		enrolled, err := s.classRepo.GetStudentCount(ctx, id)
		if err != nil {
			return nil, err
		}
		if int64(*req.MaxStudents) < enrolled {
			return nil, ErrClassCapacityBelowEnrolled
		}
		class.MaxStudents = req.MaxStudents
	}
	if req.StartDate != nil {
		t, err := time.Parse("2006-01-02", *req.StartDate)
		if err != nil {
			return nil, errors.New("invalid start_date format, expected YYYY-MM-DD")
		}
		class.StartDate = &t
	}
	if req.EndDate != nil {
		t, err := time.Parse("2006-01-02", *req.EndDate)
		if err != nil {
			return nil, errors.New("invalid end_date format, expected YYYY-MM-DD")
		}
		class.EndDate = &t
	}
	// Khoảng ngày xét trên giá trị SAU khi áp request (gửi riêng một đầu vẫn so với đầu còn lại đã lưu); chỉ kiểm khi request đổi ngày.
	if (req.StartDate != nil || req.EndDate != nil) && class.StartDate != nil && class.EndDate != nil &&
		class.EndDate.Format("2006-01-02") < class.StartDate.Format("2006-01-02") {
		return nil, ErrClassInvalidDateRange
	}

	// GD1 B1d: phòng mặc định (xem org_room_assign.go).
	if err := s.applyClassRoom(ctx, class, req, wasArchived); err != nil {
		return nil, err
	}

	if err := s.classRepo.Update(ctx, class); err != nil {
		return nil, err
	}
	// Bật lớp, gia hạn end_date, tăng max_students hay đổi khoá đều có thể làm khoá mua được trở lại.
	s.notifyIntakeIfCourseOpen(ctx, class)

	return s.toClassResponseDTO(ctx, class), nil
}

func (s *ClassService) DeleteClass(ctx context.Context, id, actorUserID uuid.UUID, isAdmin, hardDelete bool) error {
	if err := s.requireClassTeacherOrAdmin(ctx, id, actorUserID, isAdmin); err != nil {
		return err
	}

	// Quyết định 04/10: xoá vĩnh viễn chỉ admin hệ thống; người chỉ quản lý lớp nhờ vai tổ chức chỉ được lưu trữ
	// (UpdateClass status=archived), không xoá. Kiểm SAU quyền xem/quản lý để người lạ vẫn nhận 404, không dò được lớp.
	if !isAdmin {
		if hardDelete {
			return ErrClassDeleteAdminOnly
		}
		if err := ensureClassManage(ctx, s.classRepo, s.courseRepo, actorUserID, id, false); err != nil {
			if errors.Is(err, ErrNotClassTeacher) {
				return ErrClassDeleteAdminOnly
			}
			return err
		}
	}

	class, err := s.classRepo.GetByID(ctx, id)
	if err != nil {
		return err
	}
	if class == nil {
		return errors.New("class not found")
	}
	// Chốt 05/12/2026 (class_close_rules.go): lớp còn học viên không xoá được (mềm hay cứng), admin chỉ bị chặn khi có học viên đã
	// thanh toán.
	if err := s.guardClassWithStudents(ctx, id, isAdmin, false); err != nil {
		return err
	}
	return s.classRepo.Delete(ctx, id, hardDelete)
}

// Teacher-Class

// AssignTeacher assigns a single teacher to a class.
// Role can be:
// - "primary": Giáo viên chính, chịu trách nhiệm chính cho lớp học
// - "assistant": Trợ giảng, hỗ trợ giáo viên chính
func (s *ClassService) AssignTeacherToClass(ctx context.Context, classID, actorUserID uuid.UUID, isAdmin bool, req dto.AssignTeacherDTO) (*dto.TeacherClassResponseDTO, error) {
	// S4: chỉ chủ lớp/admin. Đây là cửa duy nhất để thành CanManage trên assignment của lớp.
	if err := s.ensureOwnerWritable(ctx, classID, actorUserID, isAdmin); err != nil {
		return nil, err
	}
	if err := s.ensureOrgClassStaffing(ctx, classID, actorUserID, isAdmin, req.Role == repository.TeacherRolePrimary); err != nil {
		return nil, err
	}

	// Check teacher exists
	exists, err := s.teacherRepo.Exists(ctx, req.TeacherID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, errors.New("teacher not found")
	}
	if err := s.requireOrgMemberTeacher(ctx, classID, req.TeacherID, isAdmin); err != nil {
		return nil, err
	}

	// Check if teacher is already assigned to this class
	alreadyAssigned, err := s.classRepo.TeacherClassExists(ctx, classID, req.TeacherID)
	if err != nil {
		return nil, err
	}
	if alreadyAssigned {
		return nil, errors.New("teacher is already assigned to this class")
	}

	resolver, err := s.newTeacherRoleResolver(ctx, classID)
	if err != nil {
		return nil, err
	}
	role, err := resolver.resolve(req.Role)
	if err != nil {
		return nil, err
	}

	tc := &model.TeacherClass{
		ID:        uuid.New(),
		TeacherID: req.TeacherID,
		ClassID:   classID,
		Role:      role,
	}

	if err := s.classRepo.AssignTeacher(ctx, tc); err != nil {
		return nil, mapPrimaryUniqueViolation(err)
	}
	s.invalidateClassTimetablesByID(ctx, classID, tc.TeacherID)

	return &dto.TeacherClassResponseDTO{
		ID:         tc.ID,
		TeacherID:  tc.TeacherID,
		ClassID:    tc.ClassID,
		Role:       tc.Role,
		AssignedAt: utils.FormatTimestamp(tc.AssignedAt),
	}, nil
}

// AssignTeachers assigns multiple teachers to a class at once
func (s *ClassService) AssignTeachersToClass(ctx context.Context, classID, actorUserID uuid.UUID, isAdmin bool, req dto.AssignTeachersDTO) ([]dto.TeacherClassResponseDTO, error) {
	if err := s.ensureOwnerWritable(ctx, classID, actorUserID, isAdmin); err != nil {
		return nil, err
	}
	setsPrimary := false
	for _, t := range req.Teachers {
		setsPrimary = setsPrimary || t.Role == repository.TeacherRolePrimary
	}
	if err := s.ensureOrgClassStaffing(ctx, classID, actorUserID, isAdmin, setsPrimary); err != nil {
		return nil, err
	}

	// Validate all teachers and check for duplicates
	resolver, err := s.newTeacherRoleResolver(ctx, classID)
	if err != nil {
		return nil, err
	}
	tcs := make([]*model.TeacherClass, 0, len(req.Teachers))
	for _, t := range req.Teachers {
		// Check teacher exists
		exists, err := s.teacherRepo.Exists(ctx, t.TeacherID)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, errors.New("teacher not found: " + t.TeacherID.String())
		}
		if err := s.requireOrgMemberTeacher(ctx, classID, t.TeacherID, isAdmin); err != nil {
			return nil, err
		}

		// Check if teacher is already assigned
		alreadyAssigned, err := s.classRepo.TeacherClassExists(ctx, classID, t.TeacherID)
		if err != nil {
			return nil, err
		}
		if alreadyAssigned {
			return nil, errors.New("teacher is already assigned to this class: " + t.TeacherID.String())
		}

		role, err := resolver.resolve(t.Role)
		if err != nil {
			return nil, err
		}

		tcs = append(tcs, &model.TeacherClass{
			ID:        uuid.New(),
			TeacherID: t.TeacherID,
			ClassID:   classID,
			Role:      role,
		})
	}

	if err := s.classRepo.AssignTeachers(ctx, tcs); err != nil {
		return nil, mapPrimaryUniqueViolation(err)
	}
	teacherIDs := make([]uuid.UUID, len(tcs))
	for i, tc := range tcs {
		teacherIDs[i] = tc.TeacherID
	}
	s.invalidateClassTimetablesByID(ctx, classID, teacherIDs...)

	result := make([]dto.TeacherClassResponseDTO, len(tcs))
	for i, tc := range tcs {
		result[i] = dto.TeacherClassResponseDTO{
			ID:         tc.ID,
			TeacherID:  tc.TeacherID,
			ClassID:    tc.ClassID,
			Role:       tc.Role,
			AssignedAt: utils.FormatTimestamp(tc.AssignedAt),
		}
	}

	return result, nil
}

func (s *ClassService) RemoveTeacherFromClass(ctx context.Context, classID, teacherID, actorUserID uuid.UUID, isAdmin bool) error {
	if err := s.ensureOwnerWritable(ctx, classID, actorUserID, isAdmin); err != nil {
		return err
	}
	if err := s.ensureOrgClassStaffing(ctx, classID, actorUserID, isAdmin, false); err != nil {
		return err
	}

	// Check teacher-class assignment exists
	exists, err := s.classRepo.TeacherClassExists(ctx, classID, teacherID)
	if err != nil {
		return err
	}
	if !exists {
		return errors.New("teacher is not assigned to this class")
	}
	if err := s.ensureTeacherRemovable(ctx, classID, teacherID, actorUserID); err != nil {
		return err
	}
	if err := s.ensureTeacherRemovableRole(ctx, classID, teacherID); err != nil {
		return err
	}

	if err := s.classRepo.RemoveTeacher(ctx, classID, teacherID); err != nil {
		return err
	}
	s.invalidateClassTimetablesByID(ctx, classID, teacherID)
	return nil
}

// invalidateClassTimetablesByID như invalidateTimetables khi chỉ có id lớp (đọc lớp để biết tổ chức). Lỗi đọc chỉ ghi log.
func (s *ClassService) invalidateClassTimetablesByID(ctx context.Context, classID uuid.UUID, userIDs ...uuid.UUID) {
	if s.timetableCache == nil {
		return
	}
	class, err := s.classRepo.GetByID(ctx, classID)
	if err != nil {
		log.Printf("[TimetableCache] đọc lớp %s để xoá cache lịch: %v", classID, err)
		return
	}
	s.invalidateTimetables(ctx, class, userIDs...)
}

// ErrPersonalClassSelfRemoval (Discord #5): mã theo contract mobile (không tiền tố ERR_).
var ErrPersonalClassSelfRemoval = apperr.ForbiddenCode("PERSONAL_CLASS_SELF_REMOVAL",
	"Bạn không thể tự gỡ mình khỏi lớp cá nhân.")

// ensureTeacherRemovable (Discord #5): lớp cá nhân (organization_id NULL) chỉ có giảng viên chủ, nên giảng viên tự gỡ
// chính mình làm lớp mất giảng viên. Chặn đúng trường hợp đó. Lớp tổ chức không áp luật này: tổ chức còn người quản lý
// gán lại giảng viên được.
func (s *ClassService) ensureTeacherRemovable(ctx context.Context, classID, teacherID, actorUserID uuid.UUID) error {
	if teacherID != actorUserID {
		return nil
	}
	class, err := s.classRepo.GetByID(ctx, classID)
	if err != nil {
		return err
	}
	if class != nil && class.OrganizationID == nil {
		return ErrPersonalClassSelfRemoval
	}
	return nil
}

func (s *ClassService) GetTeachersByClass(ctx context.Context, classID, actorUserID uuid.UUID, isAdmin bool, page, pageSize int) (*dto.TeacherClassListResponseDTO, error) {
	// S5 (review S4, M-7): danh sách giảng viên của lớp chỉ thành viên lớp, người quản lý lớp và admin; người khác 404.
	if err := s.ensureVisible(ctx, classID, actorUserID, isAdmin); err != nil {
		return nil, err
	}
	// Check class exists
	class, err := s.classRepo.GetByID(ctx, classID)
	if err != nil {
		return nil, err
	}
	if class == nil {
		return nil, errors.New("class not found")
	}

	// Kẹp (không reset) page_size quá trần về 100 và trả đúng giá trị đã kẹp trong metadata.
	page, pageSize = utils.NormalizePagination(page, pageSize)

	teachers, total, err := s.classRepo.GetTeachers(ctx, classID, page, pageSize)
	if err != nil {
		return nil, err
	}

	result := make([]dto.TeacherClassResponseDTO, len(teachers))
	for i, tc := range teachers {
		result[i] = dto.TeacherClassResponseDTO{
			ID:         tc.ID,
			TeacherID:  tc.TeacherID,
			ClassID:    tc.ClassID,
			Role:       tc.Role,
			AssignedAt: utils.FormatTimestamp(tc.AssignedAt),
			Teacher: &dto.TeacherResponseDTO{
				ID:       tc.Teacher.ID,
				UserName: tc.Teacher.UserName,
				FullName: tc.Teacher.FullName,
			},
		}
	}

	return &dto.TeacherClassListResponseDTO{
		Teachers: result,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}, nil
}

// Student-Class

func (s *ClassService) EnrollStudentToClass(ctx context.Context, classID, actorUserID uuid.UUID, isAdmin bool, req dto.EnrollStudentDTO) (*dto.StudentClassResponseDTO, error) {
	if err := s.requireClassWritable(ctx, classID, actorUserID, isAdmin); err != nil {
		return nil, err
	}

	// Check class exists
	class, err := s.classRepo.GetByID(ctx, classID)
	if err != nil {
		return nil, err
	}
	if class == nil {
		return nil, errors.New("class not found")
	}

	// Check student exists
	exists, err := s.studentRepo.Exists(ctx, req.StudentID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, errors.New("student not found")
	}

	// Lớp của tổ chức KHÔNG gắn khoá chỉ nhận thành viên của tổ chức (giữ ít nhất một vai tổ chức đang hoạt động, cùng điều kiện
	// với giảng viên: requireOrgMemberTeacher). Lớp gắn khoá giữ luật B2C của QA-B-10 bên dưới: người mua khoá của tổ chức
	// (chưa là thành viên) vẫn vào được lớp. Áp cho mọi người gọi kể cả admin.
	if orgEnrollNeedsMembership(class) {
		member, err := s.classRepo.ActiveOrgMemberExists(ctx, req.StudentID, *class.OrganizationID)
		if err != nil {
			return nil, err
		}
		if !member {
			return nil, ErrStudentNotOrgMember
		}
	}

	// QA-B-10: lớp gắn khoá chỉ nhận người đã có ghi danh khoá (mua hoặc khoá miễn phí) — áp cho mọi người gọi, kể cả
	// admin, để số học viên của lớp không vượt danh sách thành viên của khoá.
	if class.CourseID != nil {
		enrolled, err := s.studentRepo.IsEnrolledInCourse(ctx, req.StudentID, *class.CourseID)
		if err != nil {
			return nil, err
		}
		if !enrolled {
			return nil, ErrStudentNotEnrolledInCourse
		}
	}

	// Check if student is already enrolled
	alreadyEnrolled, err := s.classRepo.StudentClassExists(ctx, classID, req.StudentID)
	if err != nil {
		return nil, err
	}
	if alreadyEnrolled {
		return nil, errors.New("student is already enrolled in this class")
	}

	sc := &model.StudentClass{
		ID:        uuid.New(),
		StudentID: req.StudentID,
		ClassID:   classID,
		Status:    "active",
	}

	// Use EnrollStudentWithLock to prevent race condition when checking MaxStudents
	if err := s.classRepo.EnrollStudentWithLock(ctx, sc, class.MaxStudents); err != nil {
		return nil, mapCourseClassConflict(err)
	}
	s.invalidateTimetables(ctx, class, req.StudentID)
	if s.joinNotifier != nil {
		s.joinNotifier.NotifyStudentJoinedClass(ctx, req.StudentID, class)
	}

	return &dto.StudentClassResponseDTO{
		ID:         sc.ID,
		StudentID:  sc.StudentID,
		ClassID:    sc.ClassID,
		EnrolledAt: utils.FormatTimestamp(sc.EnrolledAt),
		Status:     sc.Status,
	}, nil
}

func (s *ClassService) RemoveStudentFromClass(ctx context.Context, classID, studentID, actorUserID uuid.UUID, isAdmin bool) error {
	if err := s.requireClassWritable(ctx, classID, actorUserID, isAdmin); err != nil {
		return err
	}

	// Check class exists
	class, err := s.classRepo.GetByID(ctx, classID)
	if err != nil {
		return err
	}
	if class == nil {
		return errors.New("class not found")
	}

	// Check student-class enrollment exists
	exists, err := s.classRepo.StudentClassExists(ctx, classID, studentID)
	if err != nil {
		return err
	}
	if !exists {
		return errors.New("student is not enrolled in this class")
	}

	// Chốt 05/12/2026 (class_student_remove_rules.go): kiểm SAU quyền quản lý lớp (người lạ vẫn nhận 404) và sau khi biết học
	// viên có trong lớp. Chỉ admin hệ thống được gỡ, và chỉ học viên chưa thanh toán khoá của lớp.
	if !isAdmin {
		return ErrClassStudentRemoveForbidden
	}
	if class.CourseID != nil {
		paid, err := s.classRepo.StudentPaidForCourse(ctx, studentID, *class.CourseID)
		if err != nil {
			return err
		}
		if paid {
			return ErrClassStudentPaid
		}
	}

	if err := s.classRepo.RemoveStudent(ctx, classID, studentID); err != nil {
		return err
	}
	s.invalidateTimetables(ctx, class, studentID)
	// Gỡ học viên nhả một chỗ: lớp đang đầy có thể còn chỗ trở lại.
	s.notifyIntakeIfCourseOpen(ctx, class)
	return nil
}

func (s *ClassService) GetStudentsByClass(ctx context.Context, classID, actorUserID uuid.UUID, isAdmin bool, page, pageSize int) (*dto.StudentClassListResponseDTO, error) {
	// H-11 + S4: danh sách học sinh chỉ cho thành viên lớp (học viên, giảng viên), người quản lý lớp và admin;
	// người khác nhận 404 (không dò được lớp nào tồn tại, không lấy được tên học sinh lớp khác).
	if err := s.ensureVisible(ctx, classID, actorUserID, isAdmin); err != nil {
		return nil, err
	}

	// Check class exists
	class, err := s.classRepo.GetByID(ctx, classID)
	if err != nil {
		return nil, err
	}
	if class == nil {
		return nil, errors.New("class not found")
	}

	// Kẹp (không reset) page_size quá trần về 100 và trả đúng giá trị đã kẹp trong metadata.
	page, pageSize = utils.NormalizePagination(page, pageSize)

	students, total, err := s.classRepo.GetStudents(ctx, classID, page, pageSize)
	if err != nil {
		return nil, err
	}

	result := make([]dto.StudentClassResponseDTO, len(students))
	for i, sc := range students {
		result[i] = dto.StudentClassResponseDTO{
			ID:         sc.ID,
			StudentID:  sc.StudentID,
			ClassID:    sc.ClassID,
			EnrolledAt: utils.FormatTimestamp(sc.EnrolledAt),
			Status:     sc.Status,
			UserName:   sc.Student.UserName,
			FullName:   sc.Student.FullName,
			AvatarURL:  sc.Student.AvatarURL,
		}
	}

	return &dto.StudentClassListResponseDTO{
		Students: result,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}, nil
}

func (s *ClassService) GetClassesByCourseID(ctx context.Context, courseID uuid.UUID) ([]dto.ClassResponseDTO, error) {
	classes, err := s.classRepo.GetByCourseID(ctx, courseID)
	if err != nil {
		return nil, err
	}
	result := make([]dto.ClassResponseDTO, len(classes))
	for i, c := range classes {
		result[i] = *s.toClassResponseDTO(ctx, &c)
	}
	return result, nil
}

// GetTeacherStudents (P1 QA 260927 teacher): chuyển sang TeacherService (dựa trên enrollment
// khoá học, không chỉ lớp) — xem teacher_service.go. Method này đã bị xoá khỏi đây vì không còn
// caller nào khác (grep xác nhận trước khi xoá) và bảng "Quản lý học viên" luôn trống với giáo
// viên chưa tạo lớp, dù khoá của họ đã có hàng nghìn học viên mua qua enrollment.

func (s *ClassService) toClassResponseDTO(ctx context.Context, class *model.Class) *dto.ClassResponseDTO {
	teacherCount, _ := s.classRepo.GetTeacherCount(ctx, class.ID)
	studentCount, _ := s.classRepo.GetStudentCount(ctx, class.ID)

	return &dto.ClassResponseDTO{
		ID:             class.ID,
		Name:           class.Name,
		Description:    class.Description,
		CourseID:       class.CourseID,
		OrganizationID: class.OrganizationID,
		RoomID:         class.RoomID,
		Status:         class.Status,
		MaxStudents:    class.MaxStudents,
		StartDate:      class.StartDate,
		EndDate:        class.EndDate,
		IsEnded:        isClassEnded(class, time.Now()),
		TeacherCount:   teacherCount,
		StudentCount:   studentCount,
		CreatedAt:      utils.FormatTimestamp(class.CreatedAt),
		UpdatedAt:      utils.FormatTimestamp(class.UpdatedAt),
	}
}

// isClassEnded (QA-B-12): lớp đang "active" mà end_date đã qua. end_date là cột DATE (ngày lịch, không múi giờ) và là
// ngày học CUỐI, nên lớp chỉ kết thúc khi ngày hiện tại theo giờ VN đã sang ngày sau end_date. So chuỗi YYYY-MM-DD để
// không phụ thuộc múi giờ mà driver gán cho giá trị DATE. Lớp nháp/lưu trữ có trạng thái riêng nên không gắn cờ này.
func isClassEnded(class *model.Class, now time.Time) bool {
	if class.Status != "active" || class.EndDate == nil {
		return false
	}
	return now.In(vnZone).Format("2006-01-02") > class.EndDate.Format("2006-01-02")
}

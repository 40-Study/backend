package service

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

// ErrNotCourseOwner được handler ánh xạ sang HTTP 403 — dùng chung message với
// pattern "forbidden: not the owner" đã có sẵn ở discussion_service.go/review_service.go.
var ErrNotCourseOwner = errors.New("forbidden: not the owner")

// ErrDiscountPriceInvalid (L1, quyết định 02/10): discount_price phải > 0 và < price. Muốn bỏ khuyến
// mãi thì gửi null (UpdateCourseDTO.UnmarshalJSON → DiscountPriceCleared), KHÔNG gửi 0. Trước đây
// giá khuyến mãi >= giá gốc vẫn được lưu rồi bị EffectivePrice âm thầm bỏ qua, nên giảng viên tưởng
// đã giảm giá mà người học vẫn trả giá gốc. Handler ánh xạ sang 400 DISCOUNT_PRICE_INVALID.
var ErrDiscountPriceInvalid = errors.New("discount_price must be greater than 0 and less than price; send null to remove the discount")

// ErrPaidCoursePriceInvalid (Q3-09, QA3): khoá có phí (is_free = false) phải có giá > 0; muốn giá 0 thì đặt is_free = true.
// Trước đây wizard tạo khoá "Có phí" với giá bỏ trống thành price = 0 rồi nộp duyệt được. Handler ánh xạ sang 400
// PAID_COURSE_PRICE_INVALID.
var ErrPaidCoursePriceInvalid = errors.New("Khoá học có phí phải có giá lớn hơn 0. Nhập giá bán hoặc chọn miễn phí.")

// validatePaidCoursePrice: khoá có phí thì giá (sau làm tròn 2 chữ số như cột decimal(12,2)) phải > 0.
//
// QA7 review M1: số mũ ngoài biên bị từ chối TRƯỚC Round (Round rescale về 10^|exp|, 1e20000000 tốn ~2 s CPU).
func validatePaidCoursePrice(isFree bool, price decimal.Decimal) error {
	if isFree {
		return nil
	}
	if !utils.DecimalExponentWithinBounds(price) || !price.Round(2).IsPositive() {
		return ErrPaidCoursePriceInvalid
	}
	return nil
}

// validateDiscountPrice kiểm discount có hợp lệ so với price không (0 < discount < price).
//
// So sánh trên giá trị ĐÃ LÀM TRÒN 2 chữ số, đúng như cột decimal(12,2) của Postgres (làm tròn
// half-away-from-zero, giống decimal.Round): 99.999 so với giá 100 sẽ được DB lưu thành 100.00 =
// giá gốc, tức khuyến mãi vô hiệu mà EffectivePrice âm thầm bỏ qua. Nếu so trước khi làm tròn thì
// 99.999 < 100 lọt qua validate (L1 MINOR 1).
//
// QA7 review M1: số mũ ngoài biên bị từ chối TRƯỚC Round/so sánh (cùng lý do validatePaidCoursePrice).
func validateDiscountPrice(price, discount decimal.Decimal) error {
	if !utils.DecimalExponentWithinBounds(price) || !utils.DecimalExponentWithinBounds(discount) {
		return ErrDiscountPriceInvalid
	}
	price, discount = price.Round(2), discount.Round(2)
	if !discount.IsPositive() || !discount.LessThan(price) {
		return ErrDiscountPriceInvalid
	}
	return nil
}

// ErrCourseLockedForReview (Q5, QA vòng 2 — D3): khoá đang chờ duyệt thì KHÔNG ai được sửa thông
// tin, chương, bài hay nội dung bài (kể cả admin): admin phải duyệt đúng nội dung giảng viên đã
// gửi. Giảng viên muốn sửa thì "Rút yêu cầu duyệt" (POST /courses/:id/withdraw-review) để đưa khoá
// về draft trước. Handler ánh xạ sang 409 COURSE_PENDING_REVIEW.
var ErrCourseLockedForReview = errors.New("course is pending review, withdraw the review request before editing")

// ensureCourseEditable — gọi SAU khi đã kiểm chủ sở hữu (người lạ nhận 403, không biết trạng
// thái khoá của người khác), TRƯỚC mọi thao tác ghi trên khoá và nội dung của nó.
func ensureCourseEditable(ctx context.Context, course *model.Course, isAdmin bool) error {
	if course.Status == model.CourseStatusPendingReview {
		return ErrCourseLockedForReview
	}
	if isAdmin {
		return nil
	}
	// Khoá của tổ chức: phí sàn tính theo TỔ CHỨC (hết hạn thì khoá chỉ đọc với mọi người trừ admin), không theo đăng ký
	// giảng viên cá nhân của tác giả.
	if course.OrganizationID != nil {
		if orgFeeLocked(ctx, *course.OrganizationID) {
			return ErrPartnerFeeExpiredManage
		}
		return nil
	}
	// Phí sàn: giảng viên chủ khoá hết hạn không sửa được khoá dù đang ở vai nào (đổi vai không né được khoá).
	return ensureInstructorPartnerActive(ctx, course.InstructorID)
}

// ErrCourseHidden — cùng thông điệp "course not found" mà các handler đọc khoá/chương/bài vốn đã
// map sang 404: người không có quyền xem khoá chưa xuất bản nhận y hệt như khoá không tồn tại.
var ErrCourseHidden = errors.New("course not found")

// canViewCourse (D4, QA vòng 2): khoá nháp/chờ duyệt/bị từ chối chỉ chủ khoá, admin hệ thống và
// người đã ghi danh xem được. Trước bản vá, mọi route đọc (GET /courses/:id, /courses/:id/sections,
// /sections/:id...) chỉ cần đăng nhập, nên giảng viên khác đọc được khoá nháp và giáo trình của
// nhau. Giữ "enrolled" vì khoá đã bán có thể bị đưa về nháp (archived -> draft) mà học viên cũ vẫn
// phải vào học được. Review QA2 H2: khoá archived (ngừng bán) cũng chỉ còn mở cho chủ khoá/admin/người đã ghi danh; chỉ published mở cho mọi người.
//
// Liệt kê TƯỜNG MINH các trạng thái riêng tư (denylist) thay vì allowlist: cột status có CHECK
// constraint theo model.CourseStatuses nên dữ liệu thật chỉ có 5 giá trị, và
// TestCanViewCourse_EveryStatusClassified đỏ ngay khi có trạng thái mới chưa được xếp loại.
func canViewCourse(course *model.Course, viewerID uuid.UUID, isAdmin, enrolled bool) bool {
	if !isInsiderOnlyCourseStatus(course.Status) {
		return true
	}
	return isAdmin || enrolled || (viewerID != uuid.Nil && course.InstructorID == viewerID)
}

// isPrivateCourseStatus — khoá chưa (hoặc chưa được) xuất bản: chỉ người trong cuộc được xem.
func isPrivateCourseStatus(status string) bool {
	switch status {
	case model.CourseStatusDraft, model.CourseStatusPendingReview, model.CourseStatusRejected:
		return true
	}
	return false
}

// isEnrolledInCourse — cùng nguồn enrollment mà gatherLessonLockInput dùng, cho các đường đọc
// không cần cả LessonLockInput (vd GetSectionByID).
func isEnrolledInCourse(ctx context.Context, enrollmentRepo repository.EnrollmentRepositoryInterface, userID, courseID uuid.UUID) (bool, error) {
	if userID == uuid.Nil {
		return false, nil
	}
	enrollment, err := enrollmentRepo.GetByUserAndCourse(ctx, userID, courseID)
	if err != nil {
		return false, err
	}
	return enrollment != nil, nil
}

type CourseServiceInterface interface {
	CreateCourse(ctx context.Context, req dto.CreateCourseDTO) (*dto.CourseResponseDTO, error)
	GetAllCourses(ctx context.Context, params dto.CourseFilterParams) (*dto.CourseListResponseDTO, error)
	// GetCourseByID (C-1, review vòng 2): userID/isAdmin dùng để tính khoá cho TỪNG bài — trước
	// bản vá này hàm KHÔNG nhận userID và trả thẳng les.Contents cho bất kỳ ai đã đăng nhập, nên
	// GET /courses/:id là đường vòng lộ contents[].video_url bỏ qua hoàn toàn ResolveLessonLock
	// (đúng lớp lỗ của B-2, chỉ khác endpoint). Xem chú thích ở phần thân hàm.
	GetCourseByID(ctx context.Context, id, userID uuid.UUID, isAdmin bool) (*dto.CourseDetailDTO, error)
	// GetCourseBySlug: viewerID/isAdmin (uuid.Nil/false cho khách) quyết định khoá archived có mở ra hay không: trang học
	// của người ĐÃ ghi danh gọi route này theo slug (smoke QA2 13/10).
	GetCourseBySlug(ctx context.Context, slug string, viewerID uuid.UUID, isAdmin bool) (*dto.CourseDetailDTO, error)
	UpdateCourse(ctx context.Context, id, actorUserID uuid.UUID, isAdmin bool, req dto.UpdateCourseDTO) (*dto.CourseResponseDTO, error)
	DeleteCourse(ctx context.Context, id, actorUserID uuid.UUID, isAdmin bool) error
}

type CourseService struct {
	courseRepo   repository.CourseRepositoryInterface
	categoryRepo repository.CategoryRepositoryInterface
	tagRepo      repository.TagRepositoryInterface
	// enrollmentRepo (C-1, review vòng 2): cần cho gatherLessonLockInput khi GetCourseByID phải
	// tính locked/lock_reason/progress theo người đang xem — cùng nguồn dữ liệu mà SectionService
	// và LessonService đã dùng, không tự tra bằng đường khác.
	enrollmentRepo repository.EnrollmentRepositoryInterface
	// intake: đếm học viên đang chờ khai giảng cho response của chủ khoá/admin (nil = không trả intake_subscriber_count).
	intake IntakePendingCounter
	// partnerGate: ẩn khoá của giảng viên hết hạn phí sàn với người chưa ghi danh. nil = không ẩn.
	partnerGate PartnerGate
	// orgs/authz/teachers (WithOrgAccess): quyền theo tổ chức trên khoá. nil = không ai được nâng quyền.
	orgs     courseOrgStore
	authz    ClassAuthorizer
	teachers repository.TeacherRepositoryInterface
}

// IntakePendingCounter: số học viên đang chờ khai giảng của khoá (CourseIntakeService).
type IntakePendingCounter interface {
	PendingCount(ctx context.Context, courseID uuid.UUID) (int, error)
}

// WithIntakeCounter nối bộ đếm người chờ khai giảng (setter, không đổi chữ ký constructor).
func (s *CourseService) WithIntakeCounter(c IntakePendingCounter) *CourseService {
	s.intake = c
	return s
}

func NewCourseService(
	courseRepo repository.CourseRepositoryInterface,
	categoryRepo repository.CategoryRepositoryInterface,
	tagRepo repository.TagRepositoryInterface,
	enrollmentRepo repository.EnrollmentRepositoryInterface,
) *CourseService {
	return &CourseService{
		courseRepo:     courseRepo,
		categoryRepo:   categoryRepo,
		tagRepo:        tagRepo,
		enrollmentRepo: enrollmentRepo,
	}
}

func (s *CourseService) CreateCourse(ctx context.Context, req dto.CreateCourseDTO) (*dto.CourseResponseDTO, error) {
	// Khoá dưới danh nghĩa tổ chức: quyền theo đúng tổ chức, phí sàn tính theo tổ chức; khoá cá nhân giữ luật cũ
	// (phí sàn: giảng viên hết hạn không tạo khoá mới, dù đang ở vai nào).
	if req.OrganizationID != nil {
		if err := s.ensureCanCreateOrgCourse(ctx, req.InstructorID, *req.OrganizationID, req.CreatorHasCoursesCreate); err != nil {
			return nil, err
		}
	} else if err := ensureInstructorPartnerActive(ctx, req.InstructorID); err != nil {
		return nil, err
	}
	// Q3-09: is_free bỏ trống nghĩa là khoá có phí (mặc định của model), nên giá phải > 0.
	if err := validatePaidCoursePrice(req.IsFree != nil && *req.IsFree, req.Price); err != nil {
		return nil, err
	}
	// Kiểm giá TRƯỚC mọi truy vấn: lỗi đầu vào không cần chạm DB. Tạo mới gửi null/bỏ trống = không
	// khuyến mãi (hợp lệ), chỉ giá trị có mặt mới bị kiểm.
	if req.DiscountPrice != nil {
		if err := validateDiscountPrice(req.Price, *req.DiscountPrice); err != nil {
			return nil, err
		}
	}
	if req.CategoryID != nil {
		exists, err := s.categoryRepo.Exists(ctx, *req.CategoryID)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, apperr.BadRequest("Danh mục không tồn tại.")
		}
	}

	level := req.Level
	if level == "" {
		level = "beginner"
	}
	deliveryMode := req.DeliveryMode
	if deliveryMode == "" {
		deliveryMode = model.CourseDeliveryModeSelfPaced
	}
	language := req.Language
	if language == "" {
		language = "vi"
	}

	slug, err := utils.GenerateUniqueSlug(req.Title, func(slug string) (bool, error) {
		return s.courseRepo.SlugExists(ctx, slug)
	})
	if err != nil {
		return nil, err
	}

	course := &model.Course{
		InstructorID:      req.InstructorID,
		OrganizationID:    req.OrganizationID,
		CategoryID:        req.CategoryID,
		Title:             req.Title,
		Slug:              slug,
		ShortDescription:  req.ShortDescription,
		Description:       req.Description,
		ThumbnailURL:      req.ThumbnailURL,
		PreviewVideoURL:   req.PreviewVideoURL,
		Level:             level,
		DeliveryMode:      deliveryMode,
		Language:          language,
		Price:             req.Price,
		DiscountPrice:     req.DiscountPrice,
		DiscountExpiresAt: req.DiscountExpiresAt,
		Requirements:      req.Requirements,
		Objectives:        req.Objectives,
		TargetAudience:    req.TargetAudience,
		Status:            "draft",
	}

	if req.IsFree != nil {
		course.IsFree = *req.IsFree
	}

	if err := s.courseRepo.Create(ctx, course); err != nil {
		return nil, err
	}

	if len(req.TagIDs) > 0 {
		tags, err := s.tagRepo.GetByIDs(ctx, req.TagIDs)
		if err != nil {
			return nil, err
		}
		if err := s.courseRepo.ReplaceTags(ctx, course, tags); err != nil {
			return nil, err
		}
		course.Tags = tags
	}

	return s.toCourseResponseDTO(course), nil
}

func (s *CourseService) GetAllCourses(ctx context.Context, params dto.CourseFilterParams) (*dto.CourseListResponseDTO, error) {
	if params.Page < 1 {
		params.Page = 1
	}
	params.PageSize = utils.ClampPageSize(params.PageSize, 20, 100)

	dbParams := repository.CourseFilterDBParams{
		CategoryID:     params.CategoryID,
		InstructorID:   params.InstructorID,
		OrganizationID: params.OrganizationID,
		OrgApproval:    params.OrgApproval,
		Level:          params.Level,
		Status:         params.Status,
		Keyword:        params.Keyword,
		IsFree:         params.IsFree,
		IsFeatured:     params.IsFeatured,
		MinPrice:       params.MinPrice,
		MaxPrice:       params.MaxPrice,
		TagIDs:         params.TagIDs,
		// Cửa hàng công khai: ẩn khoá của giảng viên đang hết hạn phí sàn.
		HideLockedPartners: params.HideLockedPartners,
		Page:               params.Page,
		PageSize:           params.PageSize,
	}

	courses, total, err := s.courseRepo.GetAll(ctx, dbParams)
	if err != nil {
		return nil, err
	}

	courseDTOs := make([]dto.CourseResponseDTO, len(courses))
	for i := range courses {
		courseDTOs[i] = *s.toCourseResponseDTO(&courses[i])
	}

	return &dto.CourseListResponseDTO{
		Courses:  courseDTOs,
		Total:    total,
		Page:     params.Page,
		PageSize: params.PageSize,
	}, nil
}

// GetCourseByID (C-1, review vòng 2): bản trước trả thẳng les.Contents cho MỌI người đã đăng nhập
// — không enroll, không kiểm khoá — nên đây là đường vòng lấy contents[].video_url của một bài
// đang bị khoá (đúng lớp lỗ của B-2 ở GET /lessons/:id, chỉ khác endpoint). Bản này dùng LẠI
// đúng đường khoá của LessonService.GetLessonByID (gatherLessonLockInput + ResolveLessonLock,
// xem lesson_lock.go và lesson_service.go:resolveLessonByIDLock): bài bị khoá trả contents RỖNG
// kèm locked/lock_reason/progress, bài mở trả contents đầy đủ — nên giảng viên sở hữu khoá học
// (BypassLock) vẫn thấy video_url như trang quản lý khoá của họ cần.
func (s *CourseService) GetCourseByID(ctx context.Context, id, userID uuid.UUID, isAdmin bool) (*dto.CourseDetailDTO, error) {
	course, err := s.courseRepo.GetDetailByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if course == nil {
		return nil, apperr.NotFound("Không tìm thấy khoá học.")
	}

	// Một lần cho CẢ khoá học, không phải mỗi bài một lần: enrollment/thứ tự bài/progress là dữ
	// liệu của (người dùng, khoá học), không đổi giữa các bài — lặp lại trong vòng lặp là N+1
	// truy vấn trên chính endpoint này. Cùng cách SectionService.GetAllSections đang làm.
	// Khoá của tổ chức: người đọc theo tổ chức (xem / quản lý / duyệt nội bộ) mở được khoá nháp, chờ duyệt, lưu trữ và không bị
	// khoá bài; đường dẫn video gốc vẫn chỉ cho chủ khoá và admin (original).
	orgRead, err := s.orgCourseReadable(ctx, course, userID)
	if err != nil {
		return nil, err
	}
	original := isAdmin || course.InstructorID == userID
	bypass := original || orgRead
	// Phí sàn: route này trả cả nội dung bài (video) cho người đã ghi danh, nên khoá của giảng viên hết hạn chặn hẳn
	// (PARTNER_FEE_EXPIRED) với mọi người trừ chủ khoá/admin.
	if !bypass && s.partnerGate != nil && s.partnerGate.CourseLocked(ctx, course.ID) {
		return nil, ErrPartnerLocked
	}
	lockInput, err := gatherLessonLockInput(ctx, s.enrollmentRepo, userID, course.ID, course.Sequential, bypass)
	if err != nil {
		return nil, err
	}
	if !canViewCourse(course, userID, isAdmin || orgRead, lockInput.Enrolled) {
		return nil, ErrCourseHidden
	}

	detail := &dto.CourseDetailDTO{
		CourseResponseDTO: *s.toCourseResponseDTO(course),
		IsEnrolled:        lockInput.Enrolled,
		EnrollmentID:      lockInput.EnrollmentID,
	}

	// Chỉ chủ khoá/admin (bypass) thấy số người đang chờ khai giảng; phản hồi công khai (GetCourseBySlug) không có.
	if bypass && s.intake != nil {
		pending, err := s.intake.PendingCount(ctx, course.ID)
		if err != nil {
			return nil, err
		}
		detail.IntakeSubscriberCount = &pending
	}

	viewer := videoViewer{userID: userID, original: original}
	sections := make([]dto.SectionResponseDTO, len(course.Sections))
	for i, sec := range course.Sections {
		lessons := make([]dto.LessonResponseDTO, len(sec.Lessons))
		for j, les := range sec.Lessons {
			locked, reason, progress := ResolveLessonLock(les.ID, lockInput)
			if locked {
				// Bài bị khoá: KHÔNG truyền les.Contents — đó chính là đường lộ video_url mà bản
				// vá này đóng lại. Vẫn trả metadata + locked/lock_reason/progress để client dựng
				// được danh sách khoá (không trả lỗi, giống GetLessonByID).
				lessons[j] = s.toLessonResponseDTO(&les, nil, withheldVideoViewer)
			} else {
				lessons[j] = s.toLessonResponseDTO(&les, les.Contents, viewer)
			}
			lessons[j].Locked = locked
			lessons[j].LockReason = reason
			lessons[j].Progress = progress
		}
		sections[i] = dto.SectionResponseDTO{
			ID:           sec.ID,
			CourseID:     sec.CourseID,
			Title:        sec.Title,
			Description:  sec.Description,
			DisplayOrder: sec.DisplayOrder,
			Lessons:      lessons,
			CreatedAt:    sec.CreatedAt,
			UpdatedAt:    sec.UpdatedAt,
		}
	}
	detail.Sections = sections

	return detail, nil
}

// GetCourseBySlug retrieves course detail by its URL slug
func (s *CourseService) GetCourseBySlug(ctx context.Context, slug string, viewerID uuid.UUID, isAdmin bool) (*dto.CourseDetailDTO, error) {
	course, err := s.courseRepo.GetDetailBySlug(ctx, slug)
	if err != nil {
		return nil, err
	}
	// ErrCourseHidden (không phải errors.New trần): handler chỉ map sentinel này sang 404, lỗi khác là 500.
	if course == nil {
		return nil, ErrCourseHidden
	}
	// Khoá published: ai cũng xem. Khoá nháp/chờ duyệt/bị từ chối/archived: chỉ chủ khoá, admin và người ĐÃ ghi danh
	// (cùng canViewCourse với mọi đường đọc khác); người khác nhận 404 như khoá không tồn tại.
	// Discord #3: tra enrollment cho MỌI khoá (không chỉ khoá riêng tư) vì response cần is_enrolled;
	// vẫn đúng một truy vấn, và khách (uuid.Nil) không chạm DB.
	enrollment, err := viewerEnrollment(ctx, s.enrollmentRepo, viewerID, course.ID)
	if err != nil {
		return nil, err
	}
	// Khoá của tổ chức: người đọc theo tổ chức xem được khoá chưa công khai và khoá đang bị khoá phí sàn.
	orgRead, err := s.orgCourseReadable(ctx, course, viewerID)
	if err != nil {
		return nil, err
	}
	if course.Status != model.CourseStatusPublished && !canViewCourse(course, viewerID, isAdmin || orgRead, enrollment != nil) {
		return nil, ErrCourseHidden
	}
	// Phí sàn: khoá của giảng viên đang hết hạn ẩn khỏi cửa hàng; học viên đã ghi danh vẫn thấy trang khoá (bài học bị
	// chặn ở GetContentsByLessonID với mã PARTNER_FEE_EXPIRED để web báo tạm khoá).
	if enrollment == nil && !isAdmin && !orgRead && course.InstructorID != viewerID && s.partnerGate != nil && s.partnerGate.CourseLocked(ctx, course.ID) {
		return nil, ErrCourseHidden
	}

	detail := &dto.CourseDetailDTO{
		CourseResponseDTO: *s.toCourseResponseDTO(course),
	}
	applyViewerEnrollment(detail, enrollment)

	sections := make([]dto.SectionResponseDTO, len(course.Sections))
	for i, sec := range course.Sections {
		lessons := make([]dto.LessonResponseDTO, len(sec.Lessons))
		for j, les := range sec.Lessons {
			// Public course detail exposes the syllabus, never protected content URLs.
			lessons[j] = s.toLessonResponseDTO(&les, nil, withheldVideoViewer)

			// Phase 1 §2: route nay KHONG co user dang nhap (public, xem truoc khi mua) nen
			// khong biet duoc "bai truoc da completed chua" — chi biet CHAC MOT dieu: nguoi
			// xem CHUA enroll. Bai preview/mien phi luon mo (dung y "bo qua bai preview" cua
			// contract); moi bai con lai khoa voi ly do "not_enrolled". Khong co progress vi
			// khong biet la ai.
			if !les.IsPreview {
				reason := LockReasonNotEnrolled
				lessons[j].Locked = true
				lessons[j].LockReason = &reason
			}
		}
		sections[i] = dto.SectionResponseDTO{
			ID:           sec.ID,
			CourseID:     sec.CourseID,
			Title:        sec.Title,
			Description:  sec.Description,
			DisplayOrder: sec.DisplayOrder,
			Lessons:      lessons,
			CreatedAt:    sec.CreatedAt,
			UpdatedAt:    sec.UpdatedAt,
		}
	}
	detail.Sections = sections

	return detail, nil
}

func (s *CourseService) UpdateCourse(ctx context.Context, id, actorUserID uuid.UUID, isAdmin bool, req dto.UpdateCourseDTO) (*dto.CourseResponseDTO, error) {
	course, err := s.courseRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if course == nil {
		return nil, apperr.NotFound("Không tìm thấy khoá học.")
	}
	// C-12 (audit 260909): trước đây bất kỳ user đăng nhập nào cũng UpdateCourse được khóa
	// học của người khác vì service không nhận/so sánh userID với course.InstructorID.
	// Vòng 2: cho phép SYSTEM_ADMIN override (isAdmin tính sẵn ở handler qua PermissionChecker)
	// để kiểm duyệt/sửa khóa học vi phạm của giảng viên khác.
	// Khoá của tổ chức: người có ORG_COURSES_MANAGE trong đúng tổ chức cũng sửa được (authorizeCourseWrite).
	byOrg, err := s.authorizeCourseWrite(ctx, course, actorUserID, isAdmin, orgCourseWritePerms...)
	if err != nil {
		return nil, err
	}
	if err := ensureCourseEditable(ctx, course, isAdmin); err != nil {
		return nil, err
	}
	reassigned, err := s.applyOrgCourseChanges(ctx, course, actorUserID, isAdmin, byOrg, req)
	if err != nil {
		return nil, err
	}

	// Giá khuyến mãi phải > 0 và < giá (sau cập nhật). Hai trường hợp cần kiểm: (1) request gửi
	// discount_price mới → so với giá sau cập nhật; (2) request đổi giá mà khoá đang có khuyến mãi
	// (không bị xoá cùng request) → khuyến mãi cũ không được thành >= giá mới. Request chỉ sửa
	// tiêu đề... thì KHÔNG kiểm gì, để dữ liệu cũ lệch không chặn việc sửa không liên quan.
	priceAfter := course.Price
	if req.Price != nil {
		priceAfter = *req.Price
	}
	// Q3-09: chỉ kiểm khi request đổi giá hoặc is_free, để dữ liệu cũ (có phí mà giá 0) không chặn việc sửa không liên quan;
	// cổng nộp duyệt (CourseMissingForReview) vẫn chặn khoá như vậy.
	if req.Price != nil || req.IsFree != nil {
		isFreeAfter := course.IsFree
		if req.IsFree != nil {
			isFreeAfter = *req.IsFree
		}
		if err := validatePaidCoursePrice(isFreeAfter, priceAfter); err != nil {
			return nil, err
		}
	}
	switch {
	case req.DiscountPrice != nil:
		if err := validateDiscountPrice(priceAfter, *req.DiscountPrice); err != nil {
			return nil, err
		}
	case req.Price != nil && !req.DiscountPriceCleared && course.DiscountPrice != nil:
		if err := validateDiscountPrice(priceAfter, *course.DiscountPrice); err != nil {
			return nil, err
		}
	}

	if req.CategoryID != nil {
		exists, err := s.categoryRepo.Exists(ctx, *req.CategoryID)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, apperr.BadRequest("Danh mục không tồn tại.")
		}
		course.CategoryID = req.CategoryID
	}

	if req.Title != nil {
		course.Title = *req.Title
		newSlug, err := utils.GenerateUniqueSlug(*req.Title, func(slug string) (bool, error) {
			// Allow the current course to keep its own slug
			if slug == course.Slug {
				return false, nil
			}
			return s.courseRepo.SlugExists(ctx, slug)
		})
		if err != nil {
			return nil, err
		}
		course.Slug = newSlug
	}
	if req.ShortDescription != nil {
		course.ShortDescription = req.ShortDescription
	}
	if req.Description != nil {
		course.Description = req.Description
	}
	if req.ThumbnailURL != nil {
		course.ThumbnailURL = req.ThumbnailURL
	}
	if req.PreviewVideoURL != nil {
		course.PreviewVideoURL = req.PreviewVideoURL
	}
	if req.Level != nil {
		course.Level = *req.Level
	}
	if req.DeliveryMode != nil {
		// Khoá tự học không có lớp: chỉ chặn khi ĐỔI từ cohort sang self_paced mà khoá còn lớp chưa lưu trữ (gửi lại đúng giá trị
		// hiện tại không đổi gì, nên khoá cũ còn lớp vẫn sửa các trường khác được).
		if *req.DeliveryMode == model.CourseDeliveryModeSelfPaced && course.DeliveryMode == model.CourseDeliveryModeCohort {
			live, err := s.courseRepo.CountLiveClasses(ctx, course.ID)
			if err != nil {
				return nil, err
			}
			if live > 0 {
				return nil, ErrCourseHasClasses
			}
		}
		course.DeliveryMode = *req.DeliveryMode
	}
	if req.Language != nil {
		course.Language = *req.Language
	}
	if req.Price != nil {
		course.Price = *req.Price
	}
	if req.DiscountPrice != nil {
		course.DiscountPrice = req.DiscountPrice
	}
	if req.DiscountExpiresAt != nil {
		course.DiscountExpiresAt = req.DiscountExpiresAt
	}
	// Xoá khuyến mãi (đặt SAU hạn để gửi kèm hạn cũng không giữ lại): bỏ luôn hạn khuyến mãi, nếu không còn sót một ngày hết hạn không gắn với giá nào.
	if req.DiscountPriceCleared {
		course.DiscountPrice = nil
		course.DiscountExpiresAt = nil
	}
	if req.Status != nil {
		// Phase 3: PUT không còn được tự xuất bản — chỉ published<->archived/draft thủ công;
		// nộp duyệt/duyệt/từ chối đi qua endpoint riêng (course_status_guard.go).
		if err := ValidateManualCourseStatusChange(course.Status, *req.Status); err != nil {
			return nil, err
		}
		course.Status = *req.Status
	}
	if req.Requirements != nil {
		course.Requirements = req.Requirements
	}
	if req.Objectives != nil {
		course.Objectives = req.Objectives
	}
	if req.TargetAudience != nil {
		course.TargetAudience = req.TargetAudience
	}
	if req.IsFree != nil {
		course.IsFree = *req.IsFree
	}
	if req.IsFeatured != nil {
		course.IsFeatured = *req.IsFeatured
	}
	if req.Sequential != nil {
		course.Sequential = *req.Sequential
	}
	if req.MinVideoPct != nil {
		course.MinVideoPct = *req.MinVideoPct
	}

	if reassigned {
		// Bỏ bản instructor đã preload: Save sẽ ghi lại khoá ngoại theo struct liên kết và đè người phụ trách mới.
		course.Instructor = model.User{}
	}
	if err := s.courseRepo.Update(ctx, course); err != nil {
		return nil, err
	}
	if reassigned {
		if course, err = s.courseRepo.GetByID(ctx, id); err != nil {
			return nil, err
		}
	}

	if req.TagIDs != nil {
		tags, err := s.tagRepo.GetByIDs(ctx, req.TagIDs)
		if err != nil {
			return nil, err
		}
		if err := s.courseRepo.ReplaceTags(ctx, course, tags); err != nil {
			return nil, err
		}
		course.Tags = tags
	}

	return s.toCourseResponseDTO(course), nil
}

func (s *CourseService) DeleteCourse(ctx context.Context, id, actorUserID uuid.UUID, isAdmin bool) error {
	_, err := s.DeleteCourseReportingOrg(ctx, id, actorUserID, isAdmin)
	return err
}

// DeleteCourseReportingOrg xoá khoá như DeleteCourse và trả tổ chức mà người xoá được cấp quyền nhờ COURSES_DELETE_ORG (nil khi
// là chủ khoá hoặc admin), để handler ghi nhật ký tổ chức cho việc xoá hộ khoá của người khác.
func (s *CourseService) DeleteCourseReportingOrg(ctx context.Context, id, actorUserID uuid.UUID, isAdmin bool) (*uuid.UUID, error) {
	course, err := s.courseRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if course == nil {
		return nil, apperr.NotFound("Không tìm thấy khoá học.")
	}
	// C-12 (audit 260909): tương tự UpdateCourse — chỉ giảng viên tạo khóa học hoặc SYSTEM_ADMIN (vòng 2) mới được xóa.
	// Khoá của tổ chức: người có COURSES_DELETE_ORG trong đúng tổ chức cũng xoá được (xoá cứng, còn học viên thì từ chối).
	byOrg, err := s.authorizeCourseWrite(ctx, course, actorUserID, isAdmin, orgCourseDeletePerms...)
	if err != nil {
		return nil, err
	}
	// Q5 (chủ dự án chốt 28/09): khoá đang chờ duyệt cũng không xoá được — giảng viên "Rút yêu
	// cầu duyệt" trước, tránh admin mở hàng chờ ra một khoá đã biến mất.
	if err := ensureCourseEditable(ctx, course, isAdmin); err != nil {
		return nil, err
	}
	if err := s.courseRepo.Delete(ctx, id); err != nil {
		return nil, err
	}
	if byOrg {
		return course.OrganizationID, nil
	}
	return nil, nil
}

func (s *CourseService) toCourseResponseDTO(course *model.Course) *dto.CourseResponseDTO {
	return courseResponseDTO(course)
}

// courseResponseDTO: DTO khoá học của danh sách công khai GET /courses. Hàm tự do (không cần CourseService) để route
// gợi ý khoá cho phụ huynh trả ĐÚNG cùng hình dạng mà không chép lại phép ánh xạ.
func courseResponseDTO(course *model.Course) *dto.CourseResponseDTO {
	resp := &dto.CourseResponseDTO{
		ID:                course.ID,
		InstructorID:      course.InstructorID,
		OrganizationID:    course.OrganizationID,
		CategoryID:        course.CategoryID,
		Title:             course.Title,
		Slug:              course.Slug,
		ShortDescription:  course.ShortDescription,
		Description:       course.Description,
		ThumbnailURL:      course.ThumbnailURL,
		PreviewVideoURL:   course.PreviewVideoURL,
		Level:             course.Level,
		DeliveryMode:      course.DeliveryMode,
		Language:          course.Language,
		Price:             course.Price,
		DiscountPrice:     course.DiscountPrice,
		DiscountExpiresAt: course.DiscountExpiresAt,
		TotalDurationMins: course.TotalDurationMins,
		TotalLessons:      course.TotalLessons,
		TotalStudents:     course.TotalStudents,
		AverageRating:     course.AverageRating,
		TotalReviews:      course.TotalReviews,
		Requirements:      course.Requirements,
		Objectives:        course.Objectives,
		TargetAudience:    course.TargetAudience,
		Status:            course.Status,
		PublishedAt:       course.PublishedAt,
		IsFeatured:        course.IsFeatured,
		IsFree:            course.IsFree,
		CreatedAt:         course.CreatedAt,
		UpdatedAt:         course.UpdatedAt,
		Sequential:        course.Sequential,
		MinVideoPct:       course.MinVideoPct,
		SubmittedAt:       course.SubmittedAt,
		RejectionReason:   course.RejectionReason,
		ReviewedAt:        course.ReviewedAt,
		OrgApprovedAt:     course.OrgApprovedAt,
	}
	if resp.MinVideoPct <= 0 {
		// Dong cu duoc AutoMigrate them cot voi gia tri 0 — tra ve dung nguong THUC TE dang
		// duoc dung (xem defaultMinVideoPct, enrollment_service.go) thay vi mot con so sai.
		resp.MinVideoPct = defaultMinVideoPct
	}

	if course.Instructor.ID != uuid.Nil {
		name := course.Instructor.UserName
		if course.Instructor.FullName != nil && *course.Instructor.FullName != "" {
			name = *course.Instructor.FullName
		}
		resp.Instructor = &dto.CourseInstructorDTO{
			ID:        course.Instructor.ID,
			Name:      name,
			AvatarURL: course.Instructor.AvatarURL,
			Bio:       course.Instructor.Bio,
		}
	}

	if course.Category != nil {
		resp.Category = &dto.CategoryResponseDTO{
			ID:           course.Category.ID,
			ParentID:     course.Category.ParentID,
			Name:         course.Category.Name,
			Slug:         course.Category.Slug,
			Description:  course.Category.Description,
			IconURL:      course.Category.IconURL,
			DisplayOrder: course.Category.DisplayOrder,
			IsActive:     course.Category.IsActive,
			CreatedAt:    course.Category.CreatedAt,
			UpdatedAt:    course.Category.UpdatedAt,
		}
	}

	if len(course.Tags) > 0 {
		tags := make([]dto.TagResponseDTO, len(course.Tags))
		for i, t := range course.Tags {
			tags[i] = dto.TagResponseDTO{
				ID:   t.ID,
				Name: t.Name,
				Slug: t.Slug,
			}
		}
		resp.Tags = tags
	}

	return resp
}

func (s *CourseService) toLessonResponseDTO(lesson *model.Lesson, contents []model.LessonContent, viewer videoViewer) dto.LessonResponseDTO {
	resp := dto.LessonResponseDTO{
		ID:           lesson.ID,
		SectionID:    lesson.SectionID,
		Title:        lesson.Title,
		Description:  lesson.Description,
		DisplayOrder: lesson.DisplayOrder,
		DurationMins: lesson.DurationMins,
		IsPreview:    lesson.IsPreview,
		IsMandatory:  lesson.IsMandatory,
		CreatedAt:    lesson.CreatedAt,
		UpdatedAt:    lesson.UpdatedAt,
	}

	if len(contents) > 0 {
		resp.Contents = make([]dto.LessonContentResponseDTO, len(contents))
		for i := range contents {
			// URL video ký; URL file gốc chỉ cho chủ khoá/admin — xem applyVideoAccess.
			resp.Contents[i] = lessonContentToDTO(&contents[i], viewer)
		}
	}

	return resp
}

// SetPartnerGate nối kiểm tra khoá phí sàn (ẩn khoá của đối tác hết hạn khỏi trang chi tiết công khai).
func (s *CourseService) SetPartnerGate(g PartnerGate) { s.partnerGate = g }

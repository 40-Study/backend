package service

import (
	"context"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

type CartServiceInterface interface {
	AddToCart(ctx context.Context, userID uuid.UUID, req dto.AddToCartDTO) (*dto.CartItemResponseDTO, error)
	GetCart(ctx context.Context, userID uuid.UUID) (*dto.CartListResponseDTO, error)
	RemoveFromCart(ctx context.Context, userID uuid.UUID, courseIDs []uuid.UUID) error
	ClearCart(ctx context.Context, userID uuid.UUID) error
	CheckCourseInCart(ctx context.Context, userID uuid.UUID, courseID uuid.UUID) (bool, error)
	// SetCartClass đổi lớp đã chọn của mục giỏ (classID nil = bỏ chọn).
	SetCartClass(ctx context.Context, userID, courseID uuid.UUID, classID *uuid.UUID) (*dto.CartItemResponseDTO, error)
}

type CartService struct {
	cartRepo       repository.CartItemRepositoryInterface
	courseRepo     repository.CourseRepositoryInterface
	enrollmentRepo repository.EnrollmentRepositoryInterface
	// classPicks/classSelRepo: kiểm tra + ghi lớp đã chọn (setter, nil = tính năng chọn lớp tắt: class_id bị bỏ qua).
	classPicks   ClassPickResolver
	classSelRepo *repository.ClassSelectionRepository
	// cohortGate: chặn thêm khoá học theo lớp chưa có lớp mở còn chỗ (setter, nil = không chặn). Xem WithCohortGate.
	cohortGate CohortPurchaseGate
}

func NewCartService(cartRepo repository.CartItemRepositoryInterface, courseRepo repository.CourseRepositoryInterface, enrollmentRepo repository.EnrollmentRepositoryInterface) *CartService {
	return &CartService{
		cartRepo:       cartRepo,
		courseRepo:     courseRepo,
		enrollmentRepo: enrollmentRepo,
	}
}

// WithClassSelection nối kiểm tra lớp và kho ghi lớp cho giỏ hàng (setter để không đổi chữ ký constructor).
func (s *CartService) WithClassSelection(picks ClassPickResolver, repo *repository.ClassSelectionRepository) *CartService {
	s.classPicks, s.classSelRepo = picks, repo
	return s
}

// WithCohortGate nối chặn mua khoá học theo lớp khi chưa có lớp mở còn chỗ (409 COURSE_NO_OPEN_CLASS).
func (s *CartService) WithCohortGate(g CohortPurchaseGate) *CartService {
	s.cohortGate = g
	return s
}

func (s *CartService) AddToCart(ctx context.Context, userID uuid.UUID, req dto.AddToCartDTO) (*dto.CartItemResponseDTO, error) {
	// Check if course exists
	course, err := s.courseRepo.GetByID(ctx, req.CourseID)
	if err != nil {
		return nil, apperr.NotFound("course not found")
	}
	// D4 (re-review vòng 2 PR #79): khoá chưa xuất bản coi như không tồn tại — không cho vào giỏ
	// (lộ tiêu đề/giá/giảng viên, và mở đường mua khoá nháp).
	if course == nil || isPrivateCourseStatus(course.Status) {
		return nil, apperr.NotFound("course not found")
	}
	// Review QA2 H2: khoá ngừng bán (archived) không thêm vào giỏ.
	if isCourseNotForSale(course.Status) {
		return nil, ErrCourseNotForSale
	}
	if err := ensureCoursePartnerActive(ctx, course.ID); err != nil {
		return nil, err
	}

	// Lớp chọn kèm theo (tuỳ chọn): sai/đầy thì từ chối TRƯỚC khi vào giỏ.
	var pickedClass *model.Class
	if req.ClassID != nil && s.classPicks != nil {
		if pickedClass, err = s.classPicks.ResolveClassPickFor(ctx, userID, req.CourseID, *req.ClassID); err != nil {
			return nil, err
		}
	}

	// Khoá học theo lớp chưa có lớp mở còn chỗ: chưa cho vào giỏ. Lớp đã chọn (hợp lệ, ở trên) chứng tỏ có lớp mở nên bỏ qua.
	if pickedClass == nil && s.cohortGate != nil {
		if err := s.cohortGate.EnsureCohortPurchasable(ctx, course); err != nil {
			return nil, err
		}
	}

	// Check if course is already in cart
	exists, err := s.cartRepo.Exists(ctx, userID, req.CourseID)
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, apperr.ConflictCode("ERR_CART_ALREADY_ADDED", "course already in cart")
	}

	// Check if user already enrolled
	enrollment, err := s.enrollmentRepo.GetByUserAndCourse(ctx, userID, req.CourseID)
	if err != nil && err.Error() != "record not found" {
		return nil, err
	}
	if enrollment != nil {
		return nil, apperr.ConflictCode("ERR_ALREADY_ENROLLED", "you are already enrolled in this course")
	}

	// Create cart item
	cartItem := &model.CartItem{
		UserID:   userID,
		CourseID: req.CourseID,
	}
	if pickedClass != nil {
		cartItem.ClassID = &pickedClass.ID
		cartItem.Class = pickedClass
	}

	if err := s.cartRepo.Create(ctx, cartItem); err != nil {
		return nil, err
	}

	return s.toCartItemResponseDTO(cartItem, course), nil
}

func (s *CartService) GetCart(ctx context.Context, userID uuid.UUID) (*dto.CartListResponseDTO, error) {
	items, err := s.cartRepo.GetByUserID(ctx, userID)
	if err != nil {
		return nil, err
	}

	var responseItems []dto.CartItemResponseDTO
	var totalPrice float64

	for i := range items {
		course, err := s.courseRepo.GetByID(ctx, items[i].CourseID)
		if err != nil {
			continue // Skip if course not found
		}

		itemDTO := s.toCartItemResponseDTO(&items[i], course)
		enrolled, err := s.hasActiveEnrollment(ctx, userID, items[i].CourseID)
		if err != nil {
			return nil, err
		}
		itemDTO.AlreadyEnrolled = enrolled
		responseItems = append(responseItems, *itemDTO)

		// Khoá đã học không mua lại được (đơn bị 409) nên không tính vào tổng giỏ hàng.
		if enrolled {
			continue
		}
		// Tổng giỏ hàng theo giá hiệu lực — CÙNG quy tắc với order_service (Course.EffectivePrice)
		totalPrice += course.EffectivePrice().InexactFloat64()
	}

	return &dto.CartListResponseDTO{
		Items:     responseItems,
		Total:     totalPrice,
		TotalItem: len(responseItems),
	}, nil
}

// hasActiveEnrollment: ghi danh chưa xoá và chưa hết hạn, cùng điều kiện đơn hàng dùng để chặn mua lại
// (rejectEnrolledCourses); ghi danh hết hạn thì mua lại (gia hạn) được.
func (s *CartService) hasActiveEnrollment(ctx context.Context, userID, courseID uuid.UUID) (bool, error) {
	enrollment, err := s.enrollmentRepo.GetByUserAndCourse(ctx, userID, courseID)
	if err != nil {
		if err.Error() == "record not found" {
			return false, nil
		}
		return false, err
	}
	if enrollment == nil {
		return false, nil
	}
	return enrollment.ExpiresAt == nil || enrollment.ExpiresAt.After(time.Now()), nil
}

// SetCartClass: PUT /cart/:courseID/class. Mục giỏ phải tồn tại (404); classID nil bỏ chọn; ngược lại kiểm lớp như AddToCart.
func (s *CartService) SetCartClass(ctx context.Context, userID, courseID uuid.UUID, classID *uuid.UUID) (*dto.CartItemResponseDTO, error) {
	if s.classPicks == nil || s.classSelRepo == nil {
		return nil, apperr.NotFound("class selection is not enabled")
	}
	exists, err := s.cartRepo.Exists(ctx, userID, courseID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, apperr.NotFound("course not in cart")
	}
	if classID != nil {
		picked, err := s.classPicks.ResolveClassPickFor(ctx, userID, courseID, *classID)
		if err != nil {
			return nil, err
		}
		if picked == nil { // khoá tự học không có lớp: bỏ chọn thay vì lưu class_id
			classID = nil
		}
	}
	if _, err := s.classSelRepo.SetCartItemClass(ctx, userID, courseID, classID); err != nil {
		return nil, err
	}
	items, err := s.cartRepo.GetByUserID(ctx, userID)
	if err != nil {
		return nil, err
	}
	for i := range items {
		if items[i].CourseID != courseID {
			continue
		}
		course, err := s.courseRepo.GetByID(ctx, courseID)
		if err != nil {
			return nil, apperr.NotFound("course not found")
		}
		return s.toCartItemResponseDTO(&items[i], course), nil
	}
	return nil, apperr.NotFound("course not in cart")
}

func (s *CartService) RemoveFromCart(ctx context.Context, userID uuid.UUID, courseIDs []uuid.UUID) error {
	for _, courseID := range courseIDs {
		if err := s.cartRepo.Delete(ctx, userID, courseID); err != nil {
			return err
		}
	}
	return nil
}

func (s *CartService) ClearCart(ctx context.Context, userID uuid.UUID) error {
	return s.cartRepo.DeleteByUserID(ctx, userID)
}

func (s *CartService) CheckCourseInCart(ctx context.Context, userID uuid.UUID, courseID uuid.UUID) (bool, error) {
	return s.cartRepo.Exists(ctx, userID, courseID)
}

func (s *CartService) toCartItemResponseDTO(item *model.CartItem, course *model.Course) *dto.CartItemResponseDTO {
	resp := &dto.CartItemResponseDTO{
		ID:        item.ID,
		CourseID:  item.CourseID,
		UserID:    item.UserID,
		CreatedAt: utils.FormatTimestamp(item.CreatedAt),
	}
	// Lớp đã xoá mềm: Preload("Class") không tải được (item.Class nil) nên coi như chưa chọn, không trả class_id mồ côi.
	// Khoá tự học không có lớp: class_id cũ còn trong giỏ không được hiện.
	if item.Class != nil && course != nil && course.DeliveryMode == model.CourseDeliveryModeCohort {
		resp.ClassID, resp.ClassName = &item.Class.ID, ClassNameOf(item.Class)
	}

	resp.Course = toCartCourseInfoDTO(course)

	return resp
}

func getStringPointer(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// toCartCourseInfoDTO: tóm tắt khoá học dùng chung cho giỏ hàng và wishlist (F-10); nil khi course nil.
func toCartCourseInfoDTO(course *model.Course) *dto.CartCourseInfoDTO {
	if course == nil {
		return nil
	}
	info := &dto.CartCourseInfoDTO{
		ID:                course.ID,
		Title:             course.Title,
		Slug:              course.Slug,
		ThumbnailURL:      getStringPointer(course.ThumbnailURL),
		Price:             course.Price,
		Level:             course.Level,
		DeliveryMode:      course.DeliveryMode,
		TotalDurationMins: course.TotalDurationMins,
		TotalLessons:      course.TotalLessons,
		AverageRating:     course.AverageRating,
		TotalStudents:     course.TotalStudents,
	}
	if course.DiscountPrice != nil {
		info.DiscountPrice = course.DiscountPrice
	}
	// Get instructor name
	if course.InstructorID != uuid.Nil && course.Instructor.FullName != nil {
		info.InstructorName = *course.Instructor.FullName
	}
	return info
}

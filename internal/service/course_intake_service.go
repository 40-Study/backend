package service

// "Báo cho tôi khi khoá mở lớp" của khoá học theo lớp (contract plans/reports/course-delivery-mode-intake-contract-261201.md,
// Backend 3-5): đăng ký/huỷ/xem, thông báo khi một lớp của khoá mở, đếm người chờ cho giáo viên.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// Mã lỗi ổn định cho client.
const (
	CourseNotCohortCode    = "COURSE_NOT_COHORT"
	CourseHasOpenClassCode = "COURSE_HAS_OPEN_CLASS"
)

// CourseIntakeService: đăng ký nhận thông báo khai giảng. classes dùng để biết khoá đã có lớp mở còn chỗ chưa (cùng quy tắc với
// open-classes và chặn mua).
type CourseIntakeService struct {
	repo     *repository.CourseIntakeRepository
	classes  *ClassSelectionService
	notifier ClassSelectionNotifier
	now      func() time.Time
}

func NewCourseIntakeService(repo *repository.CourseIntakeRepository, classes *ClassSelectionService) *CourseIntakeService {
	return &CourseIntakeService{repo: repo, classes: classes, now: time.Now}
}

// SetNotifier nối bộ gửi thông báo (setter như ClassSelectionService.SetNotifier). nil = không gửi, chỉ log.
func (s *CourseIntakeService) SetNotifier(n ClassSelectionNotifier) { s.notifier = n }

// Status: GET — userID đang chờ báo khai giảng của khoá (đã được báo rồi = false). Không kiểm khoá, chỉ đọc dòng của chính họ.
func (s *CourseIntakeService) Status(ctx context.Context, courseID, userID uuid.UUID) (bool, error) {
	return s.repo.IsSubscribed(ctx, courseID, userID)
}

// Subscribe: POST, idempotent. 404 khoá chưa xuất bản/không tồn tại, 400 COURSE_NOT_COHORT, 409 ALREADY_ENROLLED, 409
// COURSE_HAS_OPEN_CLASS (đã có lớp thì mua luôn).
func (s *CourseIntakeService) Subscribe(ctx context.Context, courseID, userID uuid.UUID) error {
	course, err := s.classes.repo.GetCourseBrief(ctx, courseID)
	if err != nil {
		return err
	}
	if course == nil || course.Status != model.CourseStatusPublished {
		return apperr.NotFound("course not found")
	}
	if course.DeliveryMode != model.CourseDeliveryModeCohort {
		return apperr.BadRequestCode(CourseNotCohortCode, "Khoá học này học theo hình thức tự học, không cần đăng ký nhận thông báo khai giảng")
	}
	enrolled, err := s.repo.IsEnrolled(ctx, courseID, userID)
	if err != nil {
		return err
	}
	if enrolled {
		return ErrEnrollmentAlreadyExists
	}
	hasOpen, err := s.classes.HasOpenClassWithSeat(ctx, courseID)
	if err != nil {
		return err
	}
	if hasOpen {
		return apperr.ConflictCode(CourseHasOpenClassCode, "Khoá học đã có lớp đang mở, bạn có thể đăng ký học ngay")
	}
	return s.repo.Subscribe(ctx, courseID, userID)
}

// Unsubscribe: DELETE — xoá dòng đăng ký (không có cũng không lỗi).
func (s *CourseIntakeService) Unsubscribe(ctx context.Context, courseID, userID uuid.UUID) error {
	return s.repo.Unsubscribe(ctx, courseID, userID)
}

// PendingCount: số học viên đang chờ khai giảng (chỉ giáo viên/chủ khoá thấy).
func (s *CourseIntakeService) PendingCount(ctx context.Context, courseID uuid.UUID) (int, error) {
	return s.repo.CountPending(ctx, courseID)
}

// NotifyIfCourseOpen: nếu khoá GIỜ mua được (có lớp mở còn chỗ, cùng quy tắc với open-classes và chặn mua) thì báo mọi người còn
// chờ (notified_at rỗng) và đặt notified_at; thông báo nêu một lớp còn chỗ. Gọi SAU KHI thao tác lớp đã commit (tạo/sửa lớp, gỡ học
// viên khỏi lớp): không trả lỗi, không panic ra ngoài (lỗi chỉ được log, không làm hỏng việc tạo/sửa lớp). Idempotent: khoá chưa
// mua được (vd bật lại một lớp đã đầy) không báo ai; gọi lần hai không báo lại người đã được báo.
func (s *CourseIntakeService) NotifyIfCourseOpen(ctx context.Context, courseID uuid.UUID) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[COURSE-INTAKE-ERROR] course=%s panic khi báo khai giảng: %v", courseID, r)
		}
	}()
	ctx = context.WithoutCancel(ctx)
	pending, err := s.repo.CountPending(ctx, courseID)
	if err != nil {
		log.Printf("[COURSE-INTAKE-ERROR] course=%s không đếm được người chờ khai giảng: %v", courseID, err)
		return
	}
	if pending == 0 {
		return
	}
	class, err := s.classes.FirstOpenClassWithSeat(ctx, courseID)
	if err != nil {
		log.Printf("[COURSE-INTAKE-ERROR] course=%s không kiểm được lớp mở còn chỗ: %v", courseID, err)
		return
	}
	if class == nil {
		return // chưa mua được: giữ nguyên người chờ cho tới khi có chỗ
	}
	course, err := s.classes.repo.GetCourseBrief(ctx, courseID)
	if err != nil || course == nil {
		log.Printf("[COURSE-INTAKE-ERROR] class=%s không đọc được khoá %s để báo khai giảng: %v", class.ID, courseID, err)
		return
	}
	// Mốc làm tròn micro giây: Postgres lưu timestamptz tới micro giây, ReleaseClaim so khớp đúng mốc này.
	claimedAt := s.now().UTC().Truncate(time.Microsecond)
	userIDs, err := s.repo.ClaimPending(ctx, courseID, claimedAt)
	if err != nil {
		log.Printf("[COURSE-INTAKE-ERROR] class=%s course=%s không giành được người chờ khai giảng: %v", class.ID, courseID, err)
		return
	}
	if len(userIDs) == 0 {
		return
	}
	if err := s.send(course, class, userIDs); err != nil {
		log.Printf("[COURSE-INTAKE-ERROR] class=%s course=%s gửi thông báo khai giảng cho %d người lỗi: %v", class.ID, courseID, len(userIDs), err)
		if relErr := s.repo.ReleaseClaim(ctx, courseID, userIDs, claimedAt); relErr != nil {
			log.Printf("[COURSE-INTAKE-ERROR] class=%s course=%s không trả được trạng thái chờ: %v", class.ID, courseID, relErr)
		}
	}
}

func (s *CourseIntakeService) send(course *repository.CourseBrief, class *model.Class, userIDs []uuid.UUID) error {
	if s.notifier == nil {
		return fmt.Errorf("chưa nối notifier")
	}
	content := "Lớp " + class.Name
	if class.StartDate != nil {
		content += " khai giảng " + class.StartDate.Format("02/01/2006")
	}
	content += ". Vào trang khoá học để chọn lớp và đăng ký."
	raw, err := json.Marshal(map[string]any{"course_id": course.ID, "class_id": class.ID})
	if err != nil {
		return err
	}
	refType := "course"
	return s.notifier.SendNotification(dto.CreateNotificationDTO{
		Title: "Khoá " + course.Title + " đã mở lớp", Content: content, NotificationType: "course_update",
		ReferenceType: &refType, ReferenceID: &course.ID, UserIDs: userIDs, Data: raw,
	})
}

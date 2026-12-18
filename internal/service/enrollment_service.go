package service

import (
	"context"
	"errors"
	"log"
	"regexp"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

// ErrPaymentRequired: C-06 (audit 260909) — trước đây Enroll ghi danh được khóa trả phí mà
// không kiểm tra course.Price/IsFree hay đơn hàng đã thanh toán. Handler map lỗi này sang 402.
var ErrPaymentRequired = errors.New("payment required for this course")

// ErrEnrollmentAlreadyExists (Discord #2): ghi danh lại khoá đang ghi danh là xung đột trạng thái (409), cùng
// nghĩa với đường giỏ hàng (cart_service AddToCart). Trước đây là errors.New nên handler trả 400.
var ErrEnrollmentAlreadyExists = apperr.ConflictCode("ALREADY_ENROLLED", "Bạn đã đăng ký khoá học này")

// lessonProgressStatusRank (HIGH-2, review 260915): status chỉ được đi LÊN, không bao giờ đi
// LÙI. Beacon `POST /api/progress` (sendBeacon khi đóng tab) luôn gửi cứng "in_progress" —
// không phân biệt được người học đang xem LẦN ĐẦU hay xem LẠI một bài đã `completed`. Ghi đè vô
// điều kiện thì mỗi lần đóng tab một bài đã hoàn thành sẽ hạ nó về in_progress, và
// CountCompletedMandatory (đếm theo status='completed') kéo tụt % tiến độ khoá học đang hiển thị
// cho phụ huynh/học viên.
//
// N8 (review vòng 2, 260915): giá trị status lạ (không có trong map) nhận rank 0 — thấp nhất —
// nên thực tế bị CHẶN ghi khi progress.Status hiện tại đã ≥ "in_progress" (rank 0 < 1). Map này
// không phải "cho phép enum lạ đi qua" mà ngược lại: bất kỳ giá trị nào ngoài ba key trên coi
// như thấp nhất và chỉ được ghi khi progress hiện tại còn ở "not_started". Vô hại hiện nay vì cả
// hai DTO liên quan (UpdateLessonProgressDTO, beacon) đều đã validate `oneof=not_started
// in_progress completed`, nên request tới được đây luôn có status hợp lệ — nhưng nếu enum status
// mở rộng sau này mà quên cập nhật map, giá trị mới sẽ bị coi là rank 0 và im lặng không ghi
// được (trừ khi progress đang not_started), không phải "được chấp nhận" như comment cũ ngụ ý.
var lessonProgressStatusRank = map[string]int{
	"not_started": 0,
	"in_progress": 1,
	"completed":   2,
}

type EnrollmentServiceInterface interface {
	Enroll(ctx context.Context, userID, courseID uuid.UUID) (*dto.EnrollmentResponseDTO, error)
	Unenroll(ctx context.Context, userID, courseID uuid.UUID) error
	GetMyEnrollments(ctx context.Context, userID uuid.UUID, status string, page, pageSize int) (*dto.EnrollmentListResponseDTO, error)
	GetEnrollmentDetail(ctx context.Context, id uuid.UUID, userID uuid.UUID) (*dto.EnrollmentDetailDTO, error)
	// UpdateLessonProgress ghi tien do xem video cho mot bai hoc.
	//
	// Phase 1 §1 (chong tua): ngoai `status`/`video_watched_seconds` nhu truoc, request co the mang
	// them `position_seconds`, `duration_seconds` va `played_ranges`. Khi co `played_ranges` +
	// `duration_seconds`:
	//   - hop nhat khoang vua phat vao khoang da luu (MergePlayedRanges),
	//   - `watched_seconds` = tong do dai sau merge (KHONG phai so client tu khai),
	//   - `watched_pct`   = round(watched_seconds / duration * 100, 1),
	//   - tu chot `completed` khi watched_pct >= course.min_video_pct (mac dinh 90).
	//
	// `completed` do CLIENT gui len bi BO QUA: neu khong thi chi can keo thanh tua toi cuoi video
	// la co ngay 100% — dung cai lo hong ma cot played_ranges sinh ra de bit.
	//
	// Khong co `played_ranges` (client cu) thi ham chay y nguyen nhu truoc: chi ghi
	// status/video_watched_seconds theo duong GREATEST() cu.
	//
	// Tra ve LessonProgressStateDTO (contract §1) chu khong phai LessonProgressResponseDTO:
	// web doc thang shape nay trong services/enrollment.service.ts.
	// isAdmin (F3, audit 260917-live): actor la SYSTEM_ADMIN hay khong, do handler tinh qua
	// isAdminActor va truyen xuong — dung de bypass luat khoa tuan tu, giong het cach
	// LessonContentService.GetContentsByLessonID lam. Xem chu thich tai impl.
	UpdateLessonProgress(ctx context.Context, userID, lessonID uuid.UUID, req dto.UpdateLessonProgressDTO, isAdmin bool) (*dto.LessonProgressStateDTO, error)
	GetCourseEnrollments(ctx context.Context, courseID, actorID uuid.UUID, isAdmin bool, page, pageSize int) (*dto.CourseEnrollmentListDTO, error)
	DebugGetCourseEnrollments(ctx context.Context, courseID uuid.UUID) ([]dto.DebugEnrollmentDTO, error)
}

type EnrollmentService struct {
	enrollmentRepo repository.EnrollmentRepositoryInterface
	courseRepo     repository.CourseRepositoryInterface
	lessonRepo    repository.LessonRepositoryInterface
	// videoUploadRepo (BLOCKER-1, review vòng 3): chỉ dùng để tự chữa lesson_contents.duration
	// từ video_uploads.duration khi cột đó còn 0 — xem healDurationFromVideoUpload. Nil được
	// chấp nhận ở tầng thân hàm (đường chữa tự tắt), nhưng vẫn là tham số bắt buộc của
	// constructor để nơi gọi phải ý thức được sự phụ thuộc này.
	videoUploadRepo repository.VideoUploadRepositoryInterface
	// onLessonCompleted (lane BE-LIVE-GAME, C3): xem SetLessonCompletedHook (enrollment_lesson_completed_hook.go).
	onLessonCompleted LessonCompletedHook
	// openNotifier: báo người chờ khai giảng khi huỷ ghi danh nhả chỗ trong lớp (nil = không báo). Xem SetOpenNotifier.
	openNotifier ClassOpenedNotifier
	// cohortGate: chặn ghi danh khoá học theo lớp chưa có lớp mở còn chỗ (nil = không chặn). Xem SetCohortGate.
	cohortGate CohortPurchaseGate
	// cartRepo: gỡ khoá khỏi giỏ sau khi ghi danh miễn phí (nil = không dọn). Xem SetCartRepo (enrollment_cart_cleanup.go).
	cartRepo repository.CartItemRepositoryInterface
	// points: điểm thưởng hoàn thành bài/khoá, nối bằng SetPointAwards. nil = không cộng.
	points *PointAwardService
	// clock: nguồn thời gian của đường ghi tiến độ (nil = time.Now). Chỉ test đặt, để mô phỏng
	// thời gian thực trôi qua giữa hai request mà không phải ngủ.
	clock func() time.Time
	// playbackStarts: mốc bắt đầu phát (phiên học sớm nhất) làm gốc ngân sách của lần ghi played_ranges
	// đầu tiên. nil = chỉ cấp khoản ban đầu. Xem SetPlaybackStartSource.
	playbackStarts PlaybackStartSource
}

// SetPlaybackStartSource nối nguồn mốc bắt đầu phát (learning_sessions) cho giới hạn thời gian thực của played_ranges.
func (s *EnrollmentService) SetPlaybackStartSource(src PlaybackStartSource) { s.playbackStarts = src }

// nowTime trả thời điểm hiện tại của server cho đường ghi tiến độ (xem clock).
func (s *EnrollmentService) nowTime() time.Time {
	if s.clock != nil {
		return s.clock()
	}
	return time.Now()
}

// SetOpenNotifier nối bộ báo khai giảng cho Unenroll (học viên rời lớp nhả chỗ cho người đang chờ).
func (s *EnrollmentService) SetOpenNotifier(n ClassOpenedNotifier) { s.openNotifier = n }

// SetCohortGate nối chặn ghi danh miễn phí khoá học theo lớp khi chưa có lớp mở còn chỗ (409 COURSE_NO_OPEN_CLASS).
func (s *EnrollmentService) SetCohortGate(g CohortPurchaseGate) { s.cohortGate = g }

func NewEnrollmentService(
	enrollmentRepo repository.EnrollmentRepositoryInterface,
	courseRepo repository.CourseRepositoryInterface,
	lessonRepo repository.LessonRepositoryInterface,
	videoUploadRepo repository.VideoUploadRepositoryInterface,
) *EnrollmentService {
	return &EnrollmentService{
		enrollmentRepo:  enrollmentRepo,
		courseRepo:      courseRepo,
		lessonRepo:      lessonRepo,
		videoUploadRepo: videoUploadRepo,
	}
}

func (s *EnrollmentService) Enroll(ctx context.Context, userID, courseID uuid.UUID) (*dto.EnrollmentResponseDTO, error) {
	course, err := s.courseRepo.GetByID(ctx, courseID)
	if err != nil {
		return nil, err
	}
	// D4 (re-review vòng 2 PR #79): khoá chưa xuất bản coi như không tồn tại. Trước đây tự ghi
	// danh khoá nháp giá 0 được (201), rồi canViewCourse tin cờ enrolled nên người ngoài đọc được
	// toàn bộ nội dung khoá nháp. Không tồn tại và chưa xuất bản trả CÙNG lỗi (404) để không lộ
	// khoá nháp có thật.
	if course == nil || isPrivateCourseStatus(course.Status) {
		return nil, ErrCourseHidden
	}
	// Review QA2 H2: khoá ngừng bán (archived) không nhận ghi danh mới, kể cả miễn phí / ghi danh lại.
	if isCourseNotForSale(course.Status) {
		return nil, ErrCourseNotForSale
	}
	if err := ensureCoursePartnerActive(ctx, course.ID); err != nil {
		return nil, err
	}
	// C-06: endpoint tự-ghi-danh chỉ dành cho khóa MIỄN PHÍ. Khóa trả phí phải đi qua
	// payment_service.CheckAndProcessPayment (lane khác) sau khi đơn hàng completed.
	//
	// M-02/23b (review vòng 1): TRƯỚC ĐÂY điều kiện là "!course.IsFree && Price > 0" (AND) —
	// hai cột IsFree/Price độc lập, không có ràng buộc DB nào bắt chúng nhất quán, nên dữ liệu
	// IsFree=true nhưng Price>0 (hoàn toàn có thể xảy ra) sẽ ghi danh MIỄN PHÍ một khóa trả
	// phí. Bỏ hẳn nhánh IsFree khỏi điều kiện — chỉ dựa vào MỘT nguồn sự thật duy nhất là
	// Price (decimal.Decimal, không phải con trỏ nên không có rủi ro nil): khóa được coi là
	// miễn phí khi và chỉ khi Price.IsZero(). Không tin cột IsFree cho quyết định enroll-trực-
	// tiếp-hay-không nữa (IsFree vẫn có thể dùng để hiển thị UI, không phải nguồn sự thật).
	if !course.Price.IsZero() {
		return nil, ErrPaymentRequired
	}

	// Dùng bản Unscoped để phân biệt "chưa từng enroll" với "đã unenroll trước đó" — trước
	// đây GetByUserAndCourse (có scope mặc định, loại soft-delete) khiến re-enroll sau khi
	// Unenroll bị lỗi unique constraint (idx_user_course) vì bản ghi cũ vẫn còn trong DB.
	existing, err := s.enrollmentRepo.GetByUserAndCourseUnscoped(ctx, userID, courseID)
	if err != nil {
		return nil, err
	}
	if existing != nil && !existing.DeletedAt.Valid {
		return nil, ErrEnrollmentAlreadyExists
	}

	// Khoá học theo lớp chưa có lớp mở còn chỗ: chưa ghi danh được (sau các lỗi ẩn/ngừng bán/trả phí/đã ghi danh). Lớp học viên chọn
	// (nếu có) đã được handler kiểm trước nên CLASS_FULL/CLASS_NOT_OPEN thắng.
	if s.cohortGate != nil {
		if err := s.cohortGate.EnsureCohortPurchasable(ctx, course); err != nil {
			return nil, err
		}
	}

	if existing != nil && existing.DeletedAt.Valid {
		// Re-enroll: khôi phục bản ghi cũ thay vì INSERT mới (tránh vi phạm unique index),
		// đồng thời reset tiến trình học về trạng thái ban đầu.
		//
		// H-02 (review vòng 1): TRƯỚC ĐÂY gọi Restore() (đặt deleted_at=NULL) rồi gọi tiếp
		// enrollmentRepo.Update(existing) — Update dùng db.Save(), mà "existing" là struct đã
		// load TRƯỚC khi Restore chạy nên vẫn giữ DeletedAt.Valid=true trong bộ nhớ; Save() ghi
		// đè NGUYÊN struct (kể cả deleted_at cũ) → enrollment bị soft-delete lại NGAY LẬP TỨC dù
		// API trả 200 "đã ghi danh". Sửa: gộp restore + reset field vào MỘT UPDATE bằng map,
		// không đi qua struct đã stale.
		now := time.Now()
		updates := map[string]interface{}{
			"enrolled_at":         now,
			"completed_at":        nil,
			"last_accessed_at":    nil,
			"progress_percentage": decimal.Zero,
		}
		if err := s.enrollmentRepo.RestoreAndReactivate(ctx, existing.ID, updates); err != nil {
			return nil, err
		}
		existing.EnrolledAt = now
		existing.CompletedAt = nil
		existing.LastAccessedAt = nil
		existing.ProgressPercent = decimal.Zero
		if total, ok := updates["total_lessons"].(int); ok { // repo làm tươi tổng bài, xem RestoreAndReactivate
			existing.TotalLessons = total
		}
		if err := s.courseRepo.IncrementTotalStudents(ctx, courseID, 1); err != nil {
			return nil, err
		}
		s.removeEnrolledFromCart(ctx, userID, courseID)
		// Re-enroll vua reset tien do hoc tren bang enrollments, nhung KHONG xoa lesson_progress cu
		// (cac dong do thuoc ban ghi enrollment duoc khoi phuc) — nguoi hoc quay lai van dang co
		// 5640s da xem, tra 0 o day la noi doi.
		//
		// Con so nay chi that su cong don duoc vi GetByUserAndCourseUnscoped o tren Preload
		// "LessonProgress" (review 260912, finding N1): bo Preload do di thi existing.LessonProgress
		// luon nil, sumWatchedSeconds luon = 0, va endpoint tra mot con so MAU THUAN voi
		// GET /my-enrollments cho cung ghi danh do — dung lop loi "comment noi mot dang, code lam
		// mot neo" ma khong test nao bat duoc. Test khoa lai: TestEnroll_ReEnrollTraWatchedSecondsThat.
		return setWatchedSeconds(s.toEnrollmentResponseDTO(existing), sumWatchedSeconds(existing.LessonProgress)), nil
	}

	enrollment := &model.Enrollment{
		UserID:     userID,
		CourseID:   courseID,
		EnrolledAt: time.Now(),
	}

	if err := s.enrollmentRepo.Create(ctx, enrollment); err != nil {
		return nil, err
	}
	if err := s.courseRepo.IncrementTotalStudents(ctx, courseID, 1); err != nil {
		return nil, err
	}
	s.removeEnrolledFromCart(ctx, userID, courseID)

	// Ghi danh vua tao: chua the co ban ghi lesson_progress nao, nhung van gan tuong minh qua
	// setWatchedSeconds de moi noi tao DTO deu di qua cung mot duong.
	return setWatchedSeconds(s.toEnrollmentResponseDTO(enrollment), 0), nil
}

func (s *EnrollmentService) Unenroll(ctx context.Context, userID, courseID uuid.UUID) error {
	enrollment, err := s.enrollmentRepo.GetByUserAndCourse(ctx, userID, courseID)
	if err != nil {
		return err
	}
	if enrollment == nil {
		return errors.New("not enrolled in this course")
	}

	if err := s.enrollmentRepo.Delete(ctx, enrollment.ID); err != nil {
		return err
	}
	if err := s.courseRepo.IncrementTotalStudents(ctx, courseID, -1); err != nil {
		return err
	}
	// Delete đã cho học viên rời mọi lớp của khoá (nhả chỗ): báo người chờ khai giảng nếu khoá giờ có lớp còn chỗ.
	// Không trả lỗi, idempotent; chạy sau khi đã ghi xong.
	if s.openNotifier != nil {
		s.openNotifier.NotifyIfCourseOpen(ctx, courseID)
	}
	return nil
}

// GetMyEnrollments: ghi danh của người dùng, mới nhất trước. status: "" (tất cả), "active" hoặc "completed"
// (repository.EnrollmentListStatus*); giá trị khác trả 400 ERR_INVALID_STATUS thay vì lặng lẽ bỏ qua như trước.
func (s *EnrollmentService) GetMyEnrollments(ctx context.Context, userID uuid.UUID, status string, page, pageSize int) (*dto.EnrollmentListResponseDTO, error) {
	if status != "" && !repository.IsEnrollmentListStatus(status) {
		return nil, apperr.BadRequestCode("ERR_INVALID_STATUS", "Trạng thái lọc không hợp lệ. Dùng active hoặc completed.")
	}
	if page < 1 {
		page = 1
	}
	pageSize = utils.ClampPageSize(pageSize, 20, 100)

	enrollments, total, err := s.enrollmentRepo.GetByUserIDWithStatus(ctx, userID, status, page, pageSize)
	if err != nil {
		return nil, err
	}

	enrollmentIDs := make([]uuid.UUID, len(enrollments))
	courseIDs := make([]uuid.UUID, len(enrollments))
	for i := range enrollments {
		enrollmentIDs[i] = enrollments[i].ID
		courseIDs[i] = enrollments[i].CourseID
	}
	// Khong nuot loi: neu khong cong don duoc thoi gian xem thi tra loi that, vi web dung
	// truong nay de hien thi chi so "thoi gian hoc" cho nguoi dung.
	watchedByEnrollment, err := s.enrollmentRepo.SumWatchedSecondsByEnrollmentIDs(ctx, enrollmentIDs)
	if err != nil {
		return nil, err
	}

	// Pending assignments: mot cau query cho TAT CA khoa (chan N+1).
	pendingByCourse, err := s.enrollmentRepo.GetPendingAssignmentsByCourseIDs(ctx, userID, courseIDs)
	if err != nil {
		return nil, err
	}

	result := make([]dto.EnrollmentResponseDTO, len(enrollments))
	for i := range enrollments {
		// Danh sach: mot cau GROUP BY duy nhat cho TAT CA ghi danh (chan N+1 — xem
		// SumWatchedSecondsByEnrollmentIDs), khong dung sumWatchedSeconds() vi Course.LessonProgress
		// khong duoc Preload o day.
		d := setWatchedSeconds(s.toEnrollmentResponseDTO(&enrollments[i]), watchedByEnrollment[enrollments[i].ID])
		d.CourseTitle = enrollments[i].Course.Title
		d.CourseSlug = enrollments[i].Course.Slug
		d.CourseThumbnail = enrollments[i].Course.ThumbnailURL
		if enrollments[i].Course.Category != nil {
			d.CourseCategory = enrollments[i].Course.Category.Name
		}
		d.InstructorID = enrollments[i].Course.InstructorID
		d.Instructor = courseInstructorSummary(&enrollments[i].Course)
		// Pending assignments cho khoa nay.
		d.PendingAssignments = toPendingAssignmentDTOs(pendingByCourse[enrollments[i].CourseID])
		result[i] = *d
	}

	return &dto.EnrollmentListResponseDTO{
		Enrollments: result,
		Total:       total,
		Page:        page,
		PageSize:    pageSize,
	}, nil
}

// courseInstructorSummary dựng thông tin giảng viên cho DTO ghi danh từ Course.Instructor đã
// Preload (GetByUserID). Trả nil khi chưa preload được giảng viên (ID rỗng) để JSON bỏ trường,
// thay vì một object tên rỗng khiến web tưởng là dữ liệu thật.
func courseInstructorSummary(course *model.Course) *dto.CourseInstructorDTO {
	if course == nil || course.Instructor.ID == uuid.Nil {
		return nil
	}
	name := course.Instructor.UserName
	if course.Instructor.FullName != nil && *course.Instructor.FullName != "" {
		name = *course.Instructor.FullName
	}
	return &dto.CourseInstructorDTO{
		ID:        course.Instructor.ID,
		Name:      name,
		AvatarURL: course.Instructor.AvatarURL,
	}
}

func (s *EnrollmentService) GetEnrollmentDetail(ctx context.Context, id uuid.UUID, userID uuid.UUID) (*dto.EnrollmentDetailDTO, error) {
	enrollment, err := s.enrollmentRepo.GetDetailByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if enrollment == nil {
		return nil, errors.New("enrollment not found")
	}
	if enrollment.UserID != userID {
		return nil, errors.New("enrollment not found")
	}

	detail := &dto.EnrollmentDetailDTO{
		// GetDetailByID da Preload("LessonProgress") => cong don tu du lieu co san, khong them
		// truy van nao (xem sumWatchedSeconds).
		EnrollmentResponseDTO: *setWatchedSeconds(s.toEnrollmentResponseDTO(enrollment), sumWatchedSeconds(enrollment.LessonProgress)),
	}
	detail.CourseTitle = enrollment.Course.Title
	detail.CourseThumbnail = enrollment.Course.ThumbnailURL

	progressDTOs := make([]dto.LessonProgressResponseDTO, len(enrollment.LessonProgress))
	for i, lp := range enrollment.LessonProgress {
		progressDTOs[i] = *s.toLessonProgressResponseDTO(&lp)
	}
	detail.LessonProgress = progressDTOs

	return detail, nil
}

func (s *EnrollmentService) UpdateLessonProgress(ctx context.Context, userID, lessonID uuid.UUID, req dto.UpdateLessonProgressDTO, isAdmin bool) (*dto.LessonProgressStateDTO, error) {
	lesson, err := s.lessonRepo.GetByID(ctx, lessonID)
	if err != nil {
		return nil, err
	}
	if lesson == nil {
		return nil, errors.New("lesson not found")
	}

	// Find courseID via lesson -> section -> course (single JOIN query)
	courseID, err := s.enrollmentRepo.GetCourseIDByLessonID(ctx, lessonID)
	if err != nil {
		return nil, err
	}

	// Verify user is enrolled in this course
	enrollment, err := s.enrollmentRepo.GetByUserAndCourse(ctx, userID, courseID)
	if err != nil {
		return nil, err
	}
	if enrollment == nil {
		return nil, errors.New("not enrolled in the course containing this lesson")
	}

	// Cau hinh khoa hoc (Phase 1 §2): `sequential` quyet dinh next_lesson_unlocked,
	// `min_video_pct` quyet dinh nguong tu chot completed. Doc TRUOC khi ghi: neu buoc doc nay
	// loi thi khong duoc de lai mot ban ghi da ghi xong nhung response bao loi.
	course, err := s.courseRepo.GetByID(ctx, courseID)
	if err != nil {
		return nil, err
	}
	minVideoPct := defaultMinVideoPct
	sequential := false
	if course != nil {
		sequential = course.Sequential
		if course.MinVideoPct > 0 {
			minVideoPct = course.MinVideoPct
		}
	}

	// F3 (audit 260917-live, review report review-260917-phase1-merged): endpoint nay (ca
	// PUT /lessons/:lessonId/progress lan beacon POST /api/progress, hai handler deu goi ham
	// nay) TRUOC ban va nay khong kiem tra locked/lock_reason gi ca — mot hoc vien vuot qua
	// bai truoc chua hoan thanh (goi thang API, khong qua UI/lesson-content-guard) van GHI
	// DUOC tien do cho bai dang bi khoa boi luat hoc tuan tu. Ap dung DUNG luat khoa nhu doc
	// noi dung bai (LessonContentService.GetContentsByLessonID) — chu so huu khoa
	// (course.InstructorID) va admin duoc bypass toan bo, dung tham so isAdmin tu handler qua
	// isAdminActor, de logic bypass nam DUY NHAT o mot cho (lesson_lock.go), khong lech giua
	// hai endpoint. Kiem TRUOC moi thao tac doc/ghi tien do phia duoi.
	bypass := isAdmin || (course != nil && course.InstructorID == userID)
	lockInput, err := gatherLessonLockInput(ctx, s.enrollmentRepo, userID, courseID, sequential, bypass)
	if err != nil {
		return nil, err
	}
	if locked, _, _ := ResolveLessonLock(lessonID, lockInput); locked {
		return nil, ErrLessonLocked
	}

	// Thu tu bai hoc trong khoa, de biet bai ke tiep la bai nao (next_lesson_unlocked).
	// Cung la du lieu ma §2 dung lai cho khoa tuan tu.
	lessonOrder, err := s.enrollmentRepo.GetLessonIDsByCourseID(ctx, courseID)
	if err != nil {
		return nil, err
	}

	serverDuration, hasVideo, err := s.resolveServerVideoDuration(ctx, lessonID)
	if err != nil {
		return nil, err
	}
	now := s.nowTime()

	// F2 (review 260917): doc -> hop nhat -> ghi chay trong transaction, dong lesson_progress bi khoa
	// FOR UPDATE, nen heartbeat + beacon + nhieu tab tuan tu hoa thay vi ghi de khoang cua nhau.
	var saved *model.LessonProgress
	wasCompleted := false
	write := func() error {
		return s.enrollmentRepo.WithLessonProgressLock(ctx, userID, lessonID, func(repo repository.EnrollmentRepositoryInterface, progress *model.LessonProgress) error {
			wasCompleted = progress != nil && progress.Status == "completed"
			p, err := s.writeLessonProgressLocked(ctx, repo, progress, userID, lessonID, enrollment, req, serverDuration, minVideoPct, hasVideo, now)
			if err != nil {
				return err
			}
			saved = p
			return nil
		})
	}
	if err = retryOnLessonProgressInsertRace(write); err != nil {
		return nil, err
	}
	// Điểm thưởng chỉ khi bài VỪA chuyển completed (heartbeat của bài đã xong không mở transaction cộng điểm nào).
	if !wasCompleted && saved != nil && saved.Status == "completed" {
		s.points.LessonCompleted(ctx, userID, lessonID)
	}
	s.notifyLessonCompleted(ctx, userID, saved, now)
	return s.finishLessonProgressStateUpdate(ctx, enrollment, saved, nextLessonUnlocked(lessonOrder, lessonID, sequential, saved.Status))
}

// errLessonProgressInsertRace: nhanh INSERT cua writeLessonProgressLocked thua race tao ban ghi.
// Chi dung noi bo UpdateLessonProgress de rollback roi chay lai dung MOT lan.
var errLessonProgressInsertRace = errors.New("lesson progress created concurrently")

// retryOnLessonProgressInsertRace chay write, neu thua race INSERT thi chay lai dung MOT lan: ban ghi da ton
// tai, lan nay FOR UPDATE khoa duoc no va di nhanh UPDATE. Dung chung cho moi duong ghi lesson_progress.
func retryOnLessonProgressInsertRace(write func() error) error {
	err := write()
	if errors.Is(err, errLessonProgressInsertRace) {
		err = write()
	}
	return err
}

// CompleteLessonByQuizPass (QA 261009, H1): danh dau bai hoc la completed cho hoc vien vua DO mot lan lam quiz
// CHINH THUC cua bai do. Server la nguon su that: bai chi co quiz khong co video/nut "hoan thanh" nao phia
// web, thieu duong nay thi khoa tuan tu ket vinh vien o bai do va tien do/chung chi khong bao gio dat.
//
// Dung lai nguyen co che ghi cua UpdateLessonProgress (khoa dong FOR UPDATE, INSERT ON CONFLICT DO NOTHING +
// chay lai, recalculateProgress) — khac o cho khong qua resolveLessonStatus (khong co video de do) va khong
// kiem khoa bai: nguoi goi (QuizService.SubmitQuiz) da qua cong truy cap quiz luc /start. Idempotent: bai da
// completed thi khong ghi gi them (giu nguyen completed_at). Nguoi khong ghi danh khoa (chu khoa/admin lam thu)
// la no-op, khong phai loi.
func (s *EnrollmentService) CompleteLessonByQuizPass(ctx context.Context, userID, lessonID uuid.UUID) error {
	courseID, err := s.enrollmentRepo.GetCourseIDByLessonID(ctx, lessonID)
	if err != nil {
		return err
	}
	enrollment, err := s.enrollmentRepo.GetByUserAndCourse(ctx, userID, courseID)
	if err != nil {
		return err
	}
	if enrollment == nil {
		return nil
	}

	now := time.Now()
	changed := false
	write := func() error {
		changed = false
		return s.enrollmentRepo.WithLessonProgressLock(ctx, userID, lessonID, func(repo repository.EnrollmentRepositoryInterface, progress *model.LessonProgress) error {
			var werr error
			changed, werr = markLessonProgressCompleted(ctx, repo, progress, userID, lessonID, enrollment.ID, now)
			return werr
		})
	}
	if err := retryOnLessonProgressInsertRace(write); err != nil {
		return err
	}
	if !changed {
		return nil
	}
	s.points.LessonCompleted(ctx, userID, lessonID)
	return s.recalculateProgress(ctx, enrollment)
}

// markLessonProgressCompleted ghi completed cho MOT ban ghi lesson_progress da khoa FOR UPDATE (progress == nil
// neu chua co). changed=false khi ban ghi da completed san. Chi goi ben trong WithLessonProgressLock.
func markLessonProgressCompleted(
	ctx context.Context,
	repo repository.EnrollmentRepositoryInterface,
	progress *model.LessonProgress,
	userID, lessonID, enrollmentID uuid.UUID,
	now time.Time,
) (changed bool, err error) {
	if progress == nil {
		inserted, err := repo.InsertLessonProgressIfAbsent(ctx, &model.LessonProgress{
			UserID: userID, LessonID: lessonID, EnrollmentID: enrollmentID,
			Status: "completed", CompletedAt: &now, LastAccessedAt: now,
		})
		if err != nil {
			return false, err
		}
		if !inserted {
			return false, errLessonProgressInsertRace
		}
		return true, nil
	}
	if progress.Status == "completed" {
		return false, nil
	}
	updates := map[string]interface{}{"status": "completed", "last_accessed_at": now, "updated_at": now}
	if progress.CompletedAt == nil {
		updates["completed_at"] = now
	}
	updated, err := repo.UpdateLessonProgressFields(ctx, userID, lessonID, updates, nil)
	if err != nil {
		return false, err
	}
	if updated == nil {
		return false, errors.New("lesson progress not found")
	}
	return true, nil
}

// writeLessonProgressLocked: doc -> hop nhat played_ranges -> ghi cho MOT ban ghi lesson_progress.
// CHI goi ben trong EnrollmentRepository.WithLessonProgressLock: progress la ban ghi da khoa FOR
// UPDATE (nil neu chua co), repo gan vao chinh transaction do. Truoc ban va F2 (review 260917) doan
// nay chay khong khoa: 8 request dong thoi deu 200 nhung DB chi giu 2/8 khoang da xem.
func (s *EnrollmentService) writeLessonProgressLocked(
	ctx context.Context,
	repo repository.EnrollmentRepositoryInterface,
	progress *model.LessonProgress,
	userID, lessonID uuid.UUID,
	enrollment *model.Enrollment,
	req dto.UpdateLessonProgressDTO,
	serverDuration, minVideoPct int,
	hasVideo bool,
	now time.Time,
) (*model.LessonProgress, error) {
	// ——— Hop nhat khoang da phat (chong tua) ———
	var storedRanges model.PlayedRanges
	storedFallbackDuration := 0
	if progress != nil {
		storedRanges = progress.PlayedRanges
		storedFallbackDuration = progress.FallbackDurationSeconds
	}

	// B-1 (review vòng 2, BLOCKER): nguồn sự thật thời lượng LÀ SERVER (lesson_contents, sau đó
	// lesson_videos) — KHÔNG BAO GIỜ tin duration_seconds client tự khai khi server đã biết,
	// đóng đường tấn công "khai duration=10 trên bài 1200s" biến 10 giây xem thật thành watched_pct
	// ≈100%. Chỉ khi server = 0 (bài chưa gắn content video, dữ liệu thiếu) mới rơi về
	// duration_seconds client khai, và giá trị đó BẮT BUỘC lưu STICKY-MAX (fallback_duration_seconds,
	// xem model.LessonProgress) — một request sau đó khai duration NHỎ HƠN không được phép hạ mẫu
	// số xuống (mất dữ liệu/pct nhảy lùi).
	clientDuration := 0
	if req.DurationSeconds != nil {
		clientDuration = *req.DurationSeconds
	}
	durationSeconds := serverDuration
	usingFallbackDuration := serverDuration <= 0
	if usingFallbackDuration {
		durationSeconds = storedFallbackDuration
		if clientDuration > durationSeconds {
			durationSeconds = clientDuration
		}
	}

	// Chi hop nhat khi client THAT SU gui khoang moi VA co thoi luong lam mau so. Client cu
	// (chi gui status + video_watched_seconds) di nguyen duong cu ben duoi.
	hasRangePayload := len(req.PlayedRanges) > 0 && durationSeconds > 0
	var mergedRanges model.PlayedRanges
	var mergedSeconds int
	var creditLeft float64
	if hasRangePayload {
		// Chỉ tính thêm số giây MỚI mà thời gian thực của server cho phép (played_ranges_credit.go):
		// client khai [[0,D]] trong một request thì chỉ được phần ngân sách hiện có, không phải cả
		// bài. Đoạn đã tính từ trước (xem lại) không tốn ngân sách.
		var prevCredit float64
		var prevCreditAt *time.Time
		if progress != nil {
			prevCredit = progress.ProgressCreditSeconds
			prevCreditAt = progress.ProgressCreditedAt
		}
		// Chưa có mốc ghi nào: lấy lúc người học mở phiên học làm gốc (client một-phát như mobile chỉ
		// gửi ranges ở 90% và cuối video). Không có phiên nào thì rơi về khoản ban đầu.
		var playbackStart *time.Time
		if prevCreditAt == nil && s.playbackStarts != nil {
			start, err := s.playbackStarts.EarliestSessionStart(ctx, userID, lessonID, now.Add(-playbackStartWindow), now)
			if err != nil {
				return nil, err
			}
			playbackStart = start
		}
		budget := AccrueProgressCredit(prevCredit, prevCreditAt, playbackStart, now, durationSeconds)
		var credited int
		mergedRanges, mergedSeconds, credited = CreditNewPlayedRanges(storedRanges, toModelPlayedRanges(req.PlayedRanges), durationSeconds, budget)
		creditLeft = budget - float64(credited)
	}

	// Duong INSERT: ban ghi chua ton tai thi tao moi bang Save() nhu cu (khong co UPDATE de
	// GREATEST() dua vao, va khong co gi de ghi de). Ban ghi DA ton tai thi di duong UPDATE
	// nguyen tu ben duoi.
	if progress == nil {
		progress = &model.LessonProgress{
			UserID:         userID,
			LessonID:       lessonID,
			EnrollmentID:   enrollment.ID,
			Status:         "not_started",
			LastAccessedAt: now,
		}
		if req.PositionSeconds != nil {
			progress.LastPositionSeconds = *req.PositionSeconds
		}
		if usingFallbackDuration && durationSeconds > 0 {
			// Ban ghi moi tao: chua co gia tri fallback cu nao de GREATEST, ghi thang durationSeconds
			// (da la max(0, clientDuration) o tren).
			progress.FallbackDurationSeconds = durationSeconds
		}
		if hasRangePayload {
			progress.PlayedRanges = mergedRanges
			progress.VideoWatchedSecs = mergedSeconds
			progress.ProgressCreditSeconds = creditLeft
			progress.ProgressCreditedAt = &now
			if pct, ok := WatchedPercent(mergedSeconds, durationSeconds); ok {
				progress.WatchedPct = pct
			}
		} else if req.VideoWatchedSecs != nil {
			// TB (review vòng 2): clamp theo duration server-truth — khong cho client tu khai
			// mot so giay da xem VUOT QUA do dai that cua video (chi so "thoi gian hoc" khong duoc
			// phinh to vo han qua duong cu nay).
			progress.VideoWatchedSecs = clampToDuration(*req.VideoWatchedSecs, durationSeconds)
		}

		// C-2 (review vòng 2, BLOCKER): !usingFallbackDuration là điều kiện "mẫu số đáng tin" —
		// xem resolveLessonStatus. Vẫn ghi watched_pct/played_ranges như cũ, chỉ KHÔNG cấp completed.
		// R2 (code-reviewer-260919-1557): hasVideo tách bài "có video nhưng chưa biết duration"
		// (giữ nguyên chặn) khỏi bài "không có video nào" (server không có cách nào tự chốt, phải
		// tin status client gửi).
		status := resolveLessonStatus("not_started", req.Status, progress.WatchedPct, minVideoPct, !usingFallbackDuration, hasVideo)
		progress.Status = status
		if status == "completed" {
			progress.CompletedAt = &now
		}
		if req.ProgressPercent != nil {
			progress.ProgressPercent = *req.ProgressPercent
		}

		// F2: ON CONFLICT DO NOTHING thay cho Save() tho. inserted=false = request song song vua tao
		// ban ghi truoc (FOR UPDATE o tren khong khoa duoc dong chua ton tai): bao caller chay lai,
		// lan sau khoa duoc ban ghi do va di nhanh UPDATE, hop nhat len tren thay vi tra 400.
		inserted, err := repo.InsertLessonProgressIfAbsent(ctx, progress)
		if err != nil {
			return nil, err
		}
		if !inserted {
			return nil, errLessonProgressInsertRace
		}
		return progress, nil
	}

	// Trinh phat gui VI TRI phat hien tai (currentTime), khong phai so giay cong don.
	// Neu ghi de thang thi xem lai bai tu dau se GHI DE mot gia tri lon bang mot gia tri
	// nho, va chi so "thoi gian hoc" tren web tu dung giam. Cot nay ten la
	// video_watched_seconds nen ngu nghia dung la "da xem toi giay thu may" => chi tang.
	// Vi tri tua-lai co cot rieng (last_position_seconds), khong dung cot nay.
	//
	// Cac cot duoc ghi qua map nay: Save() cu ghi DE TOAN BO struct nen ghi de ca status/
	// completed_at ma request song song vua ghi. Map duoi day CHI chua dung cac cot thuc su doi,
	// va video_watched_seconds duoc day xuong SQL duoi dang GREATEST(...) de phep max la nguyen tu.
	updates := map[string]interface{}{
		"last_accessed_at": now,
		// updated_at: UpdateColumns bo qua hook tu dong cua GORM nen phai set tuong minh, neu khong
		// cot nay dung yen mai mai.
		"updated_at": now,
	}

	// ——— status: sticky, tu chot theo nguong, client khong duoc tu phong ———
	// watchedPctMoi la pct SAU khi hop nhat (hoac giu nguyen pct cu neu lan nay khong gui khoang).
	watchedPct := progress.WatchedPct
	if hasRangePayload {
		if pct, ok := WatchedPercent(mergedSeconds, durationSeconds); ok {
			watchedPct = pct
			updates["watched_pct"] = pct
		}
	}
	// C-2 (review vòng 2, BLOCKER): xem chú thích ở nhánh INSERT phía trên — cùng một điều kiện,
	// hai nhánh ghi phải luật giống nhau.
	status := resolveLessonStatus(progress.Status, req.Status, watchedPct, minVideoPct, !usingFallbackDuration, hasVideo)
	if status != progress.Status {
		updates["status"] = status
		if status == "completed" && progress.CompletedAt == nil {
			updates["completed_at"] = now
		}
	}
	if req.ProgressPercent != nil {
		updates["progress_percentage"] = *req.ProgressPercent
	}

	if hasRangePayload {
		// played_ranges duoc GHI DE (khong phai GREATEST): no la hop nhat cua khoang cu + khoang
		// moi, nen gia tri moi DA bao gom gia tri cu. Dung GREATEST o day la vo nghia.
		updates["played_ranges"] = mergedRanges
		updates["progress_credit_seconds"] = creditLeft
		updates["progress_credited_at"] = now
	}
	if req.PositionSeconds != nil {
		updates["last_position_seconds"] = *req.PositionSeconds
	}
	if usingFallbackDuration && clientDuration > 0 {
		// B-1 (review vòng 2): GREATEST() ngay trong SQL — cùng lý do với video_watched_seconds
		// bên dưới, phép max phải NGUYÊN TỬ ở tầng DB, không phải đọc-so sánh-ghi ở tầng Go (hai
		// request song song đọc cùng storedFallbackDuration cũ thì request ghi SAU sẽ đè mất giá
		// trị lớn hơn của request ghi TRƯỚC nếu làm ở Go).
		updates["fallback_duration_seconds"] = gorm.Expr("GREATEST(fallback_duration_seconds, ?)", clientDuration)
	}

	// watchedSeconds duoc truyen RIENG chu khong nam trong map: gia tri cua no phai di qua
	// GREATEST() trong cau UPDATE, khong duoc set tho.
	var watchedSeconds *int
	if hasRangePayload {
		// Tong do dai sau merge, KHONG phai con so client tu khai.
		watchedSeconds = &mergedSeconds
	} else if req.VideoWatchedSecs != nil {
		// TB (review vòng 2): clamp truoc khi day vao GREATEST() — khong clamp o day thi mot gia
		// tri client khai vuot duration van thang GREATEST va lam phinh video_watched_seconds vo
		// han qua duong cu nay.
		clamped := clampToDuration(*req.VideoWatchedSecs, durationSeconds)
		watchedSeconds = &clamped
	}

	updated, err := repo.UpdateLessonProgressFields(ctx, userID, lessonID, updates, watchedSeconds)
	if err != nil {
		return nil, err
	}
	if updated == nil {
		// Bản ghi bi xoa giua luc doc va luc ghi — khong co dong nao duoc UPDATE. Tra loi that thay
		// vi tra ve mot DTO mang gia tri chua he duoc ghi xuong DB.
		return nil, errors.New("lesson progress not found")
	}

	return updated, nil
}

// resolveServerVideoDuration (B-1, review vòng 2): nguồn sự thật thời lượng LÀ SERVER — ưu tiên
// lesson_contents (content Type="video".Duration, đây là loại content video THỰC SỰ được đọc/ghi
// bởi mọi service khác trong hệ thống), sau đó lesson_videos (bảng legacy — AutoMigrate vẫn tạo
// nhưng không repository/service nào khác đọc/ghi; tra theo đúng quyết định review dù trong thực
// tế gần như luôn trả 0). Trả 0 khi CẢ HAI đều không có duration dương (bài chưa gắn content
// video nào) — lúc đó caller (UpdateLessonProgress) mới được rơi về duration_seconds CLIENT khai.
// hasVideo tra ve true khi bai co it nhat mot content Type=="video" — bat ke content do da
// biet duration hay chua. Dung de phan biet hai truong hop trustedDuration=false rat khac nhau
// (R2, review report code-reviewer-260919-1557): (a) bai CO video nhung server chua biet duration
// (con duong C-2/luat 2b o tren, KHONG duoc dong lai — do la ban va chong gian lan), va (b) bai
// KHONG co video nao (chi exercise/livestream) — server se KHONG BAO GIO tu tinh duoc watched_pct
// cho truong hop nay nen phai tin status client gui len, neu khong khoa tuan tu se ket vinh vien
// o bai (a) hoac (b) tuy loai content.
func (s *EnrollmentService) resolveServerVideoDuration(ctx context.Context, lessonID uuid.UUID) (duration int, hasVideo bool, err error) {
	contents, err := s.lessonRepo.GetContentsByLessonID(ctx, lessonID)
	if err != nil {
		return 0, false, err
	}
	for _, c := range contents {
		if c.Type == "video" {
			hasVideo = true
			break
		}
	}

	// A1 (QA vòng 2, N5/S-P1-1): độ dài THẬT của video (video_uploads.duration, do ffmpeg đo) được
	// ưu tiên HƠN lesson_contents.duration khai tay — kể cả khi cột khai tay đã > 0. Trước đây chỉ
	// đối chiếu khi cột khai tay = 0, nên một content khai 900s cho video thật dài 5s làm mẫu số
	// sai: xem trọn 5s chỉ được 0,6% và bài KHÔNG BAO GIỜ đạt ngưỡng 90%. Chiều ngược lại (khai
	// ngắn hơn video thật) còn tệ hơn: xem vài giây là "hoàn thành". Server là nguồn sự thật, nên
	// khi server biết độ dài thật thì không tin con số khai tay.
	if uploadDur := s.realDurationFromVideoUpload(ctx, contents); uploadDur > 0 {
		return uploadDur, hasVideo, nil
	}
	for _, c := range contents {
		if c.Type == "video" && c.Duration > 0 {
			return c.Duration, true, nil
		}
	}

	// BLOCKER-1 (review vòng 3). lesson_contents.duration do người tạo content tự điền, nhưng
	// web KHÔNG gửi trường này (lesson-content.service.ts: CreateVideoContentDTO có `duration?`
	// nhưng call site duy nhất ở trang quản lý khoá không truyền) — nên trên thực tế gần như mọi
	// bài đều là 0. Khi đó C-2 chặn luôn đường `completed` HỢP LỆ, và với sequential=true khoá
	// học kẹt vĩnh viễn ở bài đầu.
	//
	// Thời lượng THẬT có trong video_uploads.duration, nhưng video worker chỉ ghi nó SAU khi
	// ffmpeg xử lý xong (video_processor.go), mà CreateContent lại chạy trước đó — web hiện
	// toast thành công ngay khi upload xong rồi giáo viên mới bấm tạo nội dung. Vì vậy backfill
	// một chiều lúc tạo content sẽ đọc phải nil và không chữa được gì.
	//
	// Tự chữa ở ĐÂY thay vì lúc tạo: đây là thời điểm ĐỌC duration (lúc ghi tiến độ), lúc đó
	// video đã xử lý xong nên không còn race — và nó chữa được cả những bài đã tạo từ trước.
	// (Đường chữa này nay nằm trong realDurationFromVideoUpload ở trên, chạy cho mọi content video.)

	legacy, err := s.lessonRepo.GetLegacyVideoDurationByLessonID(ctx, lessonID)
	if err != nil {
		return 0, hasVideo, err
	}
	if legacy > 0 {
		// Bang legacy chi ton tai video duration khi thuc su co video — coi nhu hasVideo.
		hasVideo = true
	}
	return legacy, hasVideo, nil
}

// realDurationFromVideoUpload trả thời lượng thật của video gốc trên video_uploads (khớp qua
// upload id nhúng trong URL HLS) cho content video đầu tiên tra được, và ghi lại xuống
// lesson_contents.duration khi cột đó đang lệch (0 hoặc khai tay sai) để các nhịp heartbeat sau
// và các màn hình khác đọc đúng. Trả 0 khi không tra được — mọi trường hợp đó đều là "không
// biết", không phải lỗi, nên không làm hỏng request tiến độ đang chạy. Video ngoài hệ thống
// (URL không phải HLS nội bộ, vd video mẫu của seed) không có bản ghi upload nên rơi về
// lesson_contents.duration — dữ liệu seed phải tự khai đúng (xem seeds/demo_courses.go).
func (s *EnrollmentService) realDurationFromVideoUpload(ctx context.Context, contents []model.LessonContent) int {
	if s.videoUploadRepo == nil {
		return 0
	}
	for i := range contents {
		c := &contents[i]
		if c.Type != "video" || c.VideoURL == nil {
			continue
		}
		m := hlsUploadIDPattern.FindStringSubmatch(*c.VideoURL)
		if len(m) < 2 {
			continue
		}
		uploadID, err := uuid.Parse(m[1])
		if err != nil {
			continue
		}
		upload, err := s.videoUploadRepo.GetUploadByID(ctx, uploadID)
		if err != nil || upload == nil || upload.Duration == nil || *upload.Duration <= 0 {
			continue
		}
		uploadDur := int(*upload.Duration)
		if uploadDur == c.Duration {
			return uploadDur
		}
		// Ghi lại để lần sau rẻ. Dùng UpdateContentDuration (một cột) chứ KHÔNG dùng
		// UpdateContent — UpdateContent là db.Save() nên ghi đè MỌI cột từ struct vừa nạp, sẽ
		// nuốt im lặng thay đổi của request song song (C-5). Ghi hỏng thì vẫn trả duration vừa
		// tìm được: không đánh đổi lợi ích cache lấy việc chặn tiến độ học — nhưng phải LOG,
		// không được nuốt.
		if err := s.lessonRepo.UpdateContentDuration(ctx, c.ID, uploadDur); err != nil {
			log.Printf("[WARN] Khong ghi nguoc duoc duration cho lesson_content %s: %v", c.ID, err)
		}
		return uploadDur
	}
	return 0
}

// hlsUploadIDPattern khớp upload id trong URL HLS dạng "/api/hls/{uploadId}/master.m3u8" —
// cùng dạng mà lesson_content_service.go dùng để dựng lại URL.
var hlsUploadIDPattern = regexp.MustCompile(`/hls/([a-f0-9-]{36})`)

// clampToDuration (B-1/TB, review vòng 2): CẮT (không xoá) một giá trị giây về duration khi vượt
// quá — dùng cho đường watched-seconds cũ (video_watched_seconds) để một client khai một số giây
// lớn hơn độ dài thật của video không thể phình "thời gian học" vô hạn. duration<=0 (chưa biết
// duration nào, kể cả fallback) nghĩa là không có gì để clamp — trả nguyên giá trị.
func clampToDuration(seconds, duration int) int {
	if duration > 0 && seconds > duration {
		return duration
	}
	return seconds
}

// defaultMinVideoPct la nguong watched_pct mac dinh (contract §1) khi course.min_video_pct
// chua duoc set (0 tren cac dong cu vua duoc AutoMigrate them cot).
const defaultMinVideoPct = 90

// resolveLessonStatus quyet dinh status SAU cung cua mot lan ghi tien do.
//
// Ba luat, theo dung thu tu:
//  1. `completed` la BAT BIEN — mot khi da completed thi khong bao gio ha cap (status chi di len,
//     xem lessonProgressStatusRank). Beacon dong tab luon gui cung "in_progress", ghi de vo dieu
//     kien se lam CountCompletedMandatory tut so va % tien do khoa hoc giam moi lan xem lai bai cu.
//  2. Server TU chot `completed` khi watched_pct >= minVideoPct — NHUNG chi khi mẫu số của
//     watched_pct là sự thật phía server (trustedDuration, xem luật 2b bên dưới).
//  3. `completed` do CLIENT gui len bi BO QUA (contract §1): no chi duoc chap nhan khi chinh server
//     cung tinh ra pct dat nguong (truong hop 2). Neu khong thi keo thanh tua toi cuoi video la
//     xong bai — dung lo hong ma played_ranges sinh ra de bit.
//
// Cac gia tri status khac (not_started/in_progress) van theo luat cu: chi ghi khi cap bac moi >=
// cap bac hien tai.
//
// LUAT 2b (C-2, review vòng 2 — BLOCKER): trustedDuration=false nghia la KHONG co duration nao
// phia server (lesson_contents.lesson_videos deu 0), nen mẫu số của watched_pct chinh là
// duration_seconds do CLIENT tu khai (xem usingFallbackDuration ở UpdateLessonProgress). Lúc đó
// watched_pct là một con số do client kiểm soát: request {"duration_seconds":10,
// "played_ranges":[[0,10]]} cho watched_pct=100 trên một bài dài 1200s và tự chốt completed —
// mà completed là sticky nên không thu hồi được (sticky-max của fallback_duration_seconds chỉ bảo
// vệ các request SAU, không rút lại lần hoàn thành đã cấp). Vì vậy khi mẫu số chưa phải
// server-truth thì KHÔNG cho watched_pct tự chốt completed; played_ranges/watched_pct vẫn được
// ghi như thường nên không mất dữ liệu, chỉ khoản "cấp completed" bị giữ lại cho tới khi biết
// duration thật của video. KHONG phai phép đảo luật 1: current=="completed" vẫn giữ nguyên.
//
// LUAT 2c (R2, code-reviewer-260919-1557): trustedDuration=false GOM HAI truong hop rat khac
// nhau — (a) bai CO content video that nhung server chua biet duration (vi chua co ai dien/chua
// xu ly xong) — day la duong luat 2b o tren, PHAI giu nguyen chan de khong mo lo hong gian lan
// duration; va (b) bai KHONG co content video nao (chi exercise/livestream, xem
// resolveServerVideoDuration) — server se KHONG BAO GIO tu tinh duoc watched_pct cho truong hop
// nay (khong co video nghia la khong co "watched_pct" nao co y nghia), nen client "completed" la
// nguon su that DUY NHAT. Neu khong tach hai truong hop, khoa hoc bat sequential se ket vinh vien
// o bat ky bai nao chi co exercise/livestream (R2). hasVideo phan biet hai truong hop: false =>
// (b) => chap nhan completed do client gui; true => (a) => giu nguyen luat 3 (tu choi).
func resolveLessonStatus(current string, requested *string, watchedPct decimal.Decimal, minVideoPct int, trustedDuration bool, hasVideo bool) string {
	reachedThreshold := trustedDuration && minVideoPct > 0 && watchedPct.GreaterThanOrEqual(decimal.NewFromInt(int64(minVideoPct)))

	next := current
	if reachedThreshold {
		next = "completed"
	}

	if requested == nil {
		return next
	}
	if *requested == "completed" {
		if !hasVideo {
			// Luat 2c(b): khong co video nao de server tu cham — tin client.
			return "completed"
		}
		// Luat 2c(a)/luat 3: co video nhung server chua biet duration — chi nhan khi server
		// cung da ket luan dat nguong (reachedThreshold, gop vao next o tren).
		return next
	}
	if lessonProgressStatusRank[*requested] >= lessonProgressStatusRank[next] {
		return *requested
	}
	return next
}

// nextLessonUnlocked tra ve bai ke tiep theo thu tu hien thi da MO chua, sau khi bai hien tai
// duoc ghi (contract §1, `next_lesson_unlocked`).
//
// Khoa khong bat `sequential` thi moi bai deu mo, nen chi can biet co bai ke tiep hay khong.
// Khoa bat `sequential` thi bai ke tiep chi mo khi bai hien tai da completed — day chinh la
// dieu kien ma §2 dung lai de tinh `locked` cho curriculum.
//
// Bai cuoi cua khoa tra ve false: khong co bai nao de mo them.
func nextLessonUnlocked(lessonOrder []uuid.UUID, currentLessonID uuid.UUID, sequential bool, currentStatus string) bool {
	idx := -1
	for i, id := range lessonOrder {
		if id == currentLessonID {
			idx = i
			break
		}
	}
	if idx < 0 || idx+1 >= len(lessonOrder) {
		return false
	}
	if !sequential {
		return true
	}
	return currentStatus == "completed"
}

// toModelPlayedRanges doi khuon DTO sang kieu cua model (dto khong duoc biet ve model).
func toModelPlayedRanges(in []dto.PlayedRangeDTO) []model.PlayedRange {
	if len(in) == 0 {
		return nil
	}
	out := make([]model.PlayedRange, 0, len(in))
	for _, r := range in {
		out = append(out, model.PlayedRange{Start: r.Start, End: r.End})
	}
	return out
}

// watchedSecondsCuaBanGhi tra ve "da xem bao nhieu giay" theo contract §1.
//
// Uu tien played_ranges: do la du lieu chong tua, va tong do dai sau merge moi la con so dung.
// Ban ghi cu (ghi truoc Phase 1, chua co khoang nao) van phai doc duoc so cu tu
// video_watched_seconds, neu khong man hinh chi tiet se hien "0 giay da xem" cho nguoi hoc da
// hoc tu truoc.
func watchedSecondsCuaBanGhi(p *model.LessonProgress) int {
	if len(p.PlayedRanges) > 0 {
		return totalPlayedSeconds(p.PlayedRanges)
	}
	return p.VideoWatchedSecs
}

// finishLessonProgressStateUpdate tinh lai tien do ghi danh va tra ve DTO trang thai (contract §1).
func (s *EnrollmentService) finishLessonProgressStateUpdate(
	ctx context.Context,
	enrollment *model.Enrollment,
	progress *model.LessonProgress,
	nextUnlocked bool,
) (*dto.LessonProgressStateDTO, error) {
	if err := s.recalculateProgress(ctx, enrollment); err != nil {
		return nil, err
	}
	courseCompleted := enrollment.ProgressPercent.Equal(decimal.NewFromInt(100))
	return toLessonProgressStateDTO(progress, nextUnlocked, courseCompleted), nil
}

func toLessonProgressStateDTO(p *model.LessonProgress, nextUnlocked bool, courseCompleted bool) *dto.LessonProgressStateDTO {
	watchedPct, _ := p.WatchedPct.Float64()
	out := &dto.LessonProgressStateDTO{
		LessonID:            p.LessonID,
		Status:              p.Status,
		WatchedSeconds:      watchedSecondsCuaBanGhi(p),
		WatchedPct:          watchedPct,
		LastPositionSeconds: p.LastPositionSeconds,
		NextLessonUnlocked:  nextUnlocked,
		CourseCompleted:     courseCompleted,
	}
	if p.CompletedAt != nil {
		// .UTC() BAT BUOC: Format voi layout "...15:04:05Z" chi la mot CHU CAI 'Z' theo dung nghia
		// den, khong phai chi thi UTC — neu p.CompletedAt la gio dia phuong (khong phai UTC), no
		// van bi gan hau to Z, ngu y SAI la UTC. time.RFC3339 + .UTC() moi dung.
		formatted := p.CompletedAt.UTC().Format(time.RFC3339)
		out.CompletedAt = &formatted
	}
	return out
}

func (s *EnrollmentService) recalculateProgress(ctx context.Context, enrollment *model.Enrollment) error {
	completed, err := s.enrollmentRepo.CountCompletedMandatory(ctx, enrollment.ID)
	if err != nil {
		return err
	}

	total, err := s.enrollmentRepo.CountTotalMandatory(ctx, enrollment.CourseID)
	if err != nil {
		return err
	}

	var progressPercent decimal.Decimal
	if total > 0 {
		progressPercent = decimal.NewFromInt(completed).Mul(decimal.NewFromInt(100)).Div(decimal.NewFromInt(total))
	}

	now := time.Now()
	enrollment.ProgressPercent = progressPercent
	enrollment.CompletedLessons = int(completed)
	enrollment.TotalLessons = int(total)
	enrollment.LastAccessedAt = &now
	if err := s.enrollmentRepo.UpdateEnrollmentProgress(ctx, enrollment.ID, progressPercent, int(completed), int(total), now); err != nil {
		return err
	}

	// Auto-complete enrollment when 100%
	if progressPercent.Equal(decimal.NewFromInt(100)) {
		firstCompletion := enrollment.CompletedAt == nil
		enrollment.CompletedAt = &now
		if err := s.enrollmentRepo.Update(ctx, enrollment); err != nil {
			return err
		}
		if firstCompletion {
			s.points.CourseCompleted(ctx, enrollment.UserID, enrollment.CourseID)
		}
	}

	return nil
}

// toPendingAssignmentDTOs chuyen doi tu repository type sang DTO.
func toPendingAssignmentDTOs(infos []repository.PendingAssignmentInfo) []dto.PendingAssignmentDTO {
	if len(infos) == 0 {
		return []dto.PendingAssignmentDTO{}
	}
	result := make([]dto.PendingAssignmentDTO, len(infos))
	for i, info := range infos {
		result[i] = dto.PendingAssignmentDTO{
			ID:         info.ID,
			Title:      info.Title,
			CourseName: info.CourseName,
			LessonID:   info.LessonID,
		}
		if info.EndTime != nil {
			formatted := info.EndTime.UTC().Format(time.RFC3339)
			result[i].DueDate = &formatted
		}
	}
	return result
}

// setWatchedSeconds gan WatchedSeconds cho mot DTO ghi danh.
//
// Ly do ton tai (review 260912, finding #3): WatchedSeconds la `int` KHONG `omitempty`, nen MOI
// noi tao EnrollmentResponseDTO deu phai gan. Truoc day chi GetMyEnrollments gan, con Enroll
// (ca hai nhanh) va GetEnrollmentDetail tra ve 0 — client khong phan biet duoc "chua xem gi"
// voi "endpoint nay khong tinh". Giu duong ghi nay o DUNG MOT cho de khong lap lai loi do.
func setWatchedSeconds(d *dto.EnrollmentResponseDTO, seconds int) *dto.EnrollmentResponseDTO {
	d.WatchedSeconds = seconds
	return d
}

// sumWatchedSeconds cong don video_watched_seconds cua cac ban ghi tien do DA CO SAN trong bo nho.
//
// Dung cho endpoint chi tiet: GetDetailByID da Preload("LessonProgress") nen du lieu nam san
// trong enrollment.LessonProgress — khong can them truy van nao, va cung khong vi pham chan N+1
// (khong co vong lap tren nhieu ghi danh o day; endpoint danh sach VAN dung mot cau GROUP BY
// duy nhat qua SumWatchedSecondsByEnrollmentIDs).
func sumWatchedSeconds(progresses []model.LessonProgress) int {
	total := 0
	for i := range progresses {
		total += progresses[i].VideoWatchedSecs
	}
	return total
}

func (s *EnrollmentService) toEnrollmentResponseDTO(enrollment *model.Enrollment) *dto.EnrollmentResponseDTO {
	resp := &dto.EnrollmentResponseDTO{
		ID:               enrollment.ID,
		UserID:           enrollment.UserID,
		CourseID:         enrollment.CourseID,
		EnrolledAt:       enrollment.EnrolledAt.UTC().Format(time.RFC3339),
		ProgressPercent:  enrollment.ProgressPercent,
		CompletedLessons: enrollment.CompletedLessons,
		TotalLessons:     enrollment.TotalLessons,
	}
	// Course chỉ có khi ghi danh được Preload("Course"); không thì để trống (omitempty) thay vì đoán.
	if enrollment.Course.ID != uuid.Nil {
		resp.CourseDeliveryMode = enrollment.Course.DeliveryMode
	}
	if enrollment.CompletedAt != nil {
		formatted := enrollment.CompletedAt.UTC().Format(time.RFC3339)
		resp.CompletedAt = &formatted
	}
	if enrollment.LastAccessedAt != nil {
		formatted := enrollment.LastAccessedAt.UTC().Format(time.RFC3339)
		resp.LastAccessedAt = &formatted
	}
	return resp
}

func (s *EnrollmentService) toLessonProgressResponseDTO(lp *model.LessonProgress) *dto.LessonProgressResponseDTO {
	resp := &dto.LessonProgressResponseDTO{
		ID:               lp.ID,
		UserID:           lp.UserID,
		LessonID:         lp.LessonID,
		EnrollmentID:     lp.EnrollmentID,
		Status:           lp.Status,
		ProgressPercent:  lp.ProgressPercent,
		VideoWatchedSecs: lp.VideoWatchedSecs,
		LastAccessedAt:   lp.LastAccessedAt.UTC().Format(time.RFC3339),
	}
	if lp.CompletedAt != nil {
		formatted := lp.CompletedAt.UTC().Format(time.RFC3339)
		resp.CompletedAt = &formatted
	}
	return resp
}

// GetCourseEnrollments returns all enrollments for a course (instructor view)
func (s *EnrollmentService) GetCourseEnrollments(ctx context.Context, courseID, actorID uuid.UUID, isAdmin bool, page, pageSize int) (*dto.CourseEnrollmentListDTO, error) {
	// S5: danh sách học viên ghi danh (id, tên, tiến độ) là dữ liệu riêng tư của khoá: chỉ chủ khoá và admin. Khoá
	// chưa xuất bản mà người gọi không sở hữu thì 404 (như mọi route đọc khoá khác); khoá đã xuất bản thì 403.
	course, err := s.courseRepo.GetByID(ctx, courseID)
	if err != nil {
		return nil, err
	}
	if course == nil {
		return nil, ErrCourseHidden
	}
	if !isAdmin && course.InstructorID != actorID {
		if isPrivateCourseStatus(course.Status) {
			return nil, ErrCourseHidden
		}
		return nil, ErrNotCourseOwner
	}
	if page < 1 {
		page = 1
	}
	pageSize = utils.ClampPageSize(pageSize, 20, 100)

	enrollments, total, err := s.enrollmentRepo.GetByCourseID(ctx, courseID, page, pageSize)
	if err != nil {
		return nil, err
	}

	items := make([]dto.CourseEnrollmentItemDTO, len(enrollments))
	for i, e := range enrollments {
		items[i] = dto.CourseEnrollmentItemDTO{
			ID:              e.ID,
			UserID:          e.UserID,
			EnrolledAt:      e.EnrolledAt.UTC().Format(time.RFC3339),
			ProgressPercent: e.ProgressPercent,
		}

		if e.User.FullName != nil {
			items[i].UserName = *e.User.FullName
		}
		if e.CompletedAt != nil {
			formatted := e.CompletedAt.UTC().Format(time.RFC3339)
			items[i].CompletedAt = &formatted
		}
	}

	return &dto.CourseEnrollmentListDTO{
		Enrollments: items,
		Total:       total,
		Page:        page,
		PageSize:    pageSize,
	}, nil
}

// DebugGetCourseEnrollments returns all enrollments including soft-deleted (for debugging)
func (s *EnrollmentService) DebugGetCourseEnrollments(ctx context.Context, courseID uuid.UUID) ([]dto.DebugEnrollmentDTO, error) {
	enrollments, err := s.enrollmentRepo.GetByCourseIDIncludeDeleted(ctx, courseID)
	if err != nil {
		return nil, err
	}

	result := make([]dto.DebugEnrollmentDTO, len(enrollments))
	for i, e := range enrollments {
		result[i] = dto.DebugEnrollmentDTO{
			ID:         e.ID,
			UserID:     e.UserID,
			CourseID:   e.CourseID,
			EnrolledAt: e.EnrolledAt.UTC().Format(time.RFC3339),
			IsDeleted:  e.DeletedAt.Valid,
		}

		if e.DeletedAt.Valid {
			formatted := e.DeletedAt.Time.UTC().Format(time.RFC3339)
			result[i].DeletedAt = &formatted
		}
	}

	return result, nil
}

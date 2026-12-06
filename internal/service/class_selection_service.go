package service

// Chọn lớp khi mua khoá (contract plans/reports/class-selection-contract-261130.md): liệt kê lớp đang mở của khoá và
// kiểm tra một lựa chọn lớp. Việc xếp lớp SAU thanh toán + thông báo nằm ở class_selection_assign.go.

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// Mã lỗi ổn định cho client (web đọc theo mã, không theo câu chữ).
const (
	ClassNotOpenCode = "CLASS_NOT_OPEN"
	ClassFullCode    = "CLASS_FULL"
)

const dateLayout = "2006-01-02"

// defaultRecoverGrace: xem ClassSelectionService.recoverGrace.
const defaultRecoverGrace = 30 * time.Second

// ClassSelectionNotifier: phần của NotificationService mà luồng chọn lớp cần (interface hẹp để test thay được).
type ClassSelectionNotifier interface {
	SendNotification(req dto.CreateNotificationDTO) error
}

// ClassPickResolver: kiểm tra một lựa chọn lớp cho một khoá; trả lớp khi hợp lệ, nil khi khoá không có lớp (khoá tự học).
type ClassPickResolver interface {
	ResolveClassPickFor(ctx context.Context, userID, courseID, classID uuid.UUID) (*model.Class, error)
}

type ClassSelectionService struct {
	repo      *repository.ClassSelectionRepository
	classRepo repository.ClassRepositoryInterface
	notifier  ClassSelectionNotifier
	now       func() time.Time
	// recoverGrace: thời gian chừa sau lúc đơn hoàn tất trước khi RecoverPending chạy lại bước xếp lớp (lượt ngay sau commit có
	// thể còn đang chạy). Test đặt 0.
	recoverGrace time.Duration
	// timetableCache: xoá cache GET /me/timetable của học viên vừa được xếp vào lớp (nil = không cache). Xem WithTimetableCache.
	timetableCache *redis.Client
}

// WithTimetableCache nối Redis để học viên được xếp lớp thấy lịch lớp ngay thay vì sau khi cache thời khoá biểu hết hạn.
func (s *ClassSelectionService) WithTimetableCache(rdb *redis.Client) *ClassSelectionService {
	s.timetableCache = rdb
	return s
}

func NewClassSelectionService(repo *repository.ClassSelectionRepository, classRepo repository.ClassRepositoryInterface) *ClassSelectionService {
	return &ClassSelectionService{repo: repo, classRepo: classRepo, now: time.Now, recoverGrace: defaultRecoverGrace}
}

// SetNotifier nối bộ gửi thông báo (setter giống CourseReviewService.SetNotifier). nil = không gửi — nhưng lỗi xếp lớp vẫn được log.
func (s *ClassSelectionService) SetNotifier(n ClassSelectionNotifier) { s.notifier = n }

// OpenClasses: GET /courses/:course_id/open-classes. viewerID = uuid.Nil với khách. 404 khi khoá không tồn tại hoặc chưa xuất bản.
func (s *ClassSelectionService) OpenClasses(ctx context.Context, courseID, viewerID uuid.UUID) ([]dto.OpenClassDTO, error) {
	course, err := s.repo.GetCourseBrief(ctx, courseID)
	if err != nil {
		return nil, err
	}
	if course == nil || course.Status != model.CourseStatusPublished {
		return nil, apperr.NotFound("course not found")
	}
	now := s.now().In(vnZone)
	today := now.Format(dateLayout)
	classes, err := s.repo.ListActiveClasses(ctx, courseID, today)
	if err != nil {
		return nil, err
	}
	// Phí sàn: lớp của trung tâm đang hết hạn không hiện để chọn / mua.
	open := classes[:0]
	for _, c := range classes {
		if c.OrganizationID != nil && classPartnerLocked(ctx, c.ID) {
			continue
		}
		open = append(open, c)
	}
	classes = open
	out := make([]dto.OpenClassDTO, 0, len(classes))
	if len(classes) == 0 {
		return out, nil
	}
	ids := make([]uuid.UUID, len(classes))
	var orgIDs []uuid.UUID
	for i, c := range classes {
		ids[i] = c.ID
		if c.OrganizationID != nil {
			orgIDs = append(orgIDs, *c.OrganizationID)
		}
	}
	counts, err := s.repo.StudentCounts(ctx, ids)
	if err != nil {
		return nil, err
	}
	teachers, err := s.repo.ClassTeachers(ctx, ids)
	if err != nil {
		return nil, err
	}
	schedules, err := s.repo.ActiveSchedules(ctx, ids)
	if err != nil {
		return nil, err
	}
	nextSessions, err := s.repo.NextSessions(ctx, ids, today, now.Format("15:04"))
	if err != nil {
		return nil, err
	}
	orgNames, err := s.repo.OrganizationNames(ctx, orgIDs)
	if err != nil {
		return nil, err
	}
	members := map[uuid.UUID]bool{}
	if viewerID != uuid.Nil {
		if members, err = s.repo.MemberClassIDs(ctx, viewerID, ids); err != nil {
			return nil, err
		}
	}

	teachersBy := map[uuid.UUID][]dto.OpenClassTeacher{}
	for _, t := range teachers {
		teachersBy[t.ClassID] = append(teachersBy[t.ClassID], dto.OpenClassTeacher{ID: t.ID, FullName: t.FullName})
	}
	schedulesBy := map[uuid.UUID][]model.ClassSchedule{}
	for _, sc := range schedules {
		schedulesBy[sc.ClassID] = append(schedulesBy[sc.ClassID], sc)
	}
	for _, c := range classes {
		d := dto.OpenClassDTO{
			ID: c.ID, Name: c.Name, Description: c.Description,
			StartDate: dateString(c.StartDate), EndDate: dateString(c.EndDate),
			MaxStudents: c.MaxStudents, StudentCount: counts[c.ID],
			Teachers: teachersBy[c.ID], Schedules: make([]dto.OpenClassSchedule, 0, len(schedulesBy[c.ID])),
			IsMember: members[c.ID],
		}
		if d.Teachers == nil {
			d.Teachers = []dto.OpenClassTeacher{}
		}
		if c.MaxStudents != nil {
			left := seatsLeft(*c.MaxStudents, d.StudentCount)
			d.SeatsLeft = &left
			d.IsFull = left == 0
		}
		if c.OrganizationID != nil {
			if name, ok := orgNames[*c.OrganizationID]; ok {
				d.OrganizationName = &name
			}
		}
		for _, sc := range schedulesBy[c.ID] {
			d.Schedules = append(d.Schedules, dto.OpenClassSchedule{
				DayOfWeek: sc.DayOfWeek, StartTime: string(sc.StartTime), EndTime: string(sc.EndTime), Room: sc.Room,
				EffectiveFrom: dateString(&sc.EffectiveFrom), EffectiveUntil: dateString(sc.EffectiveUntil),
			})
		}
		if se, ok := nextSessions[c.ID]; ok {
			d.NextSession = &dto.OpenClassNextSession{Date: se.Date.Format(dateLayout), StartTime: string(se.StartTime), EndTime: string(se.EndTime)}
		} else {
			d.NextSession = nextSessionFromSchedules(&c, schedulesBy[c.ID], now)
		}
		out = append(out, d)
	}
	return out, nil
}

// ResolveClassPick kiểm tra học viên chọn lớp classID cho khoá courseID: khoá phải đang xuất bản, lớp phải thuộc khoá,
// status=active, chưa kết thúc (400 CLASS_NOT_OPEN) và còn chỗ (409 CLASS_FULL). Trả lớp để caller lấy tên. Khoá tự học không có
// lớp nên lựa chọn lớp bị BỎ QUA (trả nil, nil) thay vì lỗi: giỏ/lần mua lại cũ có thể còn class_id của một lớp đã lưu trữ mà
// giao diện không còn hiện, không được chặn thanh toán vì nó; caller coi nil là "không chọn lớp". Lỗi mang
// course_id/class_id/tên khoá để web chỉ đúng mục; khoá chưa xuất bản thì KHÔNG lộ tên khoá/lớp hay tình trạng chỗ.
func (s *ClassSelectionService) ResolveClassPick(ctx context.Context, courseID, classID uuid.UUID) (*model.Class, error) {
	course, err := s.repo.GetCourseBrief(ctx, courseID)
	if err != nil {
		return nil, err
	}
	if course != nil && course.Status == model.CourseStatusPublished && course.DeliveryMode != model.CourseDeliveryModeCohort {
		return nil, nil
	}
	fields := map[string]any{"course_id": courseID, "class_id": classID}
	notOpen := func(msg string) error {
		return apperr.BadRequestCode(ClassNotOpenCode, msg).WithFields(fields)
	}
	if course == nil || course.Status != model.CourseStatusPublished {
		return nil, notOpen("Lớp đã chọn không thuộc khoá học này")
	}
	class, err := s.repo.GetClass(ctx, classID)
	if err != nil {
		return nil, err
	}
	fields["course_title"] = course.Title
	switch {
	case class == nil || class.CourseID == nil || *class.CourseID != courseID:
		return nil, notOpen("Lớp đã chọn không thuộc khoá học này")
	case class.Status != "active":
		return nil, notOpen("Lớp " + class.Name + " hiện không mở đăng ký")
	case isClassEnded(class, s.now()):
		return nil, notOpen("Lớp " + class.Name + " đã kết thúc")
	case classPartnerLocked(ctx, class.ID):
		// Phí sàn: lớp của đối tác đang hết hạn không nhận ghi danh / mua.
		return nil, notOpen("Lớp " + class.Name + " tạm ngừng nhận đăng ký")
	}
	if ended, err := s.classEnded(ctx, class); err != nil {
		return nil, err
	} else if ended {
		return nil, notOpen("Lớp " + class.Name + " đã kết thúc")
	}
	fields["class_name"] = class.Name
	if class.MaxStudents != nil {
		counts, err := s.repo.StudentCounts(ctx, []uuid.UUID{classID})
		if err != nil {
			return nil, err
		}
		if seatsLeft(*class.MaxStudents, counts[classID]) == 0 {
			return nil, apperr.ConflictCode(ClassFullCode, "Lớp "+class.Name+" của khoá "+course.Title+" vừa hết chỗ, vui lòng chọn lớp khác").WithFields(fields)
		}
	}
	return class, nil
}

// ResolveClassPickFor: ResolveClassPick cho một người học cụ thể (học viên, hoặc con khi phụ huynh mua). Thêm luật một học viên một
// lớp mỗi khoá: đã học một lớp KHÁC của khoá thì 409 ERR_ALREADY_IN_COURSE_CLASS nêu lớp đang học. Chọn đúng lớp đang học thì không
// phải xung đột (bước xếp lớp coi là đã là thành viên).
func (s *ClassSelectionService) ResolveClassPickFor(ctx context.Context, userID, courseID, classID uuid.UUID) (*model.Class, error) {
	class, err := s.ResolveClassPick(ctx, courseID, classID)
	if err != nil || class == nil {
		return class, err
	}
	member, err := s.repo.MemberClassesInCourse(ctx, userID, courseID)
	if err != nil {
		return nil, err
	}
	for _, m := range member {
		if m.ID == classID {
			return class, nil
		}
	}
	if len(member) > 0 {
		return nil, alreadyInCourseClassErr(courseID, member[0].ID, member[0].Name, nil)
	}
	return class, nil
}

// TakesClasses: khoá có lớp (khoá cohort) không. Khoá không tồn tại coi như không.
func (s *ClassSelectionService) TakesClasses(ctx context.Context, courseID uuid.UUID) (bool, error) {
	course, err := s.repo.GetCourseBrief(ctx, courseID)
	if err != nil || course == nil {
		return false, err
	}
	return course.DeliveryMode == model.CourseDeliveryModeCohort, nil
}

// EnsureCourseOpen: khoá có nhận đăng ký/chọn lớp không, theo đúng lỗi của EnrollmentService.Enroll (ErrCourseHidden = 404 khi
// không tồn tại hoặc chưa xuất bản, ErrCourseNotForSale khi ngừng bán). Ghi danh miễn phí gọi trước ResolveClassPick để lớp/khoá
// của khoá nháp không bị lộ qua CLASS_FULL/CLASS_NOT_OPEN.
func (s *ClassSelectionService) EnsureCourseOpen(ctx context.Context, courseID uuid.UUID) error {
	course, err := s.repo.GetCourseBrief(ctx, courseID)
	if err != nil {
		return err
	}
	switch {
	case course == nil || isPrivateCourseStatus(course.Status):
		return ErrCourseHidden
	case isCourseNotForSale(course.Status):
		return ErrCourseNotForSale
	}
	return nil
}

// MyClassInCourse: GET /courses/:course_id/my-class. Lớp đang học của userID trong khoá (mới tham gia trước); nil khi chưa có
// lớp nào (kể cả khoá không tồn tại: không lộ gì).
func (s *ClassSelectionService) MyClassInCourse(ctx context.Context, userID, courseID uuid.UUID) (*dto.MyClassDTO, error) {
	classes, err := s.repo.MemberClassesInCourse(ctx, userID, courseID)
	if err != nil || len(classes) == 0 {
		return nil, err
	}
	c := classes[0]
	return &dto.MyClassDTO{ClassID: c.ID, ClassName: c.Name, Status: c.Status, IsEnded: isClassEnded(&c, s.now()),
		PartnerLocked: c.OrganizationID != nil && classPartnerLocked(ctx, c.ID)}, nil
}

// ClassNameOf: tên lớp (nil khi class nil) dạng con trỏ cho DTO.
func ClassNameOf(c *model.Class) *string {
	if c == nil {
		return nil
	}
	return &c.Name
}

func dateString(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format(dateLayout)
	return &s
}

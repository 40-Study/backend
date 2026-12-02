package service

// Fixture dùng chung cho test chọn lớp khi mua khoá (Postgres thật, schema tạm như orderFixture).

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/socket"
)

type csFixture struct {
	t        *testing.T
	db       *gorm.DB
	sel      *ClassSelectionService
	orders   *OrderService
	payments *PaymentService
	cart     *CartService
	enroll   *EnrollmentService
}

func newCSFixture(t *testing.T) *csFixture {
	t.Helper()
	db := isolatedAPISchema(t)
	selRepo := repository.NewClassSelectionRepository(db)
	sel := NewClassSelectionService(selRepo, repository.NewClassRepository(db))
	sel.SetNotifier(NewNotificationService(repository.NewNotificationRepository(db), socket.NewNotifier(socket.NewHub())))
	orders := NewOrderService(repository.NewOrderRepository(db), repository.NewOrderItemRepository(db),
		repository.NewCourseRepository(db), repository.NewCartItemRepository(db), nil, nil)
	orders.SetClassSelection(sel)
	payments := NewPaymentService(repository.NewOrderRepository(db), repository.NewOrderStatusHistoryRepository(db),
		repository.NewEnrollmentRepository(db), nil, nil, nil)
	payments.SetClassSelection(sel)
	cart := NewCartService(repository.NewCartItemRepository(db), repository.NewCourseRepository(db), repository.NewEnrollmentRepository(db)).
		WithClassSelection(sel, selRepo)
	enroll := NewEnrollmentService(repository.NewEnrollmentRepository(db), repository.NewCourseRepository(db), nil, nil)
	return &csFixture{t: t, db: db, sel: sel, orders: orders, payments: payments, cart: cart, enroll: enroll}
}

func (f *csFixture) user(name string) model.User {
	f.t.Helper()
	s := uuid.NewString()
	u := model.User{Email: "cs-" + name + "-" + s + "@40study.test", PasswordHash: "x", UserName: "cs-" + name + "-" + s[:8]}
	mustCreate(f.t, f.db, &u)
	return u
}

// course tạo khoá đã xuất bản (mặc định tự học; class() đổi sang cohort khi gắn lớp); price 0 = khoá miễn phí.
func (f *csFixture) course(instructor model.User, title string, price int64) model.Course {
	f.t.Helper()
	c := model.Course{InstructorID: instructor.ID, Title: title, Slug: "cs-" + uuid.NewString(), Price: decimal.NewFromInt(price), Status: model.CourseStatusPublished}
	mustCreate(f.t, f.db, &c)
	return c
}

// day trả ngày lịch (giờ VN) cách hôm nay n ngày, dạng lưu cột DATE.
func dayVN(n int) *time.Time {
	d, _ := time.Parse(dateLayout, time.Now().In(vnZone).AddDate(0, 0, n).Format(dateLayout))
	return &d
}

type classOpt func(*model.Class)

func withMax(n int) classOpt               { return func(c *model.Class) { c.MaxStudents = &n } }
func withStatus(s string) classOpt         { return func(c *model.Class) { c.Status = s } }
func startsOn(n int) classOpt              { return func(c *model.Class) { c.StartDate = dayVN(n) } }
func endsOn(n int) classOpt                { return func(c *model.Class) { c.EndDate = dayVN(n) } }
func inOrg(o *model.Organization) classOpt { return func(c *model.Class) { c.OrganizationID = &o.ID } }

func (f *csFixture) class(course model.Course, name string, opts ...classOpt) model.Class {
	f.t.Helper()
	c := model.Class{Name: name, CourseID: &course.ID, Status: "active"}
	for _, o := range opts {
		o(&c)
	}
	mustCreate(f.t, f.db, &c)
	// Khoá có lớp là khoá theo lớp (khoá tự học không có lớp).
	if err := f.db.Model(&model.Course{}).Where("id = ?", course.ID).Update("delivery_mode", model.CourseDeliveryModeCohort).Error; err != nil {
		f.t.Fatalf("đặt khoá cohort: %v", err)
	}
	return c
}

// seat đưa n học viên mới vào lớp (dòng student_classes — cùng phép đếm với khoá chỗ).
func (f *csFixture) seat(class model.Class, n int) {
	f.t.Helper()
	for i := 0; i < n; i++ {
		u := f.user("seat")
		mustCreate(f.t, f.db, &model.StudentClass{StudentID: u.ID, ClassID: class.ID, Status: "active"})
	}
}

func (f *csFixture) teach(class model.Class, u model.User) {
	f.t.Helper()
	mustCreate(f.t, f.db, &model.TeacherClass{TeacherID: u.ID, ClassID: class.ID, Role: "primary"})
}

func (f *csFixture) notices(userID uuid.UUID) []model.Notification {
	f.t.Helper()
	var out []model.Notification
	if err := f.db.Where("user_id = ? AND notification_type = 'course_update'", userID).Order("created_at ASC").Find(&out).Error; err != nil {
		f.t.Fatal(err)
	}
	return out
}

func (f *csFixture) inClass(class model.Class, u model.User) bool {
	f.t.Helper()
	var n int64
	f.db.Model(&model.StudentClass{}).Where("class_id = ? AND student_id = ?", class.ID, u.ID).Count(&n)
	return n > 0
}

func (f *csFixture) enrolled(course model.Course, u model.User) bool {
	f.t.Helper()
	var n int64
	f.db.Model(&model.Enrollment{}).Where("course_id = ? AND user_id = ?", course.ID, u.ID).Count(&n)
	return n > 0
}

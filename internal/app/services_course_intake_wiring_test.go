package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/config"
	"study.com/v1/internal/database"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/service"
	"study.com/v1/internal/socket"
	"study.com/v1/internal/testutil/pgtest"
)

// Wired, not just present: InitServices phải nối chặn cohort vào giỏ hàng/đơn/ghi danh miễn phí, báo khai giảng vào ClassService,
// bộ đếm người chờ vào CourseService, và route intake-subscription phải được đăng ký. Kiểm bằng hành vi trên Services dựng THẬT.
func TestInitServices_CourseIntakeIsWired(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	repos := InitRepositories(db)
	res := &Resources{DB: db, Config: &config.Config{}}
	svcs := InitServices(res, repos, socket.NewNotifier(socket.NewHub()), nil)
	ctx := context.Background()

	mk := func(name string) model.User {
		u := model.User{Email: "wire-intake-" + name + "-" + uuid.NewString()[:8] + "@wire.test", UserName: "wire-intake-" + name + "-" + uuid.NewString()[:6], PasswordHash: "x"}
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		return u
	}
	teacher, student, admin := mk("teacher"), mk("student"), mk("admin")
	paid := model.Course{InstructorID: teacher.ID, Title: "Khoá cohort wire", Slug: "wire-intake-" + uuid.NewString()[:8], Price: decimal.NewFromInt(100000),
		Status: model.CourseStatusPublished, DeliveryMode: model.CourseDeliveryModeCohort}
	free := model.Course{InstructorID: teacher.ID, Title: "Khoá cohort miễn phí wire", Slug: "wire-intake-" + uuid.NewString()[:8], Price: decimal.Zero,
		Status: model.CourseStatusPublished, DeliveryMode: model.CourseDeliveryModeCohort}
	for _, c := range []*model.Course{&paid, &free} {
		if err := db.Create(c).Error; err != nil {
			t.Fatal(err)
		}
	}

	wantNoOpenClass := func(label string, err error) {
		t.Helper()
		var known *apperr.KnownError
		if !errors.As(err, &known) || known.Status != http.StatusConflict || known.Code != service.CourseNoOpenClassCode {
			t.Errorf("%s: err=%v, muốn 409 COURSE_NO_OPEN_CLASS (chưa nối cohort gate?)", label, err)
		}
	}
	_, err := svcs.Cart.AddToCart(ctx, student.ID, dto.AddToCartDTO{CourseID: paid.ID})
	wantNoOpenClass("giỏ hàng", err)
	_, err = svcs.Order.CreateOrder(ctx, student.ID, dto.CreateOrderRequest{Source: "buy_now", CourseIDs: []string{paid.ID.String()}, IdempotencyKey: uuid.NewString()})
	wantNoOpenClass("đơn buy_now", err)
	_, err = svcs.Enrollment.Enroll(ctx, student.ID, free.ID)
	wantNoOpenClass("ghi danh miễn phí", err)

	// Route đăng ký + đường báo khai giảng: đăng ký (service thật) -> teacher kích hoạt lớp qua ClassService -> học viên nhận thông báo
	// và GET /courses/:id (chủ khoá) thấy số người chờ giảm về 0.
	if err := svcs.CourseIntake.Subscribe(ctx, paid.ID, student.ID); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	detail, err := svcs.CourseService.GetCourseByID(ctx, paid.ID, teacher.ID, false)
	if err != nil || detail.IntakeSubscriberCount == nil || *detail.IntakeSubscriberCount != 1 {
		t.Fatalf("CourseService chưa nối bộ đếm người chờ: %+v, %v", detail, err)
	}
	created, err := svcs.Class.CreateClass(ctx, admin.ID, true, dto.CreateClassDTO{Name: "Lớp wire", CourseID: &paid.ID})
	if err != nil {
		t.Fatal(err)
	}
	active := "active"
	if _, err := svcs.Class.UpdateClass(ctx, created.ID, admin.ID, true, dto.UpdateClassDTO{Status: &active}); err != nil {
		t.Fatal(err)
	}
	var notices int64
	db.Model(&model.Notification{}).Where("user_id = ? AND notification_type = 'course_update' AND title = ?", student.ID, "Khoá Khoá cohort wire đã mở lớp").Count(&notices)
	if notices != 1 {
		t.Errorf("kích hoạt lớp: %d thông báo khai giảng, muốn 1 (ClassService/CourseIntake chưa nối notifier?)", notices)
	}
	if detail, err = svcs.CourseService.GetCourseByID(ctx, paid.ID, teacher.ID, false); err != nil || *detail.IntakeSubscriberCount != 0 {
		t.Errorf("sau khi báo, số người chờ phải về 0: %+v, %v", detail, err)
	}

	fiberApp := fiber.New()
	registerCourseIntakeRoutes(fiberApp, res, svcs)
	resp, err := fiberApp.Test(httptest.NewRequest(http.MethodGet, "/api/courses/"+paid.ID.String()+"/intake-subscription", nil), -1)
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET intake-subscription không token: %v %v, muốn 401 (route chưa được đăng ký sẽ là 404)", resp, err)
	}
}

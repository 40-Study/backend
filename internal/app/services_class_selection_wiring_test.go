package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/config"
	"study.com/v1/internal/database"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/socket"
	"study.com/v1/internal/testutil/pgtest"
)

// Wired, not just present: InitServices/InitHandlers PHẢI nối luồng chọn lớp vào giỏ hàng, đơn hàng, thanh toán và handler ghi
// danh miễn phí. Kiểm trên Services/Handlers dựng THẬT: giỏ + đơn 0đ bằng hành vi (lớp được lưu, học viên vào lớp và nhận thông
// báo), còn PaymentService/EnrollmentHandler (không có đường công khai gọi được mà không cần ngân hàng/HTTP) bằng reflect field
// private: field nil nghĩa là xếp lớp sau thanh toán/ghi danh miễn phí tắt lặng lẽ.
func TestInitServices_ClassSelectionIsWired(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	repos := InitRepositories(db)
	res := &Resources{DB: db, Config: &config.Config{}}
	svcs := InitServices(res, repos, socket.NewNotifier(socket.NewHub()), nil)
	handlers := InitHandlers(svcs, repos, nil, &config.Config{}, nil)
	ctx := context.Background()

	for name, v := range map[string]any{"PaymentService.classSelection": svcs.Payment, "OrderService.classSelection": svcs.Order} {
		if reflect.ValueOf(v).Elem().FieldByName("classSelection").IsNil() {
			t.Errorf("%s chưa được nối (nil)", name)
		}
	}
	if reflect.ValueOf(handlers.Enrollment).Elem().FieldByName("classSelection").IsNil() {
		t.Error("EnrollmentHandler.classSelection chưa được nối (nil): POST /courses/:id/enroll bỏ qua class_id")
	}

	mk := func(name string) model.User {
		u := model.User{Email: "wire-cs2-" + name + "-" + uuid.NewString()[:8] + "@wire.test", UserName: "wire-cs2-" + name + "-" + uuid.NewString()[:6], PasswordHash: "x"}
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		return u
	}
	teacher, student := mk("teacher"), mk("student")
	course := model.Course{InstructorID: teacher.ID, Title: "Khoá wire 2", Slug: "wire-cs2-" + uuid.NewString()[:8], Price: decimal.Zero, Status: model.CourseStatusPublished,
		DeliveryMode: model.CourseDeliveryModeCohort}
	if err := db.Create(&course).Error; err != nil {
		t.Fatal(err)
	}
	class := model.Class{Name: "Lớp wire 2", CourseID: &course.ID, Status: "active"}
	if err := db.Create(&class).Error; err != nil {
		t.Fatal(err)
	}

	// Route công khai: mount bằng registerOpenClassesRoutes thật (đúng đường app.go gọi), khách không token vẫn nhận 200.
	fiberApp := fiber.New()
	registerOpenClassesRoutes(fiberApp, res, svcs)
	resp, err := fiberApp.Test(httptest.NewRequest(http.MethodGet, "/api/courses/"+course.ID.String()+"/open-classes", nil), -1)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET open-classes cho khách: %v %v, muốn 200 (route chưa được đăng ký?)", resp, err)
	}

	added, err := svcs.Cart.AddToCart(ctx, student.ID, dto.AddToCartDTO{CourseID: course.ID, ClassID: &class.ID})
	if err != nil || added.ClassID == nil || *added.ClassID != class.ID {
		t.Fatalf("giỏ hàng chưa nối chọn lớp: %+v, %v", added, err)
	}
	order, err := svcs.Order.CreateOrder(ctx, student.ID, dto.CreateOrderRequest{Source: "cart", IdempotencyKey: uuid.NewString()})
	if err != nil || len(order.Items) != 1 || order.Items[0].ClassID == nil {
		t.Fatalf("đơn hàng chưa lấy lớp từ giỏ: %+v, %v", order, err)
	}
	var inClass, notices int64
	db.Model(&model.StudentClass{}).Where("class_id = ? AND student_id = ?", class.ID, student.ID).Count(&inClass)
	db.Model(&model.Notification{}).Where("user_id = ? AND notification_type = 'course_update'", student.ID).Count(&notices)
	if inClass != 1 || notices != 1 {
		t.Errorf("đơn 0đ: inClass=%d notices=%d, muốn 1/1 (OrderService/notifier chưa nối?)", inClass, notices)
	}
}

package service

// Bug 04/12/2026: học viên tự tạo đơn (buy_now, giỏ hàng, "Tạo đơn mới" từ đơn hết hạn) cho khoá ĐÃ học vẫn được, trả
// tiền xong fulfillment bỏ qua khoá đó mà đơn vẫn completed. Trước đây chỉ nhánh phụ huynh mua cho con chặn. Giờ MỌI đơn
// trả 409 ERR_ALREADY_ENROLLED (errors.Is ErrAlreadyEnrolled), kiểm cả trước lẫn TRONG transaction sau khoá advisory.

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func wantAlreadyEnrolled(t *testing.T, err error) {
	t.Helper()
	wantKnown(t, err, 409, ChildAlreadyEnrolledCode)
	if !errors.Is(err, ErrAlreadyEnrolled) {
		t.Errorf("lỗi đã học = %v, muốn errors.Is ErrAlreadyEnrolled", err)
	}
	if !strings.Contains(err.Error(), "Bạn đã học") {
		t.Errorf("học viên tự mua phải thấy câu \"Bạn đã học...\", nhận %q", err.Error())
	}
}

func TestCreateOrder_HocVienDaHocKhoaBiChan409_Postgres(t *testing.T) {
	f := newCSFixture(t)
	teacher, student := f.user("teacher"), f.user("student")
	owned := f.course(teacher, "Khoá đã học", 300000)
	mustCreate(t, f.db, &model.Enrollment{UserID: student.ID, CourseID: owned.ID})

	_, err := f.buyNowWith(student, owned.ID)
	wantAlreadyEnrolled(t, err)
	if n := f.orderCount(student); n != 0 {
		t.Fatalf("đã tạo %d đơn cho khoá đã học, muốn 0", n)
	}

	// Mua kèm khoá chưa học cũng chặn cả đơn (không âm thầm tính tiền khoá đã học).
	other := f.course(teacher, "Khoá mới", 200000)
	_, err = f.orders.CreateOrder(context.Background(), student.ID, dto.CreateOrderRequest{
		Source: "buy_now", CourseIDs: []string{other.ID.String(), owned.ID.String()}, IdempotencyKey: uuid.NewString(),
	})
	wantAlreadyEnrolled(t, err)

	// Ghi danh đã hết hạn thì mua lại được (gia hạn).
	expired := f.course(teacher, "Khoá hết hạn", 150000)
	past := time.Now().Add(-time.Hour)
	mustCreate(t, f.db, &model.Enrollment{UserID: student.ID, CourseID: expired.ID, ExpiresAt: &past})
	if _, err := f.buyNowWith(student, expired.ID); err != nil {
		t.Fatalf("ghi danh hết hạn phải mua lại được: %v", err)
	}
}

func TestCreateOrder_GioHangCoKhoaDaHocBiChan409_Postgres(t *testing.T) {
	f := newCSFixture(t)
	teacher, student := f.user("teacher"), f.user("student")
	course := f.course(teacher, "Khoá trong giỏ", 300000)
	// Khoá vào giỏ TRƯỚC khi ghi danh (thêm giỏ sau khi học thì giỏ đã chặn).
	mustCreate(t, f.db, &model.CartItem{UserID: student.ID, CourseID: course.ID})
	mustCreate(t, f.db, &model.Enrollment{UserID: student.ID, CourseID: course.ID})

	_, err := f.orders.CreateOrder(context.Background(), student.ID, dto.CreateOrderRequest{Source: "cart", IdempotencyKey: uuid.NewString()})
	wantAlreadyEnrolled(t, err)
	if n := f.orderCount(student); n != 0 {
		t.Fatalf("đã tạo %d đơn, muốn 0", n)
	}
}

// "Tạo đơn mới": đơn cũ còn mở (hoặc hết hạn) rồi học viên được ghi danh bằng đường khác (admin, phụ huynh trả đơn
// khác...). Đặt lại không được trả lại đơn cũ để trả tiền lần nữa cho khoá đã học.
func TestCreateOrder_DonMoCuKhongDuocTraLaiKhiDaHoc_Postgres(t *testing.T) {
	f := newCSFixture(t)
	teacher, student := f.user("teacher"), f.user("student")
	course := f.course(teacher, "Khoá đặt lại", 300000)
	if _, err := f.buyNowWith(student, course.ID); err != nil {
		t.Fatal(err)
	}
	mustCreate(t, f.db, &model.Enrollment{UserID: student.ID, CourseID: course.ID})

	_, err := f.buyNowWith(student, course.ID)
	wantAlreadyEnrolled(t, err)
	if n := f.orderCount(student); n != 1 {
		t.Fatalf("có %d đơn, muốn giữ nguyên 1 đơn cũ", n)
	}
}

// Kiểm lại TRONG transaction sau khoá advisory: request đã qua bước kiểm sớm, đứng chờ khoá create_order của học viên;
// trong lúc đó học viên được ghi danh. Khi có khoá, request phải thấy ghi danh mới và trả 409, không tạo đơn.
func TestCreateOrder_GhiDanhXayRaKhiChoKhoaVanBiChan_Postgres(t *testing.T) {
	f := newCSFixture(t)
	teacher, student := f.user("teacher"), f.user("student")
	course := f.course(teacher, "Khoá đua", 300000)
	lockKey := "create_order:" + student.ID.String()

	holder := f.db.Begin()
	if holder.Error != nil {
		t.Fatal(holder.Error)
	}
	defer holder.Rollback()
	if err := holder.Exec("SELECT pg_advisory_xact_lock(hashtext(?))", lockKey).Error; err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := f.buyNowWith(student, course.ID)
		done <- err
	}()

	// Chờ tới khi request đứng chờ đúng khoá advisory này (đã qua bước kiểm sớm ngoài transaction).
	deadline := time.Now().Add(15 * time.Second)
	for {
		var waiting int64
		if err := f.db.Raw(`SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted
			AND objid = (hashtext(?)::bigint & 4294967295)::oid`, lockKey).Scan(&waiting).Error; err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("request kết thúc trước khi chờ khoá: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("request không tới bước chờ khoá advisory")
		}
		time.Sleep(20 * time.Millisecond)
	}

	mustCreate(t, f.db, &model.Enrollment{UserID: student.ID, CourseID: course.ID})
	if err := holder.Rollback().Error; err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-done:
		wantAlreadyEnrolled(t, err)
	case <-time.After(15 * time.Second):
		t.Fatal("request không kết thúc sau khi nhả khoá")
	}
	if n := f.orderCount(student); n != 0 {
		t.Fatalf("đã tạo %d đơn cho khoá vừa được ghi danh, muốn 0", n)
	}
}

// Review 04/12/2026: tạo đơn cho phép mua lại khoá có ghi danh đã hết hạn, nhưng fulfillment từng "continue" với mọi
// ghi danh chưa xoá nên đơn completed, tiền đã trả mà ghi danh vẫn hết hạn. Thanh toán xong phải gia hạn (bỏ expires_at),
// giữ tiến độ cũ và không tăng total_students lần 2.
func TestFulfillment_GhiDanhHetHanDuocGiaHanSauKhiTraTien_Postgres(t *testing.T) {
	f := newOrderFixture(t)
	student := f.user()
	course := f.courseWithLessons(decimal.NewFromInt(150000), 2)
	past := time.Now().Add(-time.Hour)
	progress := decimal.NewFromInt(40)
	enr := model.Enrollment{UserID: student, CourseID: course, ExpiresAt: &past, ProgressPercent: progress}
	if err := f.db.Create(&enr).Error; err != nil {
		t.Fatal(err)
	}
	var before model.Course
	if err := f.db.Select("total_students").First(&before, "id = ?", course).Error; err != nil {
		t.Fatal(err)
	}

	f.fulfill(student, course)

	var got model.Enrollment
	if err := f.db.First(&got, "id = ?", enr.ID).Error; err != nil {
		t.Fatalf("đọc ghi danh: %v", err)
	}
	if got.ExpiresAt != nil {
		t.Fatalf("ghi danh vẫn hết hạn sau khi trả tiền: expires_at=%v", got.ExpiresAt)
	}
	if !got.ProgressPercent.Equal(progress) {
		t.Fatalf("tiến độ bị đổi: %v, muốn %v", got.ProgressPercent, progress)
	}
	var after model.Course
	if err := f.db.Select("total_students").First(&after, "id = ?", course).Error; err != nil {
		t.Fatal(err)
	}
	if after.TotalStudents != before.TotalStudents {
		t.Fatalf("total_students %d -> %d, gia hạn không được tính học viên mới", before.TotalStudents, after.TotalStudents)
	}
	var n int64
	f.db.Model(&model.Enrollment{}).Where("user_id = ? AND course_id = ?", student, course).Count(&n)
	if n != 1 {
		t.Fatalf("có %d ghi danh, muốn 1", n)
	}
}

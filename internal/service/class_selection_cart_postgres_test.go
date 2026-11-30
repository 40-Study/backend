package service

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// wantKnown: err phải là apperr.KnownError với đúng status + mã ổn định (web đọc theo mã, không theo câu chữ).
func assertClassErr(t *testing.T, err error, status int, code, label string) *apperr.KnownError {
	t.Helper()
	var known *apperr.KnownError
	if !errors.As(err, &known) || known.Status != status || known.Code != code {
		t.Fatalf("%s: err=%v, muốn %d %s", label, err, status, code)
	}
	return known
}

func TestClassPick_ValidationCodes_Postgres(t *testing.T) {
	f := newCSFixture(t)
	ctx := context.Background()
	teacher := f.user("teacher")
	course, other := f.course(teacher, "Khoá A", 499000), f.course(teacher, "Khoá B", 499000)
	ok := f.class(course, "mở")
	full := f.class(course, "đầy", withMax(1))
	f.seat(full, 1)
	cases := []struct {
		label  string
		class  model.Class
		course model.Course
		status int
		code   string
	}{
		{"lớp của khoá khác", f.class(other, "khoá khác"), course, http.StatusBadRequest, ClassNotOpenCode},
		{"lớp nháp", f.class(course, "nháp", withStatus("draft")), course, http.StatusBadRequest, ClassNotOpenCode},
		{"lớp lưu trữ", f.class(course, "lưu trữ", withStatus("archived")), course, http.StatusBadRequest, ClassNotOpenCode},
		{"lớp đã kết thúc", f.class(course, "đã qua", endsOn(-1)), course, http.StatusBadRequest, ClassNotOpenCode},
		{"lớp đầy", full, course, http.StatusConflict, ClassFullCode},
	}
	for _, c := range cases {
		_, err := f.sel.ResolveClassPick(ctx, c.course.ID, c.class.ID)
		known := assertClassErr(t, err, c.status, c.code, c.label)
		if known.Fields["course_id"] != c.course.ID || known.Fields["class_id"] != c.class.ID {
			t.Errorf("%s: fields = %v, muốn course_id/class_id để web chỉ đúng mục", c.label, known.Fields)
		}
	}
	if _, err := f.sel.ResolveClassPick(ctx, course.ID, uuid.New()); err == nil {
		t.Error("lớp không tồn tại phải bị từ chối")
	}
	if got, err := f.sel.ResolveClassPick(ctx, course.ID, ok.ID); err != nil || got.ID != ok.ID {
		t.Errorf("lớp hợp lệ: %v, %v", got, err)
	}
}

func TestCart_ClassPick_Postgres(t *testing.T) {
	f := newCSFixture(t)
	ctx := context.Background()
	teacher, student := f.user("teacher"), f.user("student")
	course := f.course(teacher, "Khoá giỏ", 499000)
	c1, c2 := f.class(course, "Lớp 1"), f.class(course, "Lớp 2")
	full := f.class(course, "Đầy", withMax(1))
	f.seat(full, 1)

	// Lớp đầy / sai bị từ chối và KHÔNG tạo mục giỏ.
	_, err := f.cart.AddToCart(ctx, student.ID, dto.AddToCartDTO{CourseID: course.ID, ClassID: &full.ID})
	assertClassErr(t, err, http.StatusConflict, ClassFullCode, "thêm giỏ với lớp đầy")
	if in, _ := f.cart.CheckCourseInCart(ctx, student.ID, course.ID); in {
		t.Fatal("lớp bị từ chối nhưng khoá vẫn vào giỏ")
	}

	added, err := f.cart.AddToCart(ctx, student.ID, dto.AddToCartDTO{CourseID: course.ID, ClassID: &c1.ID})
	if err != nil || added.ClassID == nil || *added.ClassID != c1.ID || added.ClassName == nil || *added.ClassName != "Lớp 1" {
		t.Fatalf("AddToCart: %+v, %v", added, err)
	}
	cart, err := f.cart.GetCart(ctx, student.ID)
	if err != nil || len(cart.Items) != 1 || cart.Items[0].ClassName == nil || *cart.Items[0].ClassName != "Lớp 1" {
		t.Fatalf("GetCart phải trả class_name: %+v, %v", cart, err)
	}

	changed, err := f.cart.SetCartClass(ctx, student.ID, course.ID, &c2.ID)
	if err != nil || changed.ClassID == nil || *changed.ClassID != c2.ID || *changed.ClassName != "Lớp 2" {
		t.Fatalf("đổi lớp: %+v, %v", changed, err)
	}
	_, err = f.cart.SetCartClass(ctx, student.ID, course.ID, &full.ID)
	assertClassErr(t, err, http.StatusConflict, ClassFullCode, "đổi sang lớp đầy")
	if cart, _ = f.cart.GetCart(ctx, student.ID); *cart.Items[0].ClassID != c2.ID {
		t.Error("đổi sang lớp đầy bị từ chối nhưng lựa chọn cũ vẫn phải còn")
	}

	cleared, err := f.cart.SetCartClass(ctx, student.ID, course.ID, nil)
	if err != nil || cleared.ClassID != nil || cleared.ClassName != nil {
		t.Fatalf("bỏ chọn lớp: %+v, %v", cleared, err)
	}
	_, err = f.cart.SetCartClass(ctx, student.ID, f.course(teacher, "Không trong giỏ", 1000).ID, &c1.ID)
	assertClassErr(t, err, http.StatusNotFound, apperr.NotFoundCode, "mục không có trong giỏ")
}

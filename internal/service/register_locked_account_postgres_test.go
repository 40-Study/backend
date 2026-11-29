package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"study.com/v1/internal/constants"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// HIGH-1 (review 261129, Postgres thật): tài khoản bị admin khoá (is_active=false + locked_*, KHÔNG có self_deleted_at)
// không được "đăng ký lại" để tự mở khoá. Bỏ kiểm isSelfDeactivated ở RequestRegister -> test ĐỎ (OTP được gửi).
func TestRequestRegister_TaiKhoanBiKhoa_BiTuChoi(t *testing.T) {
	e := newQA8Env(t)
	email := "locked-" + qa8Uniq() + "@demo.com"
	u := e.legacyUser(t, email, "locked-"+qa8Uniq(), false)
	now := time.Now()
	reason := "spam"
	if err := e.db.Model(&model.User{}).Where("id = ?", u.ID).
		Updates(map[string]any{"locked_at": now, "locked_reason": reason}).Error; err != nil {
		t.Fatal(err)
	}

	err := e.svc.RequestRegister(context.Background(), qa8RegisterReq(email, "newname-"+qa8Uniq()))
	if err == nil || !strings.Contains(err.Error(), "email already registered") {
		t.Fatalf("err=%v, muon \"email already registered\"", err)
	}
	if len(e.mr.Keys()) != 0 {
		t.Fatalf("khong duoc luu dang ky cho OTP cho tai khoan bi khoa: %v", e.mr.Keys())
	}
}

// Tài khoản tự xoá vẫn tái kích hoạt được (luồng cũ giữ nguyên).
func TestRequestRegister_TaiKhoanTuXoa_VanTaiKichHoat(t *testing.T) {
	e := newQA8Env(t)
	ctx := context.Background()
	email := "selfdel-" + qa8Uniq() + "@demo.com"
	u := e.legacyUser(t, email, "selfdel-"+qa8Uniq(), false)
	if err := e.db.Model(&model.User{}).Where("id = ?", u.ID).Update("self_deleted_at", time.Now()).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RequestRegister(ctx, qa8RegisterReq(email, "selfdel2-"+qa8Uniq())); err != nil {
		t.Fatalf("tai khoan tu xoa phai tai kich hoat duoc: %v", err)
	}
	res, err := e.svc.Register(ctx, dto.VerifyOtpRequestDto{Email: email, OTP: e.nextOTP(t)})
	if err != nil || res == nil {
		t.Fatalf("xac thuc OTP tai kich hoat: res=%v err=%v", res, err)
	}
	var got model.User
	if err := e.db.First(&got, "id = ?", u.ID).Error; err != nil {
		t.Fatal(err)
	}
	if !got.IsActive || got.SelfDeletedAt != nil {
		t.Errorf("sau tai kich hoat: is_active=%v self_deleted_at=%v", got.IsActive, got.SelfDeletedAt)
	}
}

// Đăng ký chờ tái kích hoạt đã nằm trong Redis rồi admin khoá tài khoản (hoặc đăng ký chờ tạo trước bản vá): bước
// xác thực OTP phải kiểm lại và từ chối. Bỏ kiểm ở Register -> tài khoản bị khoá hoạt động lại, test ĐỎ.
func TestRegister_DangKyChoTaiKichHoat_TaiKhoanBiKhoaSauDo_BiTuChoi(t *testing.T) {
	e := newQA8Env(t)
	ctx := context.Background()
	email := "lockedlater-" + qa8Uniq() + "@demo.com"
	u := e.legacyUser(t, email, "ll-"+qa8Uniq(), false)
	if err := e.db.Model(&model.User{}).Where("id = ?", u.ID).Update("self_deleted_at", time.Now()).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RequestRegister(ctx, qa8RegisterReq(email, "ll2-"+qa8Uniq())); err != nil {
		t.Fatal(err)
	}
	otp := e.nextOTP(t)
	// Admin khoá: LockOrUnlockUser xoá dấu tự xoá và ghi locked_*.
	if err := e.db.Model(&model.User{}).Where("id = ?", u.ID).
		Updates(map[string]any{"self_deleted_at": nil, "locked_at": time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	// Kiểm đăng ký chờ đúng là tái kích hoạt (để test không xanh vì lý do khác).
	raw, err := e.rdb.Get(ctx, constants.KeyRegisterOTP(email)).Result()
	if err != nil {
		t.Fatal(err)
	}
	var pending PendingRegistration
	if err := json.Unmarshal([]byte(raw), &pending); err != nil || !pending.IsReactivation {
		t.Fatalf("dang ky cho khong phai tai kich hoat: %+v err=%v", pending, err)
	}

	if _, err := e.svc.Register(ctx, dto.VerifyOtpRequestDto{Email: email, OTP: otp}); err == nil {
		t.Fatal("tai khoan bi khoa duoc kich hoat lai qua OTP")
	}
	var got model.User
	if err := e.db.First(&got, "id = ?", u.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.IsActive {
		t.Error("tai khoan bi khoa da hoat dong lai")
	}
}

package service

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

type fakeDeviceTokenRepo struct {
	upserts []string
	deletes []string
}

func (f *fakeDeviceTokenRepo) Upsert(_ uuid.UUID, token, platform string) error {
	f.upserts = append(f.upserts, token+"|"+platform)
	return nil
}
func (f *fakeDeviceTokenRepo) DeleteForUser(_ uuid.UUID, token string) error {
	f.deletes = append(f.deletes, token)
	return nil
}
func (f *fakeDeviceTokenRepo) DeleteTokens([]string) error { return nil }
func (f *fakeDeviceTokenRepo) TokensByUserIDs([]uuid.UUID) (map[uuid.UUID][]string, error) {
	return nil, nil
}

func TestDeviceTokenServiceRegisterValidates(t *testing.T) {
	repo := &fakeDeviceTokenRepo{}
	svc := NewDeviceTokenService(repo)
	user := uuid.New()

	cases := []struct {
		token, platform string
		want            error
	}{
		{"", "android", ErrDeviceTokenRequired},
		{"   ", "ios", ErrDeviceTokenRequired},
		{strings.Repeat("x", maxDeviceTokenLength+1), "android", ErrDeviceTokenTooLong},
		{"tok", "windows", ErrDevicePlatformInvalid},
		{"tok", "", ErrDevicePlatformInvalid},
	}
	for _, c := range cases {
		if err := svc.Register(user, c.token, c.platform); !errors.Is(err, c.want) {
			t.Errorf("Register(%q,%q) = %v, muốn %v", c.token[:min(len(c.token), 8)], c.platform, err, c.want)
		}
	}
	if len(repo.upserts) != 0 {
		t.Fatalf("dữ liệu sai không được ghi: %v", repo.upserts)
	}

	if err := svc.Register(user, "  tok-1 ", " Android "); err != nil {
		t.Fatalf("token hợp lệ bị từ chối: %v", err)
	}
	if len(repo.upserts) != 1 || repo.upserts[0] != "tok-1|android" {
		t.Fatalf("phải cắt khoảng trắng, chuẩn hoá nền tảng: %v", repo.upserts)
	}
}

func TestDeviceTokenServiceUnregister(t *testing.T) {
	repo := &fakeDeviceTokenRepo{}
	svc := NewDeviceTokenService(repo)
	if err := svc.Unregister(uuid.New(), ""); !errors.Is(err, ErrDeviceTokenRequired) {
		t.Fatalf("thiếu token phải báo lỗi, có %v", err)
	}
	if err := svc.Unregister(uuid.New(), "tok"); err != nil || len(repo.deletes) != 1 {
		t.Fatalf("huỷ token lỗi: %v %v", err, repo.deletes)
	}
}

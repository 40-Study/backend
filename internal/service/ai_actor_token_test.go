package service

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestAIActorToken_RoundTripAndRejections(t *testing.T) {
	const secret = "test-shared-secret"
	now := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	user := uuid.New()

	token := MintAIActorToken(secret, user, "PARENT", "run-1", 120*time.Second, now)
	if parts := strings.Split(token, "."); len(parts) != 3 || parts[0] != "v1" {
		t.Fatalf("token phải có dạng v1.<payload>.<chữ ký>, nhận %d phần", len(parts))
	}
	actor, err := VerifyAIActorToken(secret, token, now.Add(time.Minute))
	if err != nil || actor.UserID != user || actor.Role != "PARENT" || actor.RunID != "run-1" {
		t.Fatalf("token hợp lệ phải trả đúng actor, nhận %+v err=%v", actor, err)
	}
	// Hết hạn = timeout của run + 60 s.
	if _, err := VerifyAIActorToken(secret, token, now.Add(179*time.Second)); err != nil {
		t.Fatalf("token còn hạn ở giây 179: %v", err)
	}
	if _, err := VerifyAIActorToken(secret, token, now.Add(180*time.Second)); err != ErrAIActorToken {
		t.Fatalf("token hết hạn phải bị từ chối, nhận %v", err)
	}

	parts := strings.Split(token, ".")
	// Đổi vai trò trong payload mà giữ chữ ký cũ: chữ ký không còn khớp.
	forged := MintAIActorToken("other-secret", user, "ADMIN", "run-1", 120*time.Second, now)
	tampered := parts[0] + "." + strings.Split(forged, ".")[1] + "." + parts[2]
	for name, bad := range map[string]string{
		"payload bị sửa": tampered, "ký bằng bí mật khác": forged, "thiếu chữ ký": parts[0] + "." + parts[1],
		"sai phiên bản": "v2." + parts[1] + "." + parts[2], "rỗng": "", "chữ ký bị cắt": token[:len(token)-2],
	} {
		if _, err := VerifyAIActorToken(secret, bad, now); err != ErrAIActorToken {
			t.Errorf("%s: phải bị từ chối, nhận %v", name, err)
		}
	}
	if _, err := VerifyAIActorToken("", token, now); err != ErrAIActorToken {
		t.Errorf("bí mật trống phải từ chối mọi token")
	}
	for _, role := range []string{"SYSTEM", "SYSTEM_ADMIN", "", "student"} {
		if got := MintAIActorToken(secret, user, role, "r", time.Minute, now); got != "" {
			t.Errorf("không được cấp token cho vai %q", role)
		}
	}
	if MintAIActorToken("", user, "STUDENT", "r", time.Minute, now) != "" || MintAIActorToken(secret, uuid.Nil, "STUDENT", "r", time.Minute, now) != "" {
		t.Errorf("thiếu bí mật hoặc thiếu người dùng thì không cấp token")
	}
}

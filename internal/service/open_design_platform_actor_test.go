package service

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

// Studio mang đúng vai của người chạy: giáo viên -> TEACHER, quản trị hệ thống -> ADMIN. Công cụ quản lý lớp chỉ dành cho
// TEACHER nên cổng từ chối token ADMIN của Studio, không công cụ nào đọc dữ liệu thay quản trị viên.
func TestStudioPlatformActor_RoleFollowsCaller(t *testing.T) {
	now := time.Now()
	user := uuid.New()
	for _, c := range []struct {
		admin bool
		role  string
	}{{false, "TEACHER"}, {true, "ADMIN"}} {
		got, err := VerifyAIActorToken("secret", studioPlatformActor("secret", user, c.admin, "run-1", now), now)
		if err != nil || got.Role != c.role || got.UserID != user || got.RunID != "run-1" {
			t.Fatalf("admin=%v: nhận %+v, %v; mong %s", c.admin, got, err, c.role)
		}
	}
	if studioPlatformActor("", user, true, "run-1", now) != "" {
		t.Fatal("không có bí mật dùng chung thì không cấp token")
	}
}

func TestAIPlatformTools_TeacherToolsRefuseAdminActor(t *testing.T) {
	s := NewAIPlatformToolService(AIPlatformToolDeps{})
	admin := AIActor{UserID: uuid.New(), Role: "ADMIN"}
	for name, spec := range aiPlatformTools {
		if len(spec.roles) != 1 || spec.roles[0] != "TEACHER" {
			continue
		}
		if res := s.Call(context.Background(), admin, name, nil); res.OK || res.Error == nil || res.Error.Code != AIToolPermissionDenied {
			t.Errorf("%s: ADMIN phải bị từ chối, nhận %+v", name, res)
		}
	}
}

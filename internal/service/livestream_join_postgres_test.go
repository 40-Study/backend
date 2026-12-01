package service

// Vào phòng live (Postgres thật): buổi đã kết thúc/huỷ không cấp token; lỗi vào phòng có status và code ổn định thay
// vì 500; tên trong token lấy từ hồ sơ chứ không từ body; LiveKit không gọi được khi bắt đầu buổi trả lỗi riêng và
// không đổi trạng thái buổi.

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func wantJoinConflict(t *testing.T, err error, code string) {
	t.Helper()
	var known *apperr.KnownError
	if !errors.As(err, &known) {
		t.Fatalf("err = %v, muốn KnownError %s", err, code)
	}
	if known.Status != http.StatusConflict || known.Code != code {
		t.Fatalf("status/code = %d/%s, muốn 409/%s", known.Status, known.Code, code)
	}
}

func TestLivestreamJoin_EndedOrCancelledSessionIssuesNoToken(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	cases := []struct {
		status model.LivestreamSessionStatus
		code   string
	}{
		{model.LivestreamStatusEnded, JoinCodeSessionEnded},
		{model.LivestreamStatusCancelled, JoinCodeSessionCancelled},
	}
	for _, c := range cases {
		// Giờ hẹn đã qua: trước đây nhánh "vào sớm" luôn đúng nên vẫn cấp token.
		s := f.session(c.status, -2*time.Hour, 100, false)
		for _, who := range []uuid.UUID{f.student, f.host} {
			res, err := f.svc.Join(ctx, s.ID, who, false, dto.JoinLivestreamDTO{})
			if res != nil {
				t.Fatalf("%s: vẫn trả participant/token: %+v", c.status, res)
			}
			wantJoinConflict(t, err, c.code)
		}
	}
	if n := f.lk.tokenCount(); n != 0 {
		t.Fatalf("đã cấp %d token LiveKit cho buổi không còn diễn ra", n)
	}
}

func TestLivestreamJoin_FailuresHaveStableStatusAndCode(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()

	if _, err := f.svc.Join(ctx, uuid.New(), f.student, false, dto.JoinLivestreamDTO{}); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("buổi không tồn tại: err = %v, muốn ErrSessionNotFound (404)", err)
	}

	future := f.session(model.LivestreamStatusScheduled, 3*time.Hour, 100, false)
	_, err := f.svc.Join(ctx, future.ID, f.student, false, dto.JoinLivestreamDTO{})
	wantJoinConflict(t, err, JoinCodeSessionNotLive)

	// Trong khung vào sớm (10 phút trước giờ hẹn) vẫn vào được như cũ.
	soon := f.session(model.LivestreamStatusScheduled, 5*time.Minute, 100, false)
	if _, err := f.svc.Join(ctx, soon.ID, f.student, false, dto.JoinLivestreamDTO{}); err != nil {
		t.Fatalf("vào sớm trong khung cho phép: %v", err)
	}

	full := f.session(model.LivestreamStatusLive, -time.Minute, 1, false)
	if _, err := f.svc.Join(ctx, full.ID, f.host, false, dto.JoinLivestreamDTO{}); err != nil {
		t.Fatalf("host vào phòng: %v", err)
	}
	_, err = f.svc.Join(ctx, full.ID, f.student, false, dto.JoinLivestreamDTO{})
	wantJoinConflict(t, err, JoinCodeSessionFull)
	var known *apperr.KnownError
	if errors.As(err, &known) && known.Fields["error"] != "session is full" {
		t.Errorf("phải giữ chuỗi lỗi cũ trong trường error, có %v", known.Fields)
	}
}

func TestLivestreamJoin_DisplayNameComesFromProfileNotBody(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	s := f.session(model.LivestreamStatusLive, -time.Minute, 100, false)

	// Lần vào đầu và lần vào lại (nhánh participant đã có) đều phải dùng tên hồ sơ.
	for i := 0; i < 2; i++ {
		res, err := f.svc.Join(ctx, s.ID, f.student, false, dto.JoinLivestreamDTO{Name: f.hostFN})
		if err != nil {
			t.Fatalf("lần %d: %v", i+1, err)
		}
		if res.UserName != f.studentFullName {
			t.Errorf("lần %d: user_name = %q, muốn %q", i+1, res.UserName, f.studentFullName)
		}
		tok := f.lk.tokens[len(f.lk.tokens)-1]
		if tok.Name != f.studentFullName || tok.Identity != f.student.String() {
			t.Errorf("lần %d: token name/identity = %q/%s, muốn %q/%s", i+1, tok.Name, tok.Identity, f.studentFullName, f.student)
		}
	}

	list, _, err := f.svc.GetParticipants(ctx, f.host, false, s.ID, 1, 50)
	if err != nil || len(list) != 1 {
		t.Fatalf("roster: %v, %d người", err, len(list))
	}
	if list[0].UserName != f.studentFullName {
		t.Errorf("roster user_name = %q, muốn %q", list[0].UserName, f.studentFullName)
	}
}

func TestLivestreamStart_LivekitUnreachableKeepsSessionScheduled(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	f.lk.createRoomErr = errors.New(`twirp error internal: failed to do request: dial tcp: lookup host.docker.internal: no such host`)
	s := f.session(model.LivestreamStatusScheduled, time.Minute, 100, false)

	_, err := f.svc.Start(ctx, f.host, false, s.ID)
	if !errors.Is(err, ErrLivekitUnavailable) {
		t.Fatalf("err = %v, muốn ErrLivekitUnavailable", err)
	}
	var got model.LivestreamSession
	if err := f.db.First(&got, "id = ?", s.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.Status != model.LivestreamStatusScheduled || got.StartedAt != nil {
		t.Fatalf("trạng thái sau khi start lỗi = %s (started_at %v), muốn scheduled", got.Status, got.StartedAt)
	}

	// Thiếu cấu hình vẫn là lỗi riêng của nó.
	f.lk.createRoomErr = ErrLivekitNotConfigured
	if _, err := f.svc.Start(ctx, f.host, false, s.ID); !errors.Is(err, ErrLivekitNotConfigured) || errors.Is(err, ErrLivekitUnavailable) {
		t.Fatalf("thiếu cấu hình: err = %v", err)
	}
}

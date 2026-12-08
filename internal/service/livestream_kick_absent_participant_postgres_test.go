package service

// Mời ra một người đã rời phòng video: LiveKit trả not_found cho RemoveParticipant. Dấu kick đã ghi nên đây là thành
// công (không phải 502), và người đó không vào lại được. Lỗi LiveKit khác vẫn báo như cũ.

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func TestKickParticipant_LivekitNotFoundCountsAsSuccess(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	s := f.session(model.LivestreamStatusLive, -time.Minute, 100, false)
	if _, err := f.svc.Join(ctx, s.ID, f.student, false, dto.JoinLivestreamDTO{}); err != nil {
		t.Fatal(err)
	}

	f.svc.livekitSvc = realLivekitAt(t, twirpStatus(t, http.StatusNotFound, "not_found").Listener.Addr().String())
	if err := f.svc.KickParticipant(ctx, f.host, false, s.ID, f.student); err != nil {
		t.Fatalf("kick người không còn trong phòng video: err=%v, muốn nil", err)
	}
	row := onlyParticipantRow(t, f, s.ID, f.student)
	if !row.IsKicked || row.IsActive || row.KickedAt == nil {
		t.Fatalf("sau kick: %+v", row)
	}

	f.svc.livekitSvc = f.lk
	if _, err := f.svc.Join(ctx, s.ID, f.student, false, dto.JoinLivestreamDTO{}); !errors.Is(err, ErrParticipantKicked) {
		t.Fatalf("Join sau kick: err=%v, muốn ErrParticipantKicked", err)
	}
}

func TestKickParticipant_OtherLivekitErrorsStillFail(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	s := f.session(model.LivestreamStatusLive, -time.Minute, 100, false)
	f.svc.livekitSvc = realLivekitAt(t, twirpStatus(t, http.StatusInternalServerError, "internal").Listener.Addr().String())
	err := f.svc.KickParticipant(ctx, f.host, false, s.ID, f.student)
	var callErr *LivekitCallError
	if !errors.As(err, &callErr) || !errors.Is(err, ErrLivekitRequestFailed) {
		t.Fatalf("err=%v, muốn LivekitCallError bọc ErrLivekitRequestFailed", err)
	}
}

package app

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/service"
)

type fakeStudyRoomGetter struct {
	room *dto.LivestreamDetailDTO
	err  error
}

func (f fakeStudyRoomGetter) GetByID(context.Context, uuid.UUID, bool, uuid.UUID) (*dto.LivestreamDetailDTO, error) {
	return f.room, f.err
}

func roomHostedBy(host uuid.UUID) *dto.LivestreamDetailDTO {
	return &dto.LivestreamDetailDTO{LivestreamResponseDTO: dto.LivestreamResponseDTO{HostID: host}}
}

func knownStatus(t *testing.T, err error) (int, string) {
	t.Helper()
	var known *apperr.KnownError
	if !errors.As(err, &known) {
		t.Fatalf("want KnownError, got %v", err)
	}
	return known.Status, known.Code
}

// Session id không tồn tại: GetByID trả (nil, nil). Phải trả 404 thay vì panic khi đọc HostID.
func TestStudyLiveAccess_MissingRoomIsNotFound(t *testing.T) {
	_, err := studyLiveAccess(context.Background(), fakeStudyRoomGetter{}, uuid.New(), false, false, uuid.New())
	if status, _ := knownStatus(t, err); status != http.StatusNotFound {
		t.Fatalf("want 404, got %d", status)
	}
}

func TestStudyLiveAccess_SessionAndClassNotFoundAreNotFound(t *testing.T) {
	for name, sentinel := range map[string]error{
		"session": service.ErrSessionNotFound,
		"class":   service.ErrClassNotFound,
	} {
		_, err := studyLiveAccess(context.Background(), fakeStudyRoomGetter{err: sentinel}, uuid.New(), false, false, uuid.New())
		if status, _ := knownStatus(t, err); status != http.StatusNotFound {
			t.Fatalf("%s: want 404, got %d", name, status)
		}
	}
}

// Không phải thành viên: lỗi uỷ quyền đi nguyên vẹn để RespondServiceError trả 403 kèm mã.
func TestStudyLiveAccess_NotMemberPassesThroughForbidden(t *testing.T) {
	_, err := studyLiveAccess(context.Background(), fakeStudyRoomGetter{err: service.ErrNotSessionMember}, uuid.New(), false, false, uuid.New())
	if !errors.Is(err, service.ErrNotSessionMember) {
		t.Fatalf("want ErrNotSessionMember passthrough, got %v", err)
	}
	if status, code := knownStatus(t, err); status != http.StatusForbidden || code != "NOT_SESSION_MEMBER" {
		t.Fatalf("got %d %q", status, code)
	}
}

func TestStudyLiveAccess_HostRulesMatchRoomOwnership(t *testing.T) {
	host, other := uuid.New(), uuid.New()
	room := fakeStudyRoomGetter{room: roomHostedBy(host)}

	isHost, err := studyLiveAccess(context.Background(), room, host, false, true, uuid.New())
	if err != nil || !isHost {
		t.Fatalf("host generate: want true,nil got %v,%v", isHost, err)
	}
	isHost, err = studyLiveAccess(context.Background(), room, other, false, false, uuid.New())
	if err != nil || isHost {
		t.Fatalf("member read: want false,nil got %v,%v", isHost, err)
	}
	_, err = studyLiveAccess(context.Background(), room, other, false, true, uuid.New())
	if _, code := knownStatus(t, err); code != "STUDY_HOST_ONLY" {
		t.Fatalf("non-host generate: want STUDY_HOST_ONLY, got %q", code)
	}
}

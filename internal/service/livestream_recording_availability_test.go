package service

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

type availabilityAccessStub struct{ manageErr error }

func (s availabilityAccessStub) ManageableSession(context.Context, uuid.UUID, bool, uuid.UUID) (*model.LivestreamSession, error) {
	if s.manageErr != nil {
		return nil, s.manageErr
	}
	return &model.LivestreamSession{Status: model.LivestreamStatusLive}, nil
}

func (s availabilityAccessStub) ViewableSession(context.Context, uuid.UUID, bool, uuid.UUID) (*model.LivestreamSession, error) {
	return &model.LivestreamSession{}, nil
}

type availabilityEgressStub struct{ EgressClient }

func TestLiveRecordingAvailable(t *testing.T) {
	ctx, user, session := context.Background(), uuid.New(), uuid.New()

	cases := []struct {
		name   string
		access recordingSessionAccess
		egress EgressClient
		want   *bool
	}{
		{"người ngoài không biết cấu hình Egress", availabilityAccessStub{manageErr: ErrNotSessionMember}, availabilityEgressStub{}, nil},
		{"người quản lý, chưa bật Egress", availabilityAccessStub{}, nil, boolPtr(false)},
		{"người quản lý, đã bật Egress", availabilityAccessStub{}, availabilityEgressStub{}, boolPtr(true)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := NewLivestreamRecordingService(c.access, nil, c.egress, nil, "videos")
			got := s.LiveRecordingAvailable(ctx, user, false, session)
			if (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
				t.Fatalf("got %v, want %v", availabilityText(got), availabilityText(c.want))
			}
		})
	}
}

func availabilityText(b *bool) string {
	if b == nil {
		return "<không trả>"
	}
	if *b {
		return "true"
	}
	return "false"
}

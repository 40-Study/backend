package service

// Tắt mic học sinh khi LiveKit từ chối (sai khoá/secret, gọi nhầm máy): lỗi đã phân loại (LivekitCallError, reason
// LIVEKIT_AUTH_FAILED) để handler trả 502 kèm reason, không phải 500 thô.

import (
	"context"
	"errors"
	"testing"

	"github.com/twitchtv/twirp"
)

func TestMuteParticipant_LiveKitTuChoi_TraLoiDaPhanLoai(t *testing.T) {
	livekitSvc := &fakeLivekitSvcJoin{participantErr: twirp.NewError(twirp.Unauthenticated, "invalid API key")}
	svc, hostID, sessionID, targetID := screenShareFixture(livekitSvc)

	err := svc.MuteParticipant(context.Background(), hostID, false, sessionID, targetID)
	var callErr *LivekitCallError
	if !errors.As(err, &callErr) {
		t.Fatalf("err = %v, muon *LivekitCallError", err)
	}
	if got := LivekitFailureReason(err); got != LivekitReasonAuthFailed {
		t.Errorf("reason = %q, muon %q", got, LivekitReasonAuthFailed)
	}
}

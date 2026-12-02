package service

import (
	"errors"
	"net/http"
	"testing"

	"study.com/v1/internal/apperr"
)

// Các sentinel uỷ quyền của phòng live phải là AppError 403 với mã ổn định, để mọi handler (kể cả study-assist)
// trả đúng status thay vì rơi về 500 ERR_INTERNAL.
func TestLivestreamForbiddenSentinelsAreForbiddenAppErrors(t *testing.T) {
	cases := map[string]struct {
		err  error
		code string
	}{
		"not member":  {ErrNotSessionMember, "NOT_SESSION_MEMBER"},
		"kicked":      {ErrParticipantKicked, "KICKED"},
		"cannot kick": {ErrCannotKickHost, "CANNOT_KICK_HOST"},
		"whiteboard":  {ErrWhiteboardLocked, "WHITEBOARD_LOCKED"},
	}
	for name, tc := range cases {
		var known *apperr.KnownError
		if !errors.As(tc.err, &known) {
			t.Fatalf("%s: not a KnownError: %v", name, tc.err)
		}
		if known.Status != http.StatusForbidden || known.Code != tc.code {
			t.Fatalf("%s: got status=%d code=%q, want 403 %q", name, known.Status, known.Code, tc.code)
		}
		// Phân loại cũ bằng errors.Is và ForbiddenCode vẫn phải khớp sau khi đổi sang AppError.
		if !IsForbiddenErr(tc.err) || ForbiddenCode(tc.err) != tc.code {
			t.Fatalf("%s: IsForbiddenErr/ForbiddenCode mismatch: %q", name, ForbiddenCode(tc.err))
		}
	}
}

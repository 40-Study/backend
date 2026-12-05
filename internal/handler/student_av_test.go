package handler

import (
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

func TestStudentAV_MuteSourceValidationAndCaller(t *testing.T) {
	for _, tc := range []struct {
		source string
		status int
	}{
		{"", 200}, {"microphone", 200}, {"camera", 200}, {"screen_share", 400}, {"unmute", 400},
	} {
		t.Run(tc.source, func(t *testing.T) {
			svc := &stubLivestreamService{}
			h := NewLivestreamHandler(svc, nil)
			actor, target, session := uuid.New(), uuid.New(), uuid.New()
			app := mountWithCaller("POST", "/livestream/:id/mute", actor, h.MuteParticipant)
			body := `{"action":"mute","user_id":"` + target.String() + `","source":"` + tc.source + `"}`
			if got := doJSON(t, app, "POST", "/livestream/"+session.String()+"/mute", body); got != tc.status {
				t.Fatalf("status=%d, want %d", got, tc.status)
			}
			if tc.status == fiber.StatusOK {
				if svc.gotMuteSource != tc.source || svc.gotActorID != actor || svc.gotTargetID != target || svc.gotSessionID != session {
					t.Fatal("mute must use authenticated actor and selected target/source")
				}
			} else if svc.gotActorID != uuid.Nil {
				t.Fatal("invalid source reached service")
			}
		})
	}
}

package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
	livekit "github.com/livekit/protocol/livekit"
	"google.golang.org/protobuf/proto"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func TestStudentAV_JoinTokenSources(t *testing.T) {
	svc := &LivekitService{configured: true, apiKey: "test", apiSecret: strings.Repeat("s", 32)}
	token, err := svc.CreateJoinToken(context.Background(), "room", dto.JoinTokenDTO{
		Identity: "student", CanPublish: ptrBool(true), CanPublishSources: participantSources(model.ParticipantRoleStudent, false),
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.Split(token, ".")[1])
	if err != nil {
		t.Fatal(err)
	}
	var claims struct {
		Video struct {
			CanPublish        bool     `json:"canPublish"`
			CanPublishSources []string `json:"canPublishSources"`
			RoomAdmin         bool     `json:"roomAdmin"`
		} `json:"video"`
	}
	if err := json.Unmarshal(raw, &claims); err != nil {
		t.Fatal(err)
	}
	if !claims.Video.CanPublish || claims.Video.RoomAdmin || !reflect.DeepEqual(claims.Video.CanPublishSources, []string{"camera", "microphone"}) {
		t.Fatal("student token must grant AV only, without room administration or screen sharing")
	}
}

func TestStudentAV_NewAndReturningStudentReceiveAV(t *testing.T) {
	for _, returning := range []bool{false, true} {
		t.Run(map[bool]string{false: "new", true: "returning"}[returning], func(t *testing.T) {
			var existing *model.Participant
			if returning {
				existing = &model.Participant{Role: model.ParticipantRoleStudent, IsActive: true}
			}
			lk := &fakeLivekitHostFields{}
			f := newHostFieldsFixture(t, existing, lk)
			if _, err := f.svc.Join(context.Background(), f.session.ID, f.studentID, false, dto.JoinLivestreamDTO{}); err != nil {
				t.Fatal(err)
			}
			if lk.joinReq.CanPublish == nil || !*lk.joinReq.CanPublish || lk.joinReq.IsHost || !reflect.DeepEqual(lk.joinReq.CanPublishSources, []string{"camera", "microphone"}) {
				t.Fatal("join must give camera/microphone without screen or admin permission")
			}
		})
	}
}

func TestStudentAV_MuteOnlySelectedTrack(t *testing.T) {
	for _, source := range []livekit.TrackSource{livekit.TrackSource_MICROPHONE, livekit.TrackSource_CAMERA} {
		t.Run(source.String(), func(t *testing.T) {
			var muted []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/protobuf")
				var response proto.Message
				switch {
				case strings.HasSuffix(r.URL.Path, "/GetParticipant"):
					response = &livekit.ParticipantInfo{Tracks: []*livekit.TrackInfo{
						{Sid: "mic", Source: livekit.TrackSource_MICROPHONE},
						{Sid: "cam", Source: livekit.TrackSource_CAMERA},
						{Sid: "screen", Source: livekit.TrackSource_SCREEN_SHARE},
						{Sid: "already-off", Source: source, Muted: true},
					}}
				case strings.HasSuffix(r.URL.Path, "/MutePublishedTrack"):
					raw, _ := io.ReadAll(r.Body)
					req := &livekit.MuteRoomTrackRequest{}
					if err := proto.Unmarshal(raw, req); err != nil {
						t.Error(err)
					}
					if !req.Muted || req.Room != "room" || req.Identity != "student" {
						t.Error("must only mute selected student track")
					}
					muted = append(muted, req.TrackSid)
					response = &livekit.MuteRoomTrackResponse{}
				default:
					t.Error("mute must not update participant permissions")
					http.Error(w, "unexpected request", 500)
					return
				}
				raw, _ := proto.Marshal(response)
				_, _ = w.Write(raw)
			}))
			defer server.Close()
			svc := &LivekitService{host: server.URL, configured: true, apiKey: "test", apiSecret: strings.Repeat("s", 32)}
			if err := svc.MutePublishedTracks(context.Background(), "room", "student", source); err != nil {
				t.Fatal(err)
			}
			want := "mic"
			if source == livekit.TrackSource_CAMERA {
				want = "cam"
			}
			if !reflect.DeepEqual(muted, []string{want}) {
				t.Fatalf("muted %v; want only %s", muted, want)
			}
		})
	}
}

type avModerationLivekit struct {
	LivekitServiceInterface
	sources  []livekit.TrackSource
	identity string
}

func (f *avModerationLivekit) MutePublishedTracks(_ context.Context, _, identity string, source livekit.TrackSource) error {
	f.identity = identity
	f.sources = append(f.sources, source)
	return nil
}

func TestStudentAV_TeacherMuteAndStudentCannotModerate(t *testing.T) {
	host, student, sessionID, classID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	session := &model.LivestreamSession{BaseModel: model.BaseModel{ID: sessionID}, HostID: host, ClassID: classID, RoomName: "room", Status: model.LivestreamStatusLive}
	classRepo := &fakeClassRepoJoin{class: &model.Class{BaseModel: model.BaseModel{ID: classID}}, isStudent: true}
	parts := &fakeParticipantRepoJoin{existing: &model.Participant{UserID: student, Role: model.ParticipantRoleStudent, IsActive: true}}
	lk := &avModerationLivekit{}
	svc := newLivestreamServiceForJoin(classRepo, &fakeCourseRepoJoin{}, &fakeLivestreamRepoJoin{session: session}, parts, lk)
	for _, source := range []string{"", "microphone", "camera"} {
		if err := svc.MuteParticipant(context.Background(), host, false, sessionID, student, source); err != nil {
			t.Fatal(err)
		}
	}
	if lk.identity != student.String() || !reflect.DeepEqual(lk.sources, []livekit.TrackSource{livekit.TrackSource_MICROPHONE, livekit.TrackSource_MICROPHONE, livekit.TrackSource_CAMERA}) {
		t.Fatal("teacher must select only requested source")
	}
	if err := svc.MuteParticipant(context.Background(), student, false, sessionID, student, "camera"); err == nil {
		t.Fatal("student must not moderate")
	}
	if err := svc.MuteParticipant(context.Background(), host, false, sessionID, host, "camera"); err == nil {
		t.Fatal("moderation must target students")
	}
	if err := svc.MuteParticipant(context.Background(), host, false, sessionID, student, "screen_share"); err == nil {
		t.Fatal("moderation must reject unrelated sources")
	}
	if len(lk.sources) != 3 {
		t.Fatal("rejected moderation reached LiveKit")
	}
}

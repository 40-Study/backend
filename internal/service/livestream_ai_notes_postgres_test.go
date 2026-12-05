package service

// Ghi chú AI cả phòng và thuộc tính người nói trên token (Postgres thật cho quan hệ lớp/host/instructor): chỉ người điều
// hành phòng bật/tắt được; ai_notes gộp vào metadata chứ không ghi đè; khoá bảng trắng không làm mất ai_notes.

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// metaLivekit: LiveKit giả có metadata phòng thật sự (GetRoom/UpdateRoomMetadata), dựng trên roomLivekit.
type metaLivekit struct {
	*roomLivekit
	mu       sync.Mutex
	open     bool
	metadata string
}

func (m *metaLivekit) GetRoom(context.Context, string) (*livekit.Room, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.open {
		return nil, ErrLivekitRoomNotFound
	}
	return &livekit.Room{Metadata: m.metadata}, nil
}

func (m *metaLivekit) UpdateRoomMetadata(_ context.Context, _ string, req dto.UpdateRoomMetadataDTO) (*livekit.Room, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	time.Sleep(2 * time.Millisecond) // mở rộng cửa sổ đọc-rồi-ghi để lộ lost update nếu thiếu lock
	m.metadata = req.Metadata
	return &livekit.Room{Metadata: m.metadata}, nil
}

func (m *metaLivekit) meta(t *testing.T) map[string]any {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]any{}
	if err := json.Unmarshal([]byte(m.metadata), &out); err != nil {
		t.Fatalf("metadata không phải JSON object: %q", m.metadata)
	}
	return out
}

func withMetaLivekit(f *liveRoomFixture, initial string) *metaLivekit {
	ml := &metaLivekit{roomLivekit: f.lk, open: true, metadata: initial}
	f.svc.livekitSvc = ml
	return ml
}

func TestLivestreamJoin_TokenCarriesSpeakerRoleAttribute(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	s := f.session(model.LivestreamStatusLive, -time.Minute, 100, false)
	want := map[uuid.UUID]string{f.host: "teacher", f.teacher: "teacher", f.instructor: "teacher", f.student: "student"}
	for who, role := range want {
		if _, err := f.svc.Join(ctx, s.ID, who, false, dto.JoinLivestreamDTO{}); err != nil {
			t.Fatalf("join %s: %v", role, err)
		}
	}
	f.lk.mu.Lock()
	defer f.lk.mu.Unlock()
	if len(f.lk.tokens) != len(want) {
		t.Fatalf("tokens: %d", len(f.lk.tokens))
	}
	for _, req := range f.lk.tokens {
		id, _ := uuid.Parse(req.Identity)
		if got := req.Attributes["role"]; got != want[id] || len(req.Attributes) != 1 {
			t.Fatalf("identity %s: attributes %v, want role=%s", req.Identity, req.Attributes, want[id])
		}
	}
}

func TestLivekitService_SignedTokenCarriesAttributes(t *testing.T) {
	svc := NewLivekitService(fullLivekitConfig())
	token, err := svc.CreateJoinToken(context.Background(), "room-1", dto.JoinTokenDTO{Identity: "u1", Attributes: map[string]string{"role": "teacher"}})
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := auth.ParseAPIToken(token)
	if err != nil {
		t.Fatal(err)
	}
	_, grants, err := verifier.Verify("secret")
	if err != nil {
		t.Fatal(err)
	}
	if grants.Attributes["role"] != "teacher" || grants.Video == nil || grants.Video.Room != "room-1" {
		t.Fatalf("grants: %+v", grants)
	}
	plain, _ := svc.CreateJoinToken(context.Background(), "room-1", dto.JoinTokenDTO{Identity: "u2"})
	v2, _ := auth.ParseAPIToken(plain)
	if _, g2, err := v2.Verify("secret"); err != nil || len(g2.Attributes) != 0 {
		t.Fatalf("token without attributes must stay clean: %+v %v", g2, err)
	}
}

func TestAINotes_OnlyRoomOperatorsToggleAndMetadataIsMerged(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	s := f.session(model.LivestreamStatusLive, -time.Minute, 100, false)
	ml := withMetaLivekit(f, `{"is_whiteboard_enabled":true,"whiteboard_locked":false,"custom":{"keep":1}}`)
	outsider, admin := f.user("Người Ngoài"), f.user("Quản Trị")

	for name, who := range map[string]uuid.UUID{"student": f.student, "outsider": outsider} {
		if _, err := f.svc.SetAINotes(ctx, who, false, s.RoomName, true); err == nil {
			t.Fatalf("%s bật được ghi chú AI", name)
		}
		if _, err := f.svc.GetAINotes(ctx, who, false, s.RoomName); err == nil {
			t.Fatalf("%s đọc được trạng thái ghi chú AI", name)
		}
	}
	if _, has := ml.meta(t)["ai_notes"]; has {
		t.Fatalf("yêu cầu bị từ chối vẫn ghi metadata: %v", ml.meta(t))
	}

	if on, err := f.svc.SetAINotes(ctx, f.host, false, s.RoomName, true); err != nil || !on {
		t.Fatalf("host bật: %v %v", on, err)
	}
	meta := ml.meta(t)
	if meta["ai_notes"] != "on" || meta["is_whiteboard_enabled"] != true || meta["whiteboard_locked"] != false || meta["custom"] == nil {
		t.Fatalf("metadata sau khi bật (phải giữ các khoá khác): %v", meta)
	}
	for _, who := range []uuid.UUID{f.host, f.teacher, f.instructor} {
		if on, err := f.svc.GetAINotes(ctx, who, false, s.RoomName); err != nil || !on {
			t.Fatalf("operator %s đọc: %v %v", who, on, err)
		}
	}
	if on, err := f.svc.SetAINotes(ctx, f.teacher, false, s.RoomName, false); err != nil || on {
		t.Fatalf("GV lớp tắt: %v %v", on, err)
	}
	if meta := ml.meta(t); meta["ai_notes"] != "off" || meta["custom"] == nil {
		t.Fatalf("metadata sau khi tắt: %v", meta)
	}
	if on, err := f.svc.SetAINotes(ctx, admin, true, s.RoomName, true); err != nil || !on {
		t.Fatalf("admin hệ thống bật: %v %v", on, err)
	}
	if _, err := f.svc.SetAINotes(ctx, f.host, false, "no-such-room", true); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("phòng không tồn tại: %v", err)
	}
}

func TestAINotes_RoomNotOpenYetIsOffAndCannotBeToggled(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	s := f.session(model.LivestreamStatusScheduled, time.Hour, 100, false)
	ml := withMetaLivekit(f, "")
	ml.open = false
	if on, err := f.svc.GetAINotes(ctx, f.host, false, s.RoomName); err != nil || on {
		t.Fatalf("phòng chưa mở: %v %v", on, err)
	}
	if _, err := f.svc.SetAINotes(ctx, f.host, false, s.RoomName, true); !errors.Is(err, ErrLivestreamStateConflict) {
		t.Fatalf("bật khi phòng chưa mở: %v", err)
	}
}

func TestAINotes_BadOrMissingMetadataMeansOff(t *testing.T) {
	for in, want := range map[string]bool{"": false, "not json": false, `{}`: false, `{"ai_notes":"on"}`: true, `{"ai_notes":"ON"}`: true,
		`{"ai_notes":true}`: true, `{"ai_notes":"off"}`: false, `{"ai_notes":false}`: false, `{"ai_notes":1}`: false} {
		if got := aiNotesEnabled(in); got != want {
			t.Errorf("aiNotesEnabled(%q) = %v, want %v", in, got, want)
		}
	}
	got, err := mergeRoomMetadata("garbage", map[string]any{"ai_notes": "on"})
	if err != nil || got != `{"ai_notes":"on"}` {
		t.Fatalf("metadata hỏng phải thay bằng object mới: %q %v", got, err)
	}
}

func TestAINotes_WhiteboardLockAndToggleNeverDropEachOther(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	s := f.session(model.LivestreamStatusLive, -time.Minute, 100, false)
	ml := withMetaLivekit(f, `{"is_whiteboard_enabled":true,"whiteboard_locked":false}`)

	if _, err := f.svc.SetAINotes(ctx, f.host, false, s.RoomName, true); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.LockWhiteboard(ctx, f.host, false, s.ID, true); err != nil {
		t.Fatalf("khoá bảng: %v", err)
	}
	if meta := ml.meta(t); meta["ai_notes"] != "on" || meta["whiteboard_locked"] != true {
		t.Fatalf("khoá bảng làm mất ai_notes: %v", meta)
	}

	ml.mu.Lock()
	ml.metadata = `{"is_whiteboard_enabled":true,"whiteboard_locked":false}`
	ml.mu.Unlock()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if _, err := f.svc.SetAINotes(ctx, f.host, false, s.RoomName, true); err != nil {
				t.Errorf("bật đồng thời: %v", err)
			}
		}()
		go func() {
			defer wg.Done()
			if err := f.svc.LockWhiteboard(ctx, f.host, false, s.ID, true); err != nil {
				t.Errorf("khoá đồng thời: %v", err)
			}
		}()
	}
	wg.Wait()
	if meta := ml.meta(t); meta["ai_notes"] != "on" || meta["whiteboard_locked"] != true {
		t.Fatalf("lost update khi ghi metadata đồng thời: %v", meta)
	}
}

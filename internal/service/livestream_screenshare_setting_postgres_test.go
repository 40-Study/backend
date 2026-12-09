package service

// Cài đặt chia sẻ màn hình của học viên trên Postgres thật: buổi cũ thiếu khoá vẫn bật, tắt/bật lưu bền và thu quyền người đang chia sẻ.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/livekit/protocol/livekit"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// shareRevokeLivekit: metadata phòng thật sự + ghi lại UpdateParticipant.
type shareRevokeLivekit struct {
	*metaLivekit
	revoked map[string][]string
}

func (l *shareRevokeLivekit) UpdateParticipant(_ context.Context, _, identity string, req dto.UpdateParticipantDTO) (*livekit.ParticipantInfo, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.revoked[identity] = req.CanPublishSources
	return nil, nil
}

func TestStudentScreenShareSetting_Postgres(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	s := f.session(model.LivestreamStatusLive, -time.Minute, 100, false)
	ml := withMetaLivekit(f, `{"is_whiteboard_enabled":true,"ai_notes":"on"}`)
	lk := &shareRevokeLivekit{metaLivekit: ml, revoked: map[string][]string{}}
	f.svc.livekitSvc = lk
	f.lk.participants = []*livekit.ParticipantInfo{{Identity: f.student.String(), Permission: &livekit.ParticipantPermission{
		CanPublishSources: []livekit.TrackSource{livekit.TrackSource_CAMERA, livekit.TrackSource_MICROPHONE, livekit.TrackSource_SCREEN_SHARE},
	}}}

	// Buổi tạo trước khi có cài đặt: JSON không có khoá, vẫn đọc ra bật.
	if err := f.db.Exec(`UPDATE livestream_sessions SET settings = '{"is_chat_enabled":true}'::jsonb WHERE id = ?`, s.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got := f.liveRow(s.ID).Settings; !got.IsScreenShareEnabled {
		t.Fatalf("buổi cũ thiếu khoá phải tính là bật: %+v", got)
	}
	if err := f.svc.StartScreenShare(ctx, f.host, false, s.ID, f.student); err != nil {
		t.Fatalf("duyệt học viên ở buổi cũ: %v", err)
	}

	if err := f.svc.SetStudentScreenShare(ctx, f.student, false, s.ID, false); err == nil {
		t.Fatal("học viên tắt được chia sẻ của lớp")
	}
	if err := f.svc.SetStudentScreenShare(ctx, f.teacher, false, s.ID, false); err != nil {
		t.Fatalf("GV phụ tắt chia sẻ: %v", err)
	}
	if f.liveRow(s.ID).Settings.IsScreenShareEnabled {
		t.Fatal("tắt xong DB vẫn bật")
	}
	if meta := ml.meta(t); meta["is_screen_share_enabled"] != false || meta["ai_notes"] != "on" {
		t.Fatalf("metadata phải đổi cờ mà giữ ai_notes: %v", meta)
	}
	if got := lk.revoked[f.student.String()]; len(got) != 2 {
		t.Fatalf("học viên đang chia sẻ phải bị thu màn hình, còn %v", got)
	}
	if err := f.svc.StartScreenShare(ctx, f.host, false, s.ID, f.student); !errors.Is(err, ErrScreenShareDisabled) {
		t.Fatalf("duyệt khi đã tắt: err = %v, muốn ErrScreenShareDisabled", err)
	}

	if err := f.svc.SetStudentScreenShare(ctx, f.instructor, false, s.ID, true); err != nil {
		t.Fatalf("instructor bật lại: %v", err)
	}
	if !f.liveRow(s.ID).Settings.IsScreenShareEnabled {
		t.Fatal("bật xong DB vẫn tắt")
	}
	if err := f.svc.StartScreenShare(ctx, f.host, false, s.ID, f.student); err != nil {
		t.Fatalf("duyệt sau khi bật lại: %v", err)
	}
}

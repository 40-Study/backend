package service

// Giảng viên kết thúc phòng của buổi học bằng tay (LivestreamService.End): buổi học được chốt completed, bản ghi dừng, và kết thúc
// lần hai vẫn là 409 như trước.

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func TestLivestreamEnd_CompletesTheClassSessionAndStopsRecording_Postgres(t *testing.T) {
	f, svc := newStartNowFixture(t, liveRoomNow)
	ctx := context.Background()
	var stopped []uuid.UUID
	f.svc.SetRecordingStopper(func(_ context.Context, id uuid.UUID) error {
		stopped = append(stopped, id)
		return nil
	})
	started, err := svc.StartNow(ctx, f.classID, f.teacher, false, dto.StartClassNowDTO{})
	if err != nil {
		t.Fatal(err)
	}

	ended, err := f.svc.End(ctx, f.teacher, false, started.LivestreamID)
	if err != nil || ended.Status != model.LivestreamStatusEnded {
		t.Fatalf("giảng viên kết thúc phòng: %+v, %v", ended, err)
	}
	if cs := reloadClassSession(t, f, started.SessionID); cs.Status != model.SessionCompleted {
		t.Fatalf("buổi phải completed sau khi kết thúc phòng tay: %s", cs.Status)
	}
	if len(stopped) != 1 || stopped[0] != started.LivestreamID {
		t.Fatalf("phải dừng bản ghi của phòng đúng một lần: %v", stopped)
	}

	// Kết thúc lần hai: 409 như cũ, không dừng bản ghi hay chốt buổi thêm.
	if _, err := f.svc.End(ctx, f.teacher, false, started.LivestreamID); !errors.Is(err, ErrLivestreamStateConflict) {
		t.Fatalf("kết thúc lần hai phải là ErrLivestreamStateConflict: %v", err)
	}
	if len(stopped) != 1 {
		t.Fatalf("lần hai không dừng bản ghi nữa: %v", stopped)
	}
	if cs := reloadClassSession(t, f, started.SessionID); cs.Status != model.SessionCompleted {
		t.Fatalf("buổi vẫn completed: %s", cs.Status)
	}
}

// Phòng tạo tay không gắn buổi học: kết thúc tay chỉ đóng phòng, không có buổi nào để chốt.
func TestLivestreamEnd_RoomWithoutClassSessionJustEnds_Postgres(t *testing.T) {
	f, _ := newStartNowFixture(t, liveRoomNow)
	live := f.session(model.LivestreamStatusLive, 0, 0, false)
	ended, err := f.svc.End(context.Background(), f.teacher, false, live.ID)
	if err != nil || ended.Status != model.LivestreamStatusEnded {
		t.Fatalf("kết thúc phòng lẻ: %+v, %v", ended, err)
	}
}

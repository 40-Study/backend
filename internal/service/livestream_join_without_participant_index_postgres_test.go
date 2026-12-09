package service

// DB khởi động với SKIP_DB_MIGRATE=true chưa có unique index uq_participants_session_user. ON CONFLICT của CreateIfAbsent
// khi đó lỗi 42P10 và mọi lượt vào phòng thành 500. Đỏ khi: Join không vào được, hoặc vào lại tạo thêm dòng thứ hai.

import (
	"context"
	"testing"
	"time"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func TestJoin_WithoutParticipantUniqueIndex_StillJoins_Postgres(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	if err := f.db.Exec("DROP INDEX IF EXISTS uq_participants_session_user").Error; err != nil {
		t.Fatal(err)
	}
	s := f.session(model.LivestreamStatusLive, -time.Minute, 100, false)

	res, err := f.svc.Join(ctx, s.ID, f.student, false, dto.JoinLivestreamDTO{})
	if err != nil {
		t.Fatalf("vào phòng khi thiếu index: %v", err)
	}
	if res.Token == "" {
		t.Fatal("không cấp token")
	}
	if err := f.svc.Leave(ctx, s.ID, f.student); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Join(ctx, s.ID, f.student, false, dto.JoinLivestreamDTO{}); err != nil {
		t.Fatalf("vào lại khi thiếu index: %v", err)
	}
	if rows := participantRows(t, f, s.ID, f.student); len(rows) != 1 {
		t.Fatalf("muốn đúng 1 dòng participants, có %d", len(rows))
	}
}

package service

// Rời phòng ghi mốc rời để thời lượng có mặt trong nhận xét buổi live đúng; vào lại thì xoá mốc rời cũ (một dòng
// participants cho mỗi người mỗi buổi).

import (
	"context"
	"testing"
	"time"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func TestLivestreamLeave_RecordsLeftAtAndRejoinClearsIt_Postgres(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	s := f.session(model.LivestreamStatusLive, -time.Minute, 1, false)
	row := func() model.Participant {
		// Đúng một dòng cho mỗi (phiên, người): rời rồi vào lại dùng lại dòng cũ, không tạo thêm dòng.
		var rows []model.Participant
		if err := f.db.Where("session_id = ? AND user_id = ?", s.ID, f.student).Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 {
			t.Fatalf("muốn đúng 1 dòng participants, có %d: %+v", len(rows), rows)
		}
		return rows[0]
	}

	if _, err := f.svc.Join(ctx, s.ID, f.student, false, dto.JoinLivestreamDTO{}); err != nil {
		t.Fatal(err)
	}
	if p := row(); p.LeftAt != nil || !p.IsActive {
		t.Fatalf("vừa vào: %+v", p)
	}
	if err := f.svc.Leave(ctx, s.ID, f.student); err != nil {
		t.Fatal(err)
	}
	if p := row(); p.LeftAt == nil || p.IsActive {
		t.Fatalf("rời xong phải có left_at và không còn active: %+v", p)
	}
	// Phòng giới hạn 1 chỗ: người đã rời không chiếm chỗ, vào lại được và trở lại trạng thái có mặt.
	if _, err := f.svc.Join(ctx, s.ID, f.student, false, dto.JoinLivestreamDTO{}); err != nil {
		t.Fatalf("vào lại sau khi rời: %v", err)
	}
	if p := row(); p.LeftAt != nil || !p.IsActive {
		t.Fatalf("vào lại phải xoá left_at: %+v", p)
	}
	if err := f.svc.Leave(ctx, s.ID, f.student); err != nil {
		t.Fatal(err)
	}
	if p := row(); p.LeftAt == nil {
		t.Fatalf("lần rời sau phải ghi lại mốc rời: %+v", p)
	}
}

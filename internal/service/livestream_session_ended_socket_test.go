package service

// Kết thúc buổi live báo qua socket cho người trong lớp (học sinh đang mở trang lịch, không ở trong phòng LiveKit), cả khi giáo
// viên bấm kết thúc lẫn khi job đóng phòng theo giờ. Không cần DB.

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

func TestLivestreamEnd_BroadcastsSessionEndedToClass(t *testing.T) {
	svc, repo, _, host := newEndFixture(model.LivestreamStatusLive, nil)
	var notified []uuid.UUID
	svc.SetSessionEndedBroadcaster(func(_ context.Context, s *model.LivestreamSession) { notified = append(notified, s.ID) })

	if _, err := svc.End(context.Background(), host, false, repo.session.ID); err != nil {
		t.Fatal(err)
	}
	if len(notified) != 1 || notified[0] != repo.session.ID {
		t.Fatalf("End phải báo cho lớp đúng một lần: %v", notified)
	}
}

func TestLivestreamEndAsSystem_BroadcastsSessionEndedToClass(t *testing.T) {
	svc, repo, _, _ := newEndFixture(model.LivestreamStatusLive, nil)
	var notified []uuid.UUID
	svc.SetSessionEndedBroadcaster(func(_ context.Context, s *model.LivestreamSession) { notified = append(notified, s.ID) })

	if err := svc.EndAsSystem(context.Background(), repo.session.ID); err != nil {
		t.Fatal(err)
	}
	if len(notified) != 1 || notified[0] != repo.session.ID {
		t.Fatalf("EndAsSystem phải báo cho lớp đúng một lần: %v", notified)
	}
	// Chạy lại trên phiên đã kết thúc: không làm gì, không báo lại.
	if err := svc.EndAsSystem(context.Background(), repo.session.ID); err != nil {
		t.Fatal(err)
	}
	if len(notified) != 1 {
		t.Fatalf("phiên đã kết thúc không được báo lại: %v", notified)
	}
}

func TestLivestreamEnd_ConflictDoesNotBroadcast(t *testing.T) {
	svc, repo, _, host := newEndFixture(model.LivestreamStatusEnded, nil)
	called := false
	svc.SetSessionEndedBroadcaster(func(context.Context, *model.LivestreamSession) { called = true })

	if _, err := svc.End(context.Background(), host, false, repo.session.ID); err == nil {
		t.Fatal("phiên đã kết thúc phải trả 409")
	}
	if called {
		t.Fatal("End bị từ chối không được báo kết thúc")
	}
}

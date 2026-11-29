package asynq_queue

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

type recordingEventStore struct {
	reqs []dto.CreateNotificationDTO
	err  error
}

func (r *recordingEventStore) SendNotification(req dto.CreateNotificationDTO) error {
	r.reqs = append(r.reqs, req)
	return r.err
}

// Discord #4b: nhắc sự kiện trước đây chỉ đẩy socket, không ghi DB. Task phải đi qua store (ghi DB + socket) với
// type event_reminder nằm trong CHECK constraint, gắn đúng người nhận và sự kiện.
func TestHandleEventReminder_GhiThongBaoVaoDB(t *testing.T) {
	store := &recordingEventStore{}
	userID, eventID := uuid.New(), uuid.New()
	payload, _ := json.Marshal(EventReminderPayload{EventID: eventID, UserID: userID, Title: "Họp nhóm"})

	if err := HandleEventReminder(store)(context.Background(), payload); err != nil {
		t.Fatal(err)
	}
	if len(store.reqs) != 1 {
		t.Fatalf("goi store %d lan, muon 1", len(store.reqs))
	}
	req := store.reqs[0]
	if req.NotificationType != model.NotificationTypeEventReminder || !slices.Contains(model.NotificationTypes, req.NotificationType) {
		t.Errorf("type %q phai la event_reminder va nam trong model.NotificationTypes", req.NotificationType)
	}
	if len(req.UserIDs) != 1 || req.UserIDs[0] != userID {
		t.Errorf("UserIDs = %v, muon [%s]", req.UserIDs, userID)
	}
	if req.ReferenceID == nil || *req.ReferenceID != eventID {
		t.Errorf("ReferenceID = %v, muon %s", req.ReferenceID, eventID)
	}
}

// Lỗi lưu không được nuốt: trả về để asynq retry.
func TestHandleEventReminder_LoiLuuTraVe(t *testing.T) {
	payload, _ := json.Marshal(EventReminderPayload{EventID: uuid.New(), UserID: uuid.New(), Title: "x"})
	if err := HandleEventReminder(&recordingEventStore{err: errors.New("db down")})(context.Background(), payload); err == nil {
		t.Fatal("loi luu thong bao bi bo qua")
	}
}

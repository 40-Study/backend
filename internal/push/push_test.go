package push

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/socket"
)

type fakeTokens struct {
	mu      sync.Mutex
	tokens  map[uuid.UUID][]string
	deleted []string
}

func (f *fakeTokens) Upsert(uuid.UUID, string, string) error { return nil }
func (f *fakeTokens) DeleteForUser(uuid.UUID, string) error  { return nil }
func (f *fakeTokens) DeleteTokens(tokens []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, tokens...)
	return nil
}
func (f *fakeTokens) TokensByUserIDs(ids []uuid.UUID) (map[uuid.UUID][]string, error) {
	out := map[uuid.UUID][]string{}
	for _, id := range ids {
		if t, ok := f.tokens[id]; ok {
			out[id] = t
		}
	}
	return out, nil
}

type sentCall struct {
	tokens []string
	msg    Message
}

type fakeSender struct {
	mu      sync.Mutex
	calls   []sentCall
	invalid []string
	err     error
}

func (f *fakeSender) Send(_ context.Context, tokens []string, msg Message) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, sentCall{tokens: tokens, msg: msg})
	return f.invalid, f.err
}

func TestServiceDeliversToUserTokensAndDropsInvalid(t *testing.T) {
	user := uuid.New()
	repo := &fakeTokens{tokens: map[uuid.UUID][]string{user: {"good", "gone"}}}
	sender := &fakeSender{invalid: []string{"gone"}}
	svc := NewService(repo, sender)

	refType := "assignment"
	refID := uuid.New()
	svc.PushNotification(user, socket.NotificationPayload{ID: uuid.New(), Title: "Bài tập quá hạn", Content: "Con chưa nộp bài",
		NotificationType: "child_assignment_overdue", ReferenceType: &refType, ReferenceID: &refID, Data: []byte(`{"a":1}`)})
	svc.Close(2 * time.Second)

	if len(sender.calls) != 1 {
		t.Fatalf("muốn 1 lần gửi, có %d", len(sender.calls))
	}
	call := sender.calls[0]
	if len(call.tokens) != 2 || call.msg.Title != "Bài tập quá hạn" || call.msg.Body != "Con chưa nộp bài" {
		t.Fatalf("gửi sai: %+v", call)
	}
	if call.msg.Data["reference_id"] != refID.String() || call.msg.Data["reference_type"] != "assignment" ||
		call.msg.Data["notification_type"] != "child_assignment_overdue" || call.msg.Data["data"] != `{"a":1}` {
		t.Fatalf("data sai: %+v", call.msg.Data)
	}
	if len(repo.deleted) != 1 || repo.deleted[0] != "gone" {
		t.Fatalf("phải xoá token hỏng, đã xoá %v", repo.deleted)
	}
}

func TestServiceSkipsUserWithoutTokens(t *testing.T) {
	sender := &fakeSender{}
	svc := NewService(&fakeTokens{tokens: map[uuid.UUID][]string{}}, sender)
	svc.Enqueue(uuid.New(), Message{Title: "x"})
	svc.Close(2 * time.Second)
	if len(sender.calls) != 0 {
		t.Fatalf("không có token thì không gửi, đã gửi %d lần", len(sender.calls))
	}
}

func TestServiceSendErrorStillDropsInvalid(t *testing.T) {
	user := uuid.New()
	repo := &fakeTokens{tokens: map[uuid.UUID][]string{user: {"a", "b"}}}
	sender := &fakeSender{invalid: []string{"b"}, err: errors.New("quota")}
	svc := NewService(repo, sender)
	svc.Enqueue(user, Message{Title: "x"})
	svc.Close(2 * time.Second)
	if len(repo.deleted) != 1 || repo.deleted[0] != "b" {
		t.Fatalf("lỗi một phần vẫn phải xoá token hỏng, đã xoá %v", repo.deleted)
	}
}

func TestEnqueueAfterCloseDoesNotPanic(t *testing.T) {
	svc := NewService(&fakeTokens{}, &fakeSender{})
	svc.Close(time.Second)
	svc.Enqueue(uuid.New(), Message{Title: "x"})
	svc.Close(time.Second) // đóng hai lần cũng không panic
}

func TestMessageFromPayloadOmitsEmptyFields(t *testing.T) {
	m := MessageFromPayload(socket.NotificationPayload{Title: "t", Content: "c", NotificationType: "system", Data: []byte("null")})
	if _, ok := m.Data["notification_id"]; ok {
		t.Fatal("id rỗng không được gửi")
	}
	if _, ok := m.Data["data"]; ok {
		t.Fatal("data null không được gửi")
	}
	if _, ok := m.Data["reference_id"]; ok {
		t.Fatal("reference_id rỗng không được gửi")
	}
	if m.Data["notification_type"] != "system" {
		t.Fatalf("thiếu notification_type: %+v", m.Data)
	}
}

func TestBuildMulticastSetsPlatformConfig(t *testing.T) {
	mm := buildMulticast([]string{"t1"}, Message{Title: "T", Body: "B", Data: map[string]string{"k": "v"}})
	if mm.Notification.Title != "T" || mm.Notification.Body != "B" || mm.Data["k"] != "v" {
		t.Fatalf("thiếu nội dung: %+v", mm)
	}
	if mm.Android.Priority != "high" || mm.Android.Notification.ChannelID != AndroidChannelID {
		t.Fatalf("cấu hình Android sai: %+v", mm.Android)
	}
	if mm.APNS.Payload.Aps.Sound != "default" {
		t.Fatal("thiếu âm thanh iOS")
	}
}

func TestNewFCMSenderWithoutCredentials(t *testing.T) {
	if _, err := NewFCMSender(context.Background(), "", "  "); !errors.Is(err, ErrNoCredentials) {
		t.Fatalf("muốn ErrNoCredentials, có %v", err)
	}
	if _, err := NewFCMSender(context.Background(), "khong-ton-tai.json", ""); err == nil || errors.Is(err, ErrNoCredentials) {
		t.Fatalf("file không tồn tại phải báo lỗi đọc file, có %v", err)
	}
}

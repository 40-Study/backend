package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/textproto"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
	"gorm.io/gorm"
	"study.com/v1/internal/database"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/testutil/pgtest"
)

type fakeInvitationSender struct {
	calls []string
	errs  []error // lỗi trả theo thứ tự từng lần gọi; hết thì thành công
}

func (f *fakeInvitationSender) SendInvitation(to, _, _, _ string) error {
	f.calls = append(f.calls, to)
	if len(f.errs) >= len(f.calls) {
		return f.errs[len(f.calls)-1]
	}
	return nil
}

type publishedRetry struct {
	routingKey string
	msg        InvitationSendMessage
}

type fakeInvitationPublisher struct {
	published []publishedRetry
	err       error
}

func (f *fakeInvitationPublisher) PublishConfirmed(_ context.Context, exchange, routingKey string, message interface{}) error {
	if f.err != nil {
		return f.err
	}
	if exchange != InvitationExchange {
		return errors.New("wrong exchange " + exchange)
	}
	f.published = append(f.published, publishedRetry{routingKey: routingKey, msg: message.(InvitationSendMessage)})
	return nil
}

type retryHarness struct {
	db     *gorm.DB
	w      *InvitationWorker
	sender *fakeInvitationSender
	pub    *fakeInvitationPublisher
	notif  *recordingInvitationNotifier
}

func newRetryHarness(t *testing.T) *retryHarness {
	t.Helper()
	storeErrorPause = time.Millisecond
	db := pgtest.IsolatedSchema(t, database.Migrate)
	h := &retryHarness{db: db, sender: &fakeInvitationSender{}, pub: &fakeInvitationPublisher{}, notif: &recordingInvitationNotifier{}}
	h.w = NewInvitationWorker(nil, nil, h.notif).WithEmailStore(repository.NewParentInvitationRepository(db))
	h.w.sender = h.sender
	h.w.publisher = h.pub
	return h
}

// seed tạo lời mời thật trong DB và trả message gửi tương ứng.
func (h *retryHarness) seed(t *testing.T, email string) InvitationSendMessage {
	t.Helper()
	tag := strings.ReplaceAll(uuid.NewString(), "-", "")[:10]
	student := model.User{Email: "stu-" + tag + "@40study.vn", PasswordHash: "x", UserName: "stu" + tag}
	if err := h.db.Create(&student).Error; err != nil {
		t.Fatal(err)
	}
	inv := model.ParentInvitation{
		StudentUserID: student.ID, InviteeEmail: email, Relationship: "parent",
		Status: model.ParentInvitationStatusInvited, TokenHash: "h" + tag, ExpiresAt: time.Now().Add(time.Hour),
	}
	if err := h.db.Create(&inv).Error; err != nil {
		t.Fatal(err)
	}
	return InvitationSendMessage{InvitationID: inv.ID, StudentID: student.ID, StudentName: "S", InviteeEmail: email, Relationship: "parent", Token: "tok"}
}

func (h *retryHarness) deliver(t *testing.T, msg InvitationSendMessage) error {
	t.Helper()
	data, _ := json.Marshal(msg)
	return h.w.handleSendInvitation(context.Background(), data)
}

// arrive mô phỏng bản retry tới sau khi delay queue giữ đủ lâu (hợp đồng thuê/lần thử kế tiếp đã qua).
func (h *retryHarness) arrive(t *testing.T, id uuid.UUID) {
	t.Helper()
	if err := h.db.Model(&model.ParentInvitation{}).Where("id = ?", id).Update("email_next_attempt_at", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
}

func (h *retryHarness) state(t *testing.T, id uuid.UUID) model.ParentInvitation {
	t.Helper()
	var inv model.ParentInvitation
	if err := h.db.First(&inv, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	return inv
}

func TestInvitationRetryDelay_ExponentialWithCap(t *testing.T) {
	want := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 10 * time.Minute, 10 * time.Minute, 10 * time.Minute}
	for i, w := range want {
		if got := invitationRetryDelay(i + 1); got != w {
			t.Errorf("attempt %d: delay %v, want %v", i+1, got, w)
		}
	}
	// Mỗi độ chờ dùng cho lần thử 1..max-1 phải có queue riêng (không trùng).
	seen := map[time.Duration]bool{}
	for _, d := range invitationRetryDelays() {
		if seen[d] {
			t.Errorf("delay queue %v khai báo hai lần", d)
		}
		seen[d] = true
	}
	for a := 1; a < invitationMaxEmailAttempts; a++ {
		if !seen[invitationRetryDelay(a)] {
			t.Errorf("attempt %d: không có delay queue cho %v", a, invitationRetryDelay(a))
		}
	}
}

// Lỗi 454 (tạm thời) không được Nack+requeue ngay: phải Ack, ghi lần thử kế tiếp và đẩy vào delay queue.
func TestInvitationWorker_TransientSMTPErrorSchedulesBackoffRetry(t *testing.T) {
	h := newRetryHarness(t)
	msg := h.seed(t, "parent@gmail.com")
	h.sender.errs = []error{&textproto.Error{Code: 454, Msg: "4.7.0 Too many login attempts"}}

	if err := h.deliver(t, msg); err != nil {
		t.Fatalf("lỗi tạm thời phải Ack (nil), got %v", err)
	}
	if len(h.pub.published) != 1 || h.pub.published[0].routingKey != invitationRetryKey(time.Minute) {
		t.Fatalf("published = %+v, want 1 message tới %s", h.pub.published, invitationRetryKey(time.Minute))
	}
	inv := h.state(t, msg.InvitationID)
	if inv.EmailStatus != model.InvitationEmailStatusPending || inv.EmailAttempts != 1 || inv.EmailNextAttemptAt == nil ||
		inv.EmailLastError == nil || !strings.Contains(*inv.EmailLastError, "454") {
		t.Errorf("state = status %s attempts %d next %v err %v", inv.EmailStatus, inv.EmailAttempts, inv.EmailNextAttemptAt, inv.EmailLastError)
	}
	if d := time.Until(*inv.EmailNextAttemptAt); d < 50*time.Second || d > time.Minute {
		t.Errorf("next attempt in %v, want ~1m", d)
	}
	if len(h.notif.types) != 0 {
		t.Errorf("không được báo 'đã gửi' khi email chưa đi: %v", h.notif.types)
	}
}

func TestInvitationWorker_BackoffGrowsThenGivesUpAfterMaxAttempts(t *testing.T) {
	h := newRetryHarness(t)
	msg := h.seed(t, "parent@gmail.com")
	for i := 0; i < invitationMaxEmailAttempts; i++ {
		h.sender.errs = append(h.sender.errs, &textproto.Error{Code: 454, Msg: "Too many login attempts"})
	}
	for i := 0; i < invitationMaxEmailAttempts; i++ {
		if i > 0 {
			h.arrive(t, msg.InvitationID)
		}
		if err := h.deliver(t, msg); err != nil {
			t.Fatalf("delivery %d: %v", i+1, err)
		}
	}
	var keys []string
	for _, p := range h.pub.published {
		keys = append(keys, p.routingKey)
	}
	wantKeys := []string{}
	for a := 1; a < invitationMaxEmailAttempts; a++ {
		wantKeys = append(wantKeys, invitationRetryKey(invitationRetryDelay(a)))
	}
	if strings.Join(keys, ",") != strings.Join(wantKeys, ",") {
		t.Errorf("retry keys = %v, want %v", keys, wantKeys)
	}
	inv := h.state(t, msg.InvitationID)
	if inv.EmailStatus != model.InvitationEmailStatusFailed || inv.EmailAttempts != invitationMaxEmailAttempts || inv.EmailNextAttemptAt != nil {
		t.Fatalf("state = status %s attempts %d next %v, want failed/%d/nil", inv.EmailStatus, inv.EmailAttempts, inv.EmailNextAttemptAt, invitationMaxEmailAttempts)
	}

	// Message còn sót (vd bản trùng) không được chạm SMTP thêm lần nào.
	before := len(h.sender.calls)
	if err := h.deliver(t, msg); err != nil || len(h.sender.calls) != before {
		t.Errorf("sau khi hỏng vẫn gửi: err=%v calls %d->%d", err, before, len(h.sender.calls))
	}
}

func TestInvitationWorker_PermanentSMTPErrorIsNotRetried(t *testing.T) {
	h := newRetryHarness(t)
	msg := h.seed(t, "nobody@gmail.com")
	h.sender.errs = []error{&textproto.Error{Code: 550, Msg: "5.1.1 no such user"}}

	if err := h.deliver(t, msg); err != nil {
		t.Fatal(err)
	}
	inv := h.state(t, msg.InvitationID)
	if inv.EmailStatus != model.InvitationEmailStatusFailed || inv.EmailLastError == nil || !strings.Contains(*inv.EmailLastError, "550") {
		t.Errorf("state = %s / %v, want failed with 550", inv.EmailStatus, inv.EmailLastError)
	}
	if len(h.pub.published) != 0 || len(h.sender.calls) != 1 {
		t.Errorf("published %d, smtp calls %d; want 0 and 1", len(h.pub.published), len(h.sender.calls))
	}
}

func TestInvitationWorker_ReservedDomainFailsWithoutContactingSMTP(t *testing.T) {
	for _, email := range []string{"qa10-inv@example.com", "a@mail.example.org", "a@foo.test", "a@x.invalid", "a@box.localhost"} {
		h := newRetryHarness(t)
		msg := h.seed(t, email)
		if err := h.deliver(t, msg); err != nil {
			t.Fatalf("%s: %v", email, err)
		}
		inv := h.state(t, msg.InvitationID)
		if inv.EmailStatus != model.InvitationEmailStatusFailed || inv.EmailAttempts != 0 {
			t.Errorf("%s: status %s attempts %d, want failed/0", email, inv.EmailStatus, inv.EmailAttempts)
		}
		if len(h.sender.calls) != 0 || len(h.pub.published) != 0 {
			t.Errorf("%s: smtp calls %d published %d, want 0/0", email, len(h.sender.calls), len(h.pub.published))
		}
	}
}

func TestInvitationWorker_SuccessMarksSentAndNotifiesOnce(t *testing.T) {
	h := newRetryHarness(t)
	msg := h.seed(t, "parent@gmail.com")
	if err := h.deliver(t, msg); err != nil {
		t.Fatal(err)
	}
	if err := h.deliver(t, msg); err != nil { // redelivery của broker
		t.Fatal(err)
	}
	inv := h.state(t, msg.InvitationID)
	if inv.EmailStatus != model.InvitationEmailStatusSent || inv.EmailAttempts != 1 {
		t.Errorf("state = %s attempts %d, want sent/1", inv.EmailStatus, inv.EmailAttempts)
	}
	if len(h.sender.calls) != 1 || len(h.notif.types) != 1 || h.notif.types[0] != model.NotificationTypeParentInvitationSent {
		t.Errorf("smtp calls %d notifications %v, want exactly one each", len(h.sender.calls), h.notif.types)
	}
}

func TestInvitationWorker_SkipsRevokedInvitationAndMissingRow(t *testing.T) {
	h := newRetryHarness(t)
	msg := h.seed(t, "parent@gmail.com")
	if err := h.db.Model(&model.ParentInvitation{}).Where("id = ?", msg.InvitationID).Update("status", model.ParentInvitationStatusRevoked).Error; err != nil {
		t.Fatal(err)
	}
	if err := h.deliver(t, msg); err != nil {
		t.Fatal(err)
	}
	gone := InvitationSendMessage{InvitationID: uuid.New(), InviteeEmail: "p@gmail.com"}
	if err := h.deliver(t, gone); err != nil {
		t.Fatal(err)
	}
	if len(h.sender.calls) != 0 {
		t.Errorf("gửi email cho lời mời đã huỷ/không tồn tại: %v", h.sender.calls)
	}
}

// Publish retry lỗi (broker/channel) là lỗi tạm thời: KHÔNG đánh dấu hỏng. Trả lỗi để message được requeue, nhả hợp
// đồng thuê để lần requeue claim lại được, và vòng này bị chặn bởi số lần thử.
func TestInvitationWorker_RetryPublishFailureRequeuesAndIsBoundedByAttempts(t *testing.T) {
	h := newRetryHarness(t)
	msg := h.seed(t, "parent@gmail.com")
	for i := 0; i < invitationMaxEmailAttempts; i++ {
		h.sender.errs = append(h.sender.errs, &textproto.Error{Code: 454})
	}
	h.pub.err = errors.New("channel closed")

	if err := h.deliver(t, msg); err == nil {
		t.Fatal("publish lỗi phải trả lỗi để requeue")
	}
	inv := h.state(t, msg.InvitationID)
	if inv.EmailStatus != model.InvitationEmailStatusPending || inv.EmailNextAttemptAt != nil || inv.EmailAttempts != 1 {
		t.Fatalf("state = %s attempts %d next %v, want pending/1/nil (nhả hợp đồng thuê)", inv.EmailStatus, inv.EmailAttempts, inv.EmailNextAttemptAt)
	}
	// Requeue liên tục: claim lại được mỗi lần, nhưng tới lần thử cuối thì đánh dấu hỏng và dừng.
	for i := 2; i <= invitationMaxEmailAttempts; i++ {
		_ = h.deliver(t, msg)
	}
	if inv := h.state(t, msg.InvitationID); inv.EmailStatus != model.InvitationEmailStatusFailed || inv.EmailAttempts != invitationMaxEmailAttempts {
		t.Errorf("state = %s attempts %d, want failed/%d", inv.EmailStatus, inv.EmailAttempts, invitationMaxEmailAttempts)
	}
	if len(h.sender.calls) != invitationMaxEmailAttempts {
		t.Errorf("smtp calls = %d, want %d (bounded)", len(h.sender.calls), invitationMaxEmailAttempts)
	}
}

// Hai bản của cùng lời mời tới liên tiếp (redeliver khi Ack hỏng / replica khác): chỉ một bản được gửi, bản kia bị
// hợp đồng thuê chặn nên không tạo thêm chuỗi retry song song.
func TestInvitationWorker_DuplicateCopyIsBlockedByLease(t *testing.T) {
	h := newRetryHarness(t)
	msg := h.seed(t, "parent@gmail.com")
	h.sender.errs = []error{&textproto.Error{Code: 454}}
	for i := 0; i < 2; i++ {
		if err := h.deliver(t, msg); err != nil {
			t.Fatal(err)
		}
	}
	if len(h.sender.calls) != 1 || len(h.pub.published) != 1 {
		t.Errorf("smtp calls %d, retries published %d; want 1 and 1", len(h.sender.calls), len(h.pub.published))
	}
	if inv := h.state(t, msg.InvitationID); inv.EmailAttempts != 1 {
		t.Errorf("attempts = %d, want 1", inv.EmailAttempts)
	}
}

func TestInvitationEmailLease_ShorterThanFirstRetryDelay(t *testing.T) {
	if invitationEmailLease+10*time.Second >= invitationRetryDelay(1) {
		t.Errorf("lease %v phải nhỏ hơn delay retry đầu %v (kể cả dung sai đồng hồ) để bản retry không bị chặn", invitationEmailLease, invitationRetryDelay(1))
	}
}

// Delay queue thật trên RabbitMQ: message vào retry queue phải quay lại hàng gửi sau đúng độ trễ (TTL cấp queue +
// dead-letter), không sớm hơn. Không có broker: Skip ở local, FAIL khi CI=true (như test RabbitMQ khác).
func TestRabbitMQService_DelayQueueDeadLettersBackToTarget(t *testing.T) {
	cfg := testRabbitConfig()
	probe, err := amqp.Dial(buildAMQPURL(cfg))
	if err != nil {
		msg := fmt.Sprintf("không kết nối được RabbitMQ %s:%s (%v)", cfg.RabbitMQHost, cfg.RabbitMQPort, err)
		if pgtest.MissingDBAction(os.Getenv("CI")) == "fail" {
			t.Fatalf("CI=true nhưng %s", msg)
		}
		t.Skip(msg + ": bỏ qua test tích hợp")
	}
	cleanupCh, err := probe.Channel()
	if err != nil {
		probe.Close()
		t.Fatal(err)
	}
	exchange := "test.delay." + uuid.NewString()[:8]
	target, delayQ, delayKey := exchange+".target", exchange+".delay", exchange+".delay.key"
	t.Cleanup(func() {
		_, _ = cleanupCh.QueueDelete(delayQ, false, false, false)
		_, _ = cleanupCh.QueueDelete(target, false, false, false)
		_ = cleanupCh.ExchangeDelete(exchange, false, false)
		_ = probe.Close()
	})

	svc, err := NewRabbitMQService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	if err := svc.SetupQueue(exchange, target, target); err != nil {
		t.Fatal(err)
	}
	const delay = 600 * time.Millisecond
	if err := svc.SetupDelayQueue(exchange, delayQ, delayKey, target, delay); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	got := make(chan time.Time, 1)
	if err := svc.ConsumeMessages(ctx, target, func(context.Context, []byte) error {
		got <- time.Now()
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	sent := time.Now()
	if err := svc.PublishConfirmed(ctx, exchange, delayKey, map[string]string{"k": "v"}); err != nil {
		t.Fatal(err)
	}
	select {
	case at := <-got:
		if at.Sub(sent) < delay-50*time.Millisecond {
			t.Errorf("message về sau %v, sớm hơn delay %v", at.Sub(sent), delay)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("message không được dead-letter về hàng đích")
	}
}

// PublishConfirmed phải báo lỗi khi message không route được vào queue nào (mandatory) — trước đây publish thường trả
// nil và message biến mất, trong khi bản gốc đã bị Ack.
func TestRabbitMQService_PublishConfirmedReportsUnroutable(t *testing.T) {
	cfg := testRabbitConfig()
	probe, err := amqp.Dial(buildAMQPURL(cfg))
	if err != nil {
		msg := fmt.Sprintf("không kết nối được RabbitMQ %s:%s (%v)", cfg.RabbitMQHost, cfg.RabbitMQPort, err)
		if pgtest.MissingDBAction(os.Getenv("CI")) == "fail" {
			t.Fatalf("CI=true nhưng %s", msg)
		}
		t.Skip(msg + ": bỏ qua test tích hợp")
	}
	cleanupCh, err := probe.Channel()
	if err != nil {
		probe.Close()
		t.Fatal(err)
	}
	exchange := "test.confirm." + uuid.NewString()[:8]
	queue := exchange + ".q"
	t.Cleanup(func() {
		_, _ = cleanupCh.QueueDelete(queue, false, false, false)
		_ = cleanupCh.ExchangeDelete(exchange, false, false)
		_ = probe.Close()
	})
	svc, err := NewRabbitMQService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	if err := svc.SetupQueue(exchange, queue, "routable"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := svc.PublishConfirmed(ctx, exchange, "routable", map[string]string{"k": "v"}); err != nil {
		t.Fatalf("routable publish: %v", err)
	}
	if err := svc.PublishConfirmed(ctx, exchange, "no-such-key", map[string]string{"k": "v"}); err == nil || !strings.Contains(err.Error(), "unroutable") {
		t.Fatalf("unroutable publish err = %v, want unroutable error", err)
	}
}

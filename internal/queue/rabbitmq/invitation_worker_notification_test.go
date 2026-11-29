package queue

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

type recordingInvitationNotifier struct {
	types []string
	err   error
}

func (r *recordingInvitationNotifier) SendNotification(req dto.CreateNotificationDTO) error {
	r.types = append(r.types, req.NotificationType)
	return r.err
}

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(prev) })
	return &buf
}

// Discord #4a: worker tạo thông báo parent_invitation_accepted/rejected nhưng các type này không có trong
// model.NotificationTypes (SSOT của CHECK chk_notifications_notification_type) nên DB từ chối INSERT. Gỡ các
// type khỏi NotificationTypes -> test ĐỎ.
func TestInvitationWorker_NotificationTypesNamTrongCheckConstraint(t *testing.T) {
	rec := &recordingInvitationNotifier{}
	w := NewInvitationWorker(nil, nil, rec)
	for _, action := range []string{"accepted", "rejected"} {
		data, _ := json.Marshal(InvitationEventMessage{InvitationID: uuid.New(), StudentID: uuid.New(), Action: action})
		if err := w.handleInvitationEvent(context.Background(), data); err != nil {
			t.Fatalf("%s: %v", action, err)
		}
	}
	// handleSendInvitation gửi email trước (cần SMTP) nên kiểm type của nó trực tiếp qua hằng số worker dùng.
	types := append(rec.types, model.NotificationTypeParentInvitationSent)
	if len(types) != 3 {
		t.Fatalf("worker gui %d thong bao, muon 2 (+1 sent)", len(rec.types))
	}
	for _, typ := range types {
		if !slices.Contains(model.NotificationTypes, typ) {
			t.Errorf("type %q khong nam trong model.NotificationTypes -> CHECK constraint tu choi INSERT", typ)
		}
		if len(typ) > 30 {
			t.Errorf("type %q dai hon varchar(30)", typ)
		}
	}
}

// Discord #4a: lỗi lưu thông báo trước đây bị bỏ qua hoàn toàn. Giờ phải được log (không trả lỗi để tránh
// requeue vô hạn + gửi lại email). Bỏ kiểm err trong notify -> log không có dòng FAILED, test ĐỎ.
func TestInvitationWorker_LoiLuuThongBaoDuocLog(t *testing.T) {
	buf := captureLog(t)
	w := NewInvitationWorker(nil, nil, &recordingInvitationNotifier{err: errors.New("violates check constraint")})
	data, _ := json.Marshal(InvitationEventMessage{InvitationID: uuid.New(), StudentID: uuid.New(), Action: "accepted"})
	if err := w.handleInvitationEvent(context.Background(), data); err != nil {
		t.Fatalf("khong duoc tra loi len consumer (requeue vo han): %v", err)
	}
	if !strings.Contains(buf.String(), "FAILED save notification") || !strings.Contains(buf.String(), "violates check constraint") {
		t.Errorf("loi luu thong bao khong duoc log: %q", buf.String())
	}
}

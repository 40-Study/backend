package service

// Tin mới và hội thoại mới phải tới được kênh cá nhân user:<id> của người nhận, không chỉ kênh conversation:<id>:
// client chưa mở (chưa đăng ký) hội thoại vẫn phải biết có tin mới. Người gửi/người tạo không nhận gói của chính
// mình; gói đầy đủ ở kênh hội thoại giữ nguyên. Postgres thật + hub thật.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/socket"
)

func TestConversation_TinMoiVaHoiThoaiMoiPhatLenKenhCaNhan_Postgres(t *testing.T) {
	db := isolatedAPISchema(t)
	ctx := context.Background()
	hub := socket.NewHub()
	go hub.Run()
	svc := NewConversationService(repository.NewConversationRepository(db), repository.NewConversationParticipantRepository(db),
		repository.NewMessageRepository(db), repository.NewMessageReactionRepository(db), socket.NewNotifier(hub),
		repository.NewEnrollmentRepository(db), repository.NewParentStudentRepository(db), repository.NewUserSystemRoleRepository(db))
	svc.SetFriendshipChecker(NewFriendshipService(repository.NewFriendshipRepository(db), repository.NewUserBlockRepository(db)))

	sender, recipient := guardUser(t, db, "pc-sender"), guardUser(t, db, "pc-recipient")
	guardFriendship(t, db, sender, recipient, model.FriendshipStatusAccepted)
	senderC, recipientC := onlineTestClient(t, hub, sender), onlineTestClient(t, hub, recipient)
	drainEvents(senderC, "")
	drainEvents(recipientC, "")

	// Hội thoại mới: người còn lại nhận conversation_created, người tạo thì không.
	conv, err := svc.CreateDirectConversation(ctx, sender, recipient)
	if err != nil {
		t.Fatalf("tạo DM: %v", err)
	}
	created := drainEvents(recipientC, socket.EventConversationCreated)
	if len(created) != 1 {
		t.Fatalf("người nhận phải có 1 conversation_created trên kênh cá nhân, nhận %d", len(created))
	}
	var cp socket.ConversationCreatedPayload
	if err := json.Unmarshal(created[0], &cp); err != nil || cp.ConversationID != conv.ID || cp.CreatedBy != sender || cp.Type != string(model.ConversationTypeDirect) {
		t.Errorf("payload conversation_created sai: %s err=%v", created[0], err)
	}
	if n := len(drainEvents(senderC, socket.EventConversationCreated)); n != 0 {
		t.Errorf("người tạo không được nhận conversation_created của chính mình, nhận %d", n)
	}
	// Mở lại DM đã có không phát lần nữa.
	if _, err := svc.CreateDirectConversation(ctx, recipient, sender); err != nil {
		t.Fatal(err)
	}
	if n := len(drainEvents(senderC, socket.EventConversationCreated)); n != 0 {
		t.Errorf("mở lại DM đã có không được phát conversation_created, nhận %d", n)
	}

	// Tin mới: người nhận CHƯA đăng ký conversation:<id> vẫn nhận gói nhẹ trên kênh cá nhân.
	long := strings.Repeat("ê", conversationPreviewRunes+20)
	msg, err := svc.SendMessage(ctx, sender, conv.ID, dto.SendMessageRequest{Content: &long})
	if err != nil {
		t.Fatalf("gửi tin: %v", err)
	}
	got := drainEvents(recipientC, socket.EventConversationNewMessage)
	if len(got) != 1 {
		t.Fatalf("người nhận phải có 1 conversation_new_message, nhận %d", len(got))
	}
	var mp socket.ConversationNewMessagePayload
	if err := json.Unmarshal(got[0], &mp); err != nil {
		t.Fatal(err)
	}
	if mp.ConversationID != conv.ID || mp.MessageID != msg.ID || mp.SenderID == nil || *mp.SenderID != sender || mp.SenderName == "" {
		t.Errorf("payload conversation_new_message sai: %s", got[0])
	}
	if want := strings.Repeat("ê", conversationPreviewRunes) + "…"; mp.Preview != want {
		t.Errorf("preview phải cắt còn %d ký tự + \"…\", nhận %d ký tự", conversationPreviewRunes, len([]rune(mp.Preview)))
	}
	if n := len(drainEvents(recipientC, socket.EventConversationMessage)); n != 0 {
		t.Errorf("gói đầy đủ conversation_message chỉ phát ở kênh hội thoại, người chưa đăng ký lại nhận %d", n)
	}
	if n := len(drainEvents(senderC, socket.EventConversationNewMessage)); n != 0 {
		t.Errorf("người gửi không được nhận conversation_new_message của chính mình, nhận %d", n)
	}

	// Người đã rời hội thoại không còn nhận.
	if err := db.Model(&model.ConversationParticipant{}).Where("conversation_id = ? AND user_id = ?", conv.ID, recipient).
		Update("left_at", db.NowFunc()).Error; err != nil {
		t.Fatal(err)
	}
	short := "chào"
	if _, err := svc.SendMessage(ctx, sender, conv.ID, dto.SendMessageRequest{Content: &short}); err != nil {
		t.Fatal(err)
	}
	if n := len(drainEvents(recipientC, socket.EventConversationNewMessage)); n != 0 {
		t.Errorf("người đã rời hội thoại vẫn nhận %d conversation_new_message", n)
	}
}

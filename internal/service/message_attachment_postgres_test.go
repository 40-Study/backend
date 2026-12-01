package service

// Tệp đính kèm tin nhắn: tải lên (giới hạn loại/kích thước, bucket private), gắn khi gửi trong cùng transaction (chỉ
// tệp chưa gắn của chính người gửi), presigned URL trên mọi đường đọc + gói realtime, dọn tệp mồ côi. Postgres thật +
// hub thật; MinIO thay bằng fakeAttachStore (cùng interface với storage.MinioClient).

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/socket"
)

var pngBytes = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00")

func TestMessageAttachments_TaiLenGuiDocVaRealtime_Postgres(t *testing.T) {
	db := isolatedAPISchema(t)
	ctx := context.Background()
	hub := socket.NewHub()
	go hub.Run()
	conv := NewConversationService(repository.NewConversationRepository(db), repository.NewConversationParticipantRepository(db),
		repository.NewMessageRepository(db), repository.NewMessageReactionRepository(db), socket.NewNotifier(hub),
		repository.NewEnrollmentRepository(db), repository.NewParentStudentRepository(db), repository.NewUserSystemRoleRepository(db))
	conv.SetFriendshipChecker(NewFriendshipService(repository.NewFriendshipRepository(db), repository.NewUserBlockRepository(db)))
	store := &fakeAttachStore{}
	att := NewMessageAttachmentService(repository.NewMessageUploadRepository(db), store, "private-bucket")
	conv.SetMessageAttachments(att)

	sender, recipient, outsider := guardUser(t, db, "att-s"), guardUser(t, db, "att-r"), guardUser(t, db, "att-o")
	guardFriendship(t, db, sender, recipient, model.FriendshipStatusAccepted)
	dm, err := conv.CreateDirectConversation(ctx, sender, recipient)
	if err != nil {
		t.Fatalf("tạo DM: %v", err)
	}

	// Loại/kích thước: HTML đội lốt .png và .exe bị từ chối, file quá 4 MB bị 413.
	if _, err := att.Upload(ctx, sender, multipartFile(t, "anh.png", []byte("<html><script>x</script></html>"))); err != ErrMessageAttachmentTypeNotAllowed {
		t.Fatalf("HTML đuôi .png phải bị từ chối, nhận %v", err)
	}
	big := multipartFile(t, "lon.pdf", pdfBytes)
	big.Size = MessageAttachmentMaxBytes + 1
	if _, err := att.Upload(ctx, sender, big); err != ErrAttachmentTooLarge {
		t.Fatalf("file quá lớn phải bị từ chối, nhận %v", err)
	}
	if len(store.puts) != 0 {
		t.Fatalf("file bị từ chối không được lên MinIO: %v", store.puts)
	}

	img, err := att.Upload(ctx, sender, multipartFile(t, `C:\anh\chup.png`, pngBytes))
	if err != nil {
		t.Fatalf("upload ảnh: %v", err)
	}
	doc, err := att.Upload(ctx, sender, multipartFile(t, "de-cuong.pdf", pdfBytes))
	if err != nil {
		t.Fatalf("upload pdf: %v", err)
	}
	if img.FileName != "chup.png" || img.MimeType != "image/png" || doc.MimeType != "application/pdf" {
		t.Fatalf("metadata upload sai: %+v %+v", img, doc)
	}
	if len(store.puts) != 2 || !strings.HasPrefix(store.puts[0], "private-bucket/message-attachments/"+sender.String()+"/") {
		t.Fatalf("object phải vào bucket private dưới thư mục của người tải lên: %v", store.puts)
	}
	otherUpload, err := att.Upload(ctx, outsider, multipartFile(t, "x.pdf", pdfBytes))
	if err != nil {
		t.Fatal(err)
	}

	// Tệp của người khác (hoặc id bịa) -> 404 ATTACHMENT_NOT_FOUND và KHÔNG có tin nào được tạo.
	for _, bad := range []uuid.UUID{otherUpload.UploadID, uuid.New()} {
		_, err := conv.SendMessage(ctx, sender, dm.ID, dto.SendMessageRequest{Attachments: []uuid.UUID{img.UploadID, bad}})
		if !errors.Is(err, ErrMessageAttachmentNotFound) {
			t.Fatalf("tệp không thuộc người gửi phải 404, nhận %v", err)
		}
	}
	var count int64
	db.Model(&model.Message{}).Where("conversation_id = ?", dm.ID).Count(&count)
	if count != 0 {
		t.Fatalf("gắn tệp lỗi thì không được tạo tin, có %d tin", count)
	}

	recipientC := onlineTestClient(t, hub, recipient)
	hub.SubscribeToChannel(recipientC, "conversation:"+dm.ID.String())
	drainEvents(recipientC, "")

	// Gửi tin chỉ có ảnh: type tự là IMAGE, có presigned URL + hạn.
	onlyImg, err := conv.SendMessage(ctx, sender, dm.ID, dto.SendMessageRequest{Attachments: []uuid.UUID{img.UploadID, img.UploadID}})
	if err != nil {
		t.Fatalf("gửi tin kèm ảnh: %v", err)
	}
	if onlyImg.Type != string(model.MessageTypeImage) || len(onlyImg.Attachments) != 1 {
		t.Fatalf("tin chỉ có ảnh phải type IMAGE, 1 tệp (id trùng gộp lại): %+v", onlyImg)
	}
	a := onlyImg.Attachments[0]
	if !strings.Contains(a.FileURL, "private-bucket/message-attachments/") || a.URLExpiresAt == nil || a.FileName != "chup.png" {
		t.Fatalf("tệp phải có presigned URL + url_expires_at: %+v", a)
	}

	// Gói realtime đầy đủ mang tệp; gói nhẹ ở kênh cá nhân báo số tệp.
	events := drainAllEvents(recipientC)
	full := events[socket.EventConversationMessage]
	if len(full) != 1 || !strings.Contains(string(full[0]), "message-attachments/") {
		t.Fatalf("conversation_message phải mang tệp đính kèm có URL, nhận %s", full)
	}
	light := events[socket.EventConversationNewMessage]
	var lp socket.ConversationNewMessagePayload
	if len(light) != 1 || json.Unmarshal(light[0], &lp) != nil || lp.AttachmentCount != 1 {
		t.Fatalf("conversation_new_message phải có attachment_count=1, nhận %s", light)
	}

	// Gửi lại cùng upload -> 409.
	if _, err := conv.SendMessage(ctx, sender, dm.ID, dto.SendMessageRequest{Attachments: []uuid.UUID{img.UploadID}}); !errors.Is(err, ErrMessageAttachmentUsed) {
		t.Fatalf("upload đã gắn phải 409, nhận %v", err)
	}
	// Có tệp không phải ảnh -> FILE; nội dung đi kèm vẫn giữ.
	text := "Đề cương đây"
	withDoc, err := conv.SendMessage(ctx, sender, dm.ID, dto.SendMessageRequest{Content: &text, Attachments: []uuid.UUID{doc.UploadID}})
	if err != nil || withDoc.Type != string(model.MessageTypeFile) || withDoc.Content == nil || *withDoc.Content != text {
		t.Fatalf("tin kèm pdf phải type FILE và giữ nội dung: %+v err=%v", withDoc, err)
	}

	// Người nhận đọc danh sách: mọi tệp có URL mới; người ngoài không đọc được hội thoại.
	list, err := conv.ListMessages(ctx, recipient, dm.ID, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	urls := 0
	for _, m := range list.Messages {
		for _, x := range m.Attachments {
			if strings.Contains(x.FileURL, "message-attachments/") && x.URLExpiresAt != nil {
				urls++
			}
		}
	}
	if urls != 2 {
		t.Fatalf("danh sách tin phải có 2 tệp kèm presigned URL, có %d", urls)
	}
	if _, err := conv.ListMessages(ctx, outsider, dm.ID, 1, 20); !errors.Is(err, ErrNotParticipant) {
		t.Fatalf("người ngoài hội thoại không được đọc tin (và URL tệp), nhận %v", err)
	}
	found, err := conv.SearchMessages(ctx, recipient, "Đề cương", &dm.ID, 1, 20)
	if err != nil || len(found.Messages) != 1 || len(found.Messages[0].Attachments) != 1 || found.Messages[0].Attachments[0].URLExpiresAt == nil {
		t.Fatalf("tìm tin phải trả tệp kèm presigned URL: %+v err=%v", found, err)
	}

	var stored model.MessageUpload
	if err := db.First(&stored, "id = ?", img.UploadID).Error; err != nil || stored.AttachedAt == nil || stored.MessageID == nil || *stored.MessageID != onlyImg.ID {
		t.Fatalf("upload phải ghi đã gắn vào tin: %+v err=%v", stored, err)
	}
}

func TestMessageAttachments_DonTepKhongGui_Postgres(t *testing.T) {
	db := isolatedAPISchema(t)
	ctx := context.Background()
	store := &fakeAttachStore{}
	repo := repository.NewMessageUploadRepository(db)
	att := NewMessageAttachmentService(repo, store, "private-bucket")
	owner := guardUser(t, db, "att-clean")

	now := time.Now()
	mk := func(key string, age time.Duration, attached bool) uuid.UUID {
		u := model.MessageUpload{UploaderID: owner, ObjectKey: key, FileName: key, MimeType: "application/pdf", FileSize: 1}
		u.CreatedAt = now.Add(-age)
		if attached {
			at := now
			u.AttachedAt = &at
		}
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	stale := mk("old-unattached", 25*time.Hour, false)
	fresh := mk("fresh-unattached", time.Hour, false)
	sent := mk("old-attached", 48*time.Hour, true)

	n, err := att.CleanupStale(ctx)
	if err != nil || n != 1 {
		t.Fatalf("phải dọn đúng 1 tệp mồ côi quá 24h, dọn %d err=%v", n, err)
	}
	if len(store.deletes) != 1 || store.deletes[0] != "private-bucket/old-unattached" {
		t.Fatalf("phải xoá object của tệp mồ côi: %v", store.deletes)
	}
	var left []uuid.UUID
	db.Model(&model.MessageUpload{}).Pluck("id", &left)
	if len(left) != 2 || contains(left, stale) || !contains(left, fresh) || !contains(left, sent) {
		t.Fatalf("chỉ tệp mồ côi quá hạn bị xoá, còn %v", left)
	}
}

// drainAllEvents lấy hết gói đang chờ, gom payload theo tên sự kiện (drainEvents bỏ mất các sự kiện khác).
func drainAllEvents(c *socket.Client) map[string][]json.RawMessage {
	out := map[string][]json.RawMessage{}
	for {
		select {
		case raw := <-c.Send:
			var m struct {
				Event   string          `json:"event"`
				Payload json.RawMessage `json:"payload"`
			}
			if json.Unmarshal(raw, &m) == nil {
				out[m.Event] = append(out[m.Event], m.Payload)
			}
		default:
			return out
		}
	}
}

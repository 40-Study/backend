package service

// Hạn mức tải tệp đính kèm (số tệp chờ gửi, byte mỗi 24 giờ, chốt trong transaction kể cả khi tải song song) và job
// dọn mở rộng cho tệp của tin/hội thoại đã xoá. Postgres thật; MinIO là fakeAttachStore.

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func wantQuotaReason(t *testing.T, err error, reason string) {
	t.Helper()
	var known *apperr.KnownError
	if !errors.As(err, &known) || known.Status != 429 || known.Code != MessageUploadQuotaCode || known.Fields["reason"] != reason {
		t.Fatalf("muốn 429 %s reason=%s, nhận %v (%+v)", MessageUploadQuotaCode, reason, err, known)
	}
}

func TestMessageUploadQuota_SoTepChoGuiVaByteMoiNgay_Postgres(t *testing.T) {
	db := isolatedAPISchema(t)
	ctx := context.Background()
	store := &fakeAttachStore{}
	att := NewMessageAttachmentService(repository.NewMessageUploadRepository(db), store, "private-bucket")
	att.SetQuota(2, 1<<20)
	user := guardUser(t, db, "quota")

	for i := 0; i < 2; i++ {
		if _, err := att.Upload(ctx, user, multipartFile(t, "a.pdf", pdfBytes)); err != nil {
			t.Fatalf("lần %d trong hạn mức: %v", i+1, err)
		}
	}
	puts := len(store.puts)
	_, err := att.Upload(ctx, user, multipartFile(t, "c.pdf", pdfBytes))
	wantQuotaReason(t, err, "pending")
	if len(store.puts) != puts {
		t.Fatal("hết hạn mức thì không được đẩy object lên MinIO")
	}

	// Tệp đã gửi không còn tính là "chờ gửi": gắn một tệp thì tải tiếp được.
	var first model.MessageUpload
	if err := db.Where("uploader_id = ?", user).Order("created_at").First(&first).Error; err != nil {
		t.Fatal(err)
	}
	db.Model(&model.MessageUpload{}).Where("id = ?", first.ID).Update("attached_at", time.Now())
	var pending int64
	db.Model(&model.MessageUpload{}).Where("uploader_id = ? AND attached_at IS NULL", user).Count(&pending)
	if pending != 1 {
		t.Fatalf("chuẩn bị: muốn 1 tệp chờ, có %d", pending)
	}
	if _, err := att.Upload(ctx, user, multipartFile(t, "d.pdf", pdfBytes)); err != nil {
		t.Fatalf("tệp đã gửi không được tính vào số tệp chờ: %v", err)
	}

	// Byte mỗi 24 giờ: người khác, hạn mức vừa đủ hai tệp.
	other := guardUser(t, db, "quota-bytes")
	att.SetQuota(100, int64(2*len(pdfBytes)))
	for i := 0; i < 2; i++ {
		if _, err := att.Upload(ctx, other, multipartFile(t, "x.pdf", pdfBytes)); err != nil {
			t.Fatalf("byte trong hạn mức lần %d: %v", i+1, err)
		}
	}
	_, err = att.Upload(ctx, other, multipartFile(t, "y.pdf", pdfBytes))
	wantQuotaReason(t, err, "daily_bytes")
}

// Tải song song: hạn mức chốt trong transaction (khoá theo người) nên không lọt quá maxPending.
func TestMessageUploadQuota_SongSongKhongLotQuaHanMuc_Postgres(t *testing.T) {
	db := isolatedAPISchema(t)
	repo := repository.NewMessageUploadRepository(db)
	user := guardUser(t, db, "quota-race")
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, limited := 0, 0
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			u := &model.MessageUpload{UploaderID: user, ObjectKey: uuid.NewString(), FileName: "f", MimeType: "application/pdf", FileSize: 1}
			err := repo.CreateWithinQuota(context.Background(), u, 2, 1<<20, time.Now().Add(-messageUploadQuotaWindow))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				ok++
			case errors.Is(err, repository.ErrMessageUploadPendingLimit):
				limited++
			default:
				t.Errorf("lỗi lạ: %v", err)
			}
		}()
	}
	wg.Wait()
	if ok != 2 || limited != 4 {
		t.Fatalf("6 lần song song với hạn mức 2: muốn 2 thành công 4 bị chặn, nhận %d/%d", ok, limited)
	}
}

// Xoá tin hoặc xoá nhóm (xoá mềm hội thoại): lượt dọn kế tiếp xoá object + dòng upload; tin còn sống giữ nguyên.
func TestMessageAttachments_DonTepCuaTinVaHoiThoaiDaXoa_Postgres(t *testing.T) {
	db := isolatedAPISchema(t)
	ctx := context.Background()
	conv := newConversationServiceWithFriends(db)
	store := &fakeAttachStore{}
	att := NewMessageAttachmentService(repository.NewMessageUploadRepository(db), store, "private-bucket")
	conv.SetMessageAttachments(att)

	a, b := guardUser(t, db, "del-a"), guardUser(t, db, "del-b")
	guardFriendship(t, db, a, b, model.FriendshipStatusAccepted)
	dm, err := conv.CreateDirectConversation(ctx, a, b)
	if err != nil {
		t.Fatal(err)
	}
	send := func(convID uuid.UUID) (*dto.MessageResponse, string) {
		up, err := att.Upload(ctx, a, multipartFile(t, "f.pdf", pdfBytes))
		if err != nil {
			t.Fatal(err)
		}
		msg, err := conv.SendMessage(ctx, a, convID, dto.SendMessageRequest{Attachments: []uuid.UUID{up.UploadID}})
		if err != nil {
			t.Fatal(err)
		}
		var key string
		db.Model(&model.MessageUpload{}).Where("id = ?", up.UploadID).Pluck("object_key", &key)
		return msg, key
	}
	kept, keptKey := send(dm.ID)
	deleted, deletedKey := send(dm.ID)
	if err := conv.DeleteMessage(ctx, a, dm.ID, deleted.ID); err != nil {
		t.Fatalf("xoá tin: %v", err)
	}
	if len(store.deletes) != 0 {
		t.Fatal("xoá tin không được gọi MinIO đồng bộ")
	}

	// Hội thoại thứ hai (nhóm) bị xoá mềm như khi xoá nhóm.
	group := model.Conversation{Type: model.ConversationTypeGroup}
	if err := db.Create(&group).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ConversationParticipant{ConversationID: group.ID, UserID: a}).Error; err != nil {
		t.Fatal(err)
	}
	_, groupKey := send(group.ID)
	if err := db.Delete(&model.Conversation{}, "id = ?", group.ID).Error; err != nil {
		t.Fatal(err)
	}

	n, err := att.CleanupStale(ctx)
	if err != nil || n != 2 {
		t.Fatalf("phải dọn 2 tệp (tin đã xoá + hội thoại đã xoá), dọn %d err=%v", n, err)
	}
	gone := map[string]bool{}
	for _, d := range store.deletes {
		gone[d] = true
	}
	if !gone["private-bucket/"+deletedKey] || !gone["private-bucket/"+groupKey] || gone["private-bucket/"+keptKey] {
		t.Fatalf("object bị xoá sai: %v", store.deletes)
	}
	var left int64
	db.Model(&model.MessageUpload{}).Where("message_id = ?", kept.ID).Count(&left)
	if left != 1 {
		t.Fatal("tệp của tin còn sống phải giữ nguyên")
	}
	if n, _ := att.CleanupStale(ctx); n != 0 {
		t.Fatalf("lượt dọn sau không còn gì, dọn %d", n)
	}
}

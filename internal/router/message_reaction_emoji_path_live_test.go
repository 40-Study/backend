package router

// DELETE /conversations/:id/messages/:messageId/reactions/:emoji với emoji đã mã hoá phần trăm trên đường dẫn
// (cách client chuẩn gửi ký tự ngoài ASCII) phải gỡ đúng reaction. Fiber không giải mã tham số đường dẫn nên
// trước đây "%F0%9F%91%8D" không khớp "👍": API trả 200 nhưng reaction vẫn còn. Route thật + Postgres thật.

import (
	"context"
	"io"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/constants"
	"study.com/v1/internal/database"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
	"study.com/v1/internal/socket"
	"study.com/v1/internal/testutil/pgtest"
	"study.com/v1/internal/utils"
)

func TestMessageRoutes_RemoveReaction_EmojiMaHoaTrenDuongDan(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	cfg := &config.Config{JWTSecret: "msg-emoji-secret", JWTAccessExpiration: 15 * time.Minute, JWTRefreshExpiration: 7 * 24 * time.Hour}

	u := model.User{Email: "emoji-" + uuid.NewString()[:6] + "@40study.test", PasswordHash: "x", UserName: "emoji" + uuid.NewString()[:6], IsActive: true}
	if err := db.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	if err := rdb.Set(context.Background(), constants.KeyUserVersion(u.ID.String()), 1, 0).Err(); err != nil {
		t.Fatal(err)
	}
	tok, _, err := utils.GenerateTokens(cfg, u.ID, uuid.New(), "STUDENT", nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	g := model.Group{Name: "Emoji route", Slug: "emoji-" + uuid.NewString(), CreatedBy: u.ID, Privacy: model.GroupPrivacyPublic, MaxMembers: 10}
	if err := db.Create(&g).Error; err != nil {
		t.Fatal(err)
	}
	conv := model.Conversation{Type: model.ConversationTypeGroup, GroupID: &g.ID}
	if err := db.Create(&conv).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ConversationParticipant{ConversationID: conv.ID, UserID: u.ID}).Error; err != nil {
		t.Fatal(err)
	}
	text := "tin có reaction"
	msg := model.Message{ConversationID: conv.ID, SenderID: &u.ID, Type: model.MessageTypeText, Content: &text, Status: model.MessageStatusSent}
	if err := db.Create(&msg).Error; err != nil {
		t.Fatal(err)
	}

	convSvc := service.NewConversationService(
		repository.NewConversationRepository(db), repository.NewConversationParticipantRepository(db),
		repository.NewMessageRepository(db), repository.NewMessageReactionRepository(db), socket.NewNotifier(socket.NewHub()),
		repository.NewEnrollmentRepository(db), repository.NewParentStudentRepository(db), repository.NewUserSystemRoleRepository(db))
	app := fiber.New()
	SetupMessageRoutes(app.Group("/api"), cfg, handler.NewMessageHandler(convSvc), rdb)

	do := func(method, path, body string) (int, string) {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tok)
		res, err := app.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(raw)
	}
	reactions := func(emoji string) int64 {
		var n int64
		db.Model(&model.MessageReaction{}).Where("message_id = ? AND user_id = ? AND emoji = ?", msg.ID, u.ID, emoji).Count(&n)
		return n
	}

	base := "/api/conversations/" + conv.ID.String() + "/messages/" + msg.ID.String() + "/reactions"
	for _, emoji := range []string{"👍", "❤️"} {
		if st, raw := do("POST", base, `{"emoji":"`+emoji+`"}`); st >= 300 {
			t.Fatalf("thêm reaction %s: %d %s", emoji, st, raw)
		}
		if reactions(emoji) != 1 {
			t.Fatalf("tiền điều kiện: reaction %s phải có trong DB", emoji)
		}
		if st, raw := do("DELETE", base+"/"+url.PathEscape(emoji), ""); st != 200 {
			t.Fatalf("gỡ reaction %s: %d %s", emoji, st, raw)
		}
		if n := reactions(emoji); n != 0 {
			t.Errorf("DELETE với emoji mã hoá %q trả 200 nhưng reaction %s vẫn còn (%d dòng)", url.PathEscape(emoji), emoji, n)
		}
	}
}

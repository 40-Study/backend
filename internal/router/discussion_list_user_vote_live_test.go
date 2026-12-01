package router

// GET /api/discussions (danh sách) trên Postgres THẬT + AuthMiddleware THẬT (miniredis): người đăng nhập nhận user_vote của
// mình trên từng bài như route chi tiết; khách vẫn xem được (không user_vote); token hỏng bị 401 như route chi tiết. Trước
// khi route gắn OptionalAuth, handler không bao giờ biết người xem nên user_vote luôn vắng.

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/constants"
	"study.com/v1/internal/database"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
	"study.com/v1/internal/testutil/pgtest"
	"study.com/v1/internal/utils"
)

func TestDiscussionListRoute_TraUserVoteChoNguoiDangNhap(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	cfg := &config.Config{JWTSecret: "discussion-list-vote-secret", JWTAccessExpiration: 15 * time.Minute, JWTRefreshExpiration: time.Hour}
	ctx := context.Background()

	mkUser := func(name string) (model.User, string) {
		u := model.User{Email: name + "-" + uuid.NewString()[:6] + "@40study.test", PasswordHash: "x", UserName: name + uuid.NewString()[:6], IsActive: true}
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		if err := rdb.Set(ctx, constants.KeyUserVersion(u.ID.String()), 1, 0).Err(); err != nil {
			t.Fatal(err)
		}
		tok, _, err := utils.GenerateTokens(cfg, u.ID, uuid.New(), "STUDENT", nil, 1)
		if err != nil {
			t.Fatal(err)
		}
		return u, tok
	}
	author, _ := mkUser("author")
	voter, voterTok := mkUser("voter")
	_, bystanderTok := mkUser("bystander")

	svc := service.NewDiscussionService(repository.NewDiscussionRepository(db), repository.NewEnrollmentRepository(db))
	post, err := svc.CreatePost(ctx, author.ID, dto.CreateForumPostDTO{Title: "Bai co vote", Content: "noi dung", Category: "qna"})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.VoteDiscussion(ctx, post.ID, voter.ID, "upvote"); err != nil {
		t.Fatal(err)
	}

	app := fiber.New()
	SetupDiscussionRoutes(app.Group("/api"), cfg, handler.NewDiscussionHandler(svc), rdb)
	list := func(token string) (int, map[uuid.UUID]*string) {
		req := httptest.NewRequest("GET", "/api/discussions", nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != fiber.StatusOK {
			return resp.StatusCode, nil
		}
		var out struct {
			Data dto.ForumPostListResponseDTO `json:"data"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("body %s: %v", body, err)
		}
		votes := map[uuid.UUID]*string{}
		for _, p := range out.Data.Posts {
			votes[p.ID] = p.UserVote
		}
		return resp.StatusCode, votes
	}

	if code, votes := list(voterTok); code != 200 || votes[post.ID] == nil || *votes[post.ID] != "upvote" {
		t.Fatalf("người đã vote: status=%d user_vote=%v, muốn 200 và \"upvote\"", code, votes[post.ID])
	}
	if code, votes := list(bystanderTok); code != 200 || votes[post.ID] != nil {
		t.Fatalf("người chưa vote: status=%d user_vote=%v, muốn 200 và không có user_vote", code, votes[post.ID])
	}
	if code, votes := list(""); code != 200 || votes[post.ID] != nil {
		t.Fatalf("khách: status=%d user_vote=%v, muốn 200 và không có user_vote", code, votes[post.ID])
	}
	if code, _ := list("token-hong"); code != fiber.StatusUnauthorized {
		t.Fatalf("token hỏng: status=%d, muốn 401 như route chi tiết", code)
	}
}

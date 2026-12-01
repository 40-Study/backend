package router

// Tên tác giả trên route THẬT (Postgres + AuthMiddleware/OptionalAuth thật qua miniredis): người xem lấy từ token, không từ
// query. Tác giả chọn ẩn danh: khách và người khác thấy nhãn ẩn danh (kể cả khi gửi ?user_id=<id tác giả> ở danh sách đánh
// giá); chính tác giả có token thấy tên thật của mình. Token hỏng ở danh sách đánh giá: 401 (OptionalAuth).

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

func TestAuthorNamePrivacyRoutes_NguoiXemTuTokenKhongTuQuery(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	cfg := &config.Config{JWTSecret: "author-privacy-route-secret", JWTAccessExpiration: 15 * time.Minute, JWTRefreshExpiration: time.Hour}
	ctx := context.Background()

	mkUser := func(name string) (model.User, string) {
		full := "Ho Ten " + name
		u := model.User{Email: name + "-" + uuid.NewString()[:6] + "@40study.test", PasswordHash: "x", UserName: name + uuid.NewString()[:6], FullName: &full, IsActive: true}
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
	anon, anonTok := mkUser("anon")
	_, otherTok := mkUser("other")
	owner, _ := mkUser("owner")
	if err := db.Create(&model.UserPreference{UserID: anon.ID, LeaderboardDisplay: "anonymous"}).Error; err != nil {
		t.Fatal(err)
	}
	course := model.Course{InstructorID: owner.ID, Title: "Khoa", Slug: "khoa-" + uuid.NewString()[:8], Status: model.CourseStatusPublished}
	if err := db.Create(&course).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Enrollment{UserID: anon.ID, CourseID: course.ID, EnrolledAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}

	prefs := repository.NewUserPreferenceRepository(db)
	reviewSvc := service.NewReviewService(repository.NewReviewRepository(db), repository.NewCourseRepository(db), repository.NewEnrollmentRepository(db), nil)
	reviewSvc.SetAuthorDisplayReader(prefs)
	discussionSvc := service.NewDiscussionService(repository.NewDiscussionRepository(db), repository.NewEnrollmentRepository(db))
	discussionSvc.SetAuthorDisplayReader(prefs)
	if _, err := reviewSvc.CreateReview(ctx, anon.ID, course.ID, dto.CreateReviewDTO{Rating: 4}); err != nil {
		t.Fatal(err)
	}
	if _, err := discussionSvc.CreatePost(ctx, anon.ID, dto.CreateForumPostDTO{Title: "Bai an danh", Content: "x", Category: "qna"}); err != nil {
		t.Fatal(err)
	}

	app := fiber.New()
	api := app.Group("/api")
	SetupReviewRoutes(api, cfg, handler.NewReviewHandler(reviewSvc), rdb)
	SetupDiscussionRoutes(api, cfg, handler.NewDiscussionHandler(discussionSvc), rdb)
	get := func(path, token string) (int, []byte) {
		req := httptest.NewRequest("GET", path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, body
	}
	reviewAuthor := func(path, token string) (int, dto.ReviewResponseDTO) {
		code, body := get(path, token)
		var out struct {
			Data dto.ReviewListDTO `json:"data"`
		}
		if code == 200 {
			if err := json.Unmarshal(body, &out); err != nil || len(out.Data.Data) != 1 {
				t.Fatalf("%s: body %s err %v", path, body, err)
			}
			return code, out.Data.Data[0]
		}
		return code, dto.ReviewResponseDTO{}
	}
	postAuthor := func(token string) dto.ForumPostResponseDTO {
		code, body := get("/api/discussions", token)
		var out struct {
			Data dto.ForumPostListResponseDTO `json:"data"`
		}
		if code != 200 || json.Unmarshal(body, &out) != nil || len(out.Data.Posts) != 1 {
			t.Fatalf("GET /discussions: %d %s", code, body)
		}
		return out.Data.Posts[0]
	}

	reviews := "/api/courses/" + course.ID.String() + "/reviews"
	for name, c := range map[string]struct{ path, token string }{
		"khách":                     {reviews, ""},
		"khách gửi user_id tác giả": {reviews + "?user_id=" + anon.ID.String(), ""},
		"người khác":                {reviews, otherTok},
	} {
		code, r := reviewAuthor(c.path, c.token)
		if code != 200 || r.UserName != service.AnonymousLearnerLabel || r.UserID != uuid.Nil || r.AvatarURL != nil {
			t.Errorf("đánh giá/%s: %d %+v, muốn nhãn ẩn danh và user_id rỗng", name, code, r)
		}
	}
	if code, r := reviewAuthor(reviews, anonTok); code != 200 || r.UserName != *anon.FullName || r.UserID != anon.ID {
		t.Errorf("đánh giá/chính tác giả: %d %+v, muốn tên thật của mình", code, r)
	}
	if code, _ := get(reviews, "token-hong"); code != fiber.StatusUnauthorized {
		t.Errorf("đánh giá/token hỏng: %d, muốn 401", code)
	}

	if p := postAuthor(""); p.AuthorName != service.AnonymousLearnerLabel || p.AuthorID != uuid.Nil {
		t.Errorf("diễn đàn/khách: %+v, muốn nhãn ẩn danh", p)
	}
	if p := postAuthor(otherTok); p.AuthorName != service.AnonymousLearnerLabel || p.AuthorID != uuid.Nil {
		t.Errorf("diễn đàn/người khác: %+v, muốn nhãn ẩn danh", p)
	}
	if p := postAuthor(anonTok); p.AuthorName != *anon.FullName || p.AuthorID != anon.ID {
		t.Errorf("diễn đàn/chính tác giả: %+v, muốn tên thật của mình", p)
	}
}

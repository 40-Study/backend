package router

// GET /courses/:courseId/reviews: user_reaction là reaction của NGƯỜI XEM lấy từ token (OptionalAuth), không từ
// ?user_id= — trước đây ai cũng xem được người khác đã thả reaction gì bằng cách gửi id của họ. Route thật +
// ReviewService thật + Postgres thật.

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/config"
	"study.com/v1/internal/constants"
	"study.com/v1/internal/database"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
	"study.com/v1/internal/testutil/pgtest"
	"study.com/v1/internal/utils"
)

func TestReviewList_UserReactionTheoTokenKhongTheoQuery(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	cfg := &config.Config{JWTSecret: "review-viewer-secret", JWTAccessExpiration: 15 * time.Minute, JWTRefreshExpiration: time.Hour}

	mkUser := func(tag string) model.User {
		u := model.User{Email: tag + uuid.NewString()[:6] + "@40study.test", PasswordHash: "x", UserName: tag + uuid.NewString()[:6], IsActive: true}
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		return u
	}
	teacher, author, reactor := mkUser("rvt"), mkUser("rva"), mkUser("rvr")
	course := model.Course{InstructorID: teacher.ID, Title: "Khoá review", Slug: "rv-" + uuid.NewString(), Price: decimal.NewFromInt(1)}
	if err := db.Create(&course).Error; err != nil {
		t.Fatal(err)
	}
	review := model.Review{UserID: author.ID, CourseID: course.ID, Rating: 5}
	if err := db.Create(&review).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ReviewReaction{ReviewID: review.ID, UserID: reactor.ID, ReactionType: "helpful"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := rdb.Set(context.Background(), constants.KeyUserVersion(reactor.ID.String()), 1, 0).Err(); err != nil {
		t.Fatal(err)
	}
	reactorTok, _, err := utils.GenerateTokens(cfg, reactor.ID, uuid.New(), "STUDENT", nil, 1)
	if err != nil {
		t.Fatal(err)
	}

	app := fiber.New()
	svc := service.NewReviewService(repository.NewReviewRepository(db), repository.NewCourseRepository(db), repository.NewEnrollmentRepository(db), nil)
	SetupReviewRoutes(app.Group("/api"), cfg, handler.NewReviewHandler(svc), rdb)

	get := func(query, bearer string) *string {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/courses/"+course.ID.String()+"/reviews"+query, nil)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		res, err := app.Test(req, -1)
		if err != nil || res.StatusCode != 200 {
			t.Fatalf("GET reviews%s: status=%v err=%v", query, res.StatusCode, err)
		}
		var body struct {
			Data struct {
				Data []struct {
					UserReaction *string `json:"user_reaction"`
				} `json:"data"`
			} `json:"data"`
		}
		if err := json.NewDecoder(res.Body).Decode(&body); err != nil || len(body.Data.Data) != 1 {
			t.Fatalf("body sai: %+v err=%v", body, err)
		}
		return body.Data.Data[0].UserReaction
	}

	if r := get("?user_id="+reactor.ID.String(), ""); r != nil {
		t.Fatalf("khách gửi ?user_id= của người khác không được thấy reaction của họ, nhận %q", *r)
	}
	if r := get("", reactorTok); r == nil || *r != "helpful" {
		t.Fatalf("người xem đăng nhập phải thấy reaction của chính mình, nhận %v", r)
	}
	if r := get("?user_id="+author.ID.String(), reactorTok); r == nil || *r != "helpful" {
		t.Fatalf("?user_id= không được đổi người xem đã xác thực, nhận %v", r)
	}
}

package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

// SetupDiscoveryRoutes: các route khám phá công khai, bổ sung cho tìm khoá học ở GET /courses và trang giảng viên ở
// GET /teachers/:id/public-profile.
//   - GET /search/lessons, GET /search/quizzes: tìm bài học / quiz trong khoá published (không cần token).
//   - GET /teachers/:id/reviews: đánh giá mọi khoá published của giảng viên. OptionalAuth như GET /courses/:courseId/reviews
//     để chính tác giả và admin thấy tên thật; hai đoạn sau /teachers nên không đụng /teachers/:id.
func SetupDiscoveryRoutes(api fiber.Router, cfg *config.Config, rdb *redis.Client, search *handler.ContentSearchHandler, teacherReviews *handler.TeacherReviewHandler) {
	api.Get("/search/lessons", search.SearchLessons)
	api.Get("/search/quizzes", search.SearchQuizzes)
	api.Get("/teachers/:id/reviews", middleware.OptionalAuth(cfg, rdb), teacherReviews.List)
}

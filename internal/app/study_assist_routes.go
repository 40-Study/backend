package app

import (
	"context"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
)

func registerStudyAssistRoutes(app *fiber.App, res *Resources, repos *Repositories, services *Services, permissions *middleware.PermissionChecker) {
	learning := service.NewLearningSessionService(repository.NewLearningSessionRepository(res.DB), repos.Lesson, repos.Enrollment, repos.Course, services.Enrollment, services.ParentChild)
	access := func(ctx context.Context, scope service.StudyScope, user uuid.UUID, admin, generate bool) (bool, error) {
		if scope.LessonID != "" {
			id, _ := uuid.Parse(scope.LessonID)
			return learning.AuthorizeStudyLesson(ctx, id, user, admin)
		}
		id, _ := uuid.Parse(scope.SessionID)
		room, err := services.Livestream.GetByID(ctx, user, admin, id)
		if err != nil {
			return false, err
		}
		host := room.HostID == user
		if generate && !host {
			return false, apperr.ForbiddenCode("STUDY_HOST_ONLY", "Chỉ giáo viên chủ phòng được tạo câu hỏi live.")
		}
		return host, nil
	}
	resolveLessonID := func(ctx context.Context, scope service.StudyScope) string {
		if scope.LessonID != "" {
			return scope.LessonID
		}
		id, err := uuid.Parse(scope.SessionID)
		if err != nil || res.DB == nil {
			return ""
		}
		var session model.LivestreamSession
		if err := res.DB.WithContext(ctx).Select("lesson_content_id").Where("id = ?", id).First(&session).Error; err != nil || session.LessonContentID == nil {
			return ""
		}
		var content model.LessonContent
		if err := res.DB.WithContext(ctx).Select("lesson_id").Where("id = ?", *session.LessonContentID).First(&content).Error; err != nil || content.LessonID == uuid.Nil {
			return ""
		}
		return content.LessonID.String()
	}
	h := handler.NewStudyAssistHandler(service.NewStudyAssistService(res.Config, res.Redis), access, permissions).WithLessonResolver(resolveLessonID)
	h.WithNames(func(ctx context.Context, ids []string) map[string]string {
		names := map[string]string{}
		if len(ids) == 0 {
			return names
		}
		var users []struct {
			ID       uuid.UUID
			FullName string
		}
		if res.DB.WithContext(ctx).Model(&model.User{}).Select("id, full_name").Where("id IN ?", ids).Find(&users).Error == nil {
			for _, user := range users {
				names[user.ID.String()] = user.FullName
			}
		}
		return names
	})
	router.SetupStudyAssistRoutes(app.Group("/api"), res.Config, res.Redis, h)
}

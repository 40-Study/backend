package app

import (
	"context"
	"errors"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
)

// studyRoomGetter là phần của LivestreamService mà phạm vi phòng live cần.
type studyRoomGetter interface {
	GetByID(ctx context.Context, userID uuid.UUID, isAdmin bool, id uuid.UUID) (*dto.LivestreamDetailDTO, error)
}

// studyLiveAccess trả về true khi người dùng là chủ phòng live. Phòng live chỉ mở cho chủ phòng (host): giáo viên dạy
// thay được đặt làm host khi tạo phòng theo buổi học, nên họ đủ quyền. Admin hoặc giáo viên lớp không phải host bị từ
// chối, khác với phạm vi bài học. Phòng không tồn tại trả 404 thay vì panic.
func studyLiveAccess(ctx context.Context, rooms studyRoomGetter, user uuid.UUID, admin, generate bool, id uuid.UUID) (bool, error) {
	room, err := rooms.GetByID(ctx, user, admin, id)
	if errors.Is(err, service.ErrSessionNotFound) || errors.Is(err, service.ErrClassNotFound) || (err == nil && room == nil) {
		return false, apperr.NotFound("Không tìm thấy phòng học.")
	}
	if err != nil {
		return false, err
	}
	host := room.HostID == user
	if generate && !host {
		return false, apperr.ForbiddenCode("STUDY_HOST_ONLY", "Chỉ giáo viên chủ phòng được tạo câu hỏi live.")
	}
	return host, nil
}

func registerStudyAssistRoutes(app *fiber.App, res *Resources, repos *Repositories, services *Services, permissions *middleware.PermissionChecker) {
	learning := service.NewLearningSessionService(repository.NewLearningSessionRepository(res.DB), repos.Lesson, repos.Enrollment, repos.Course, services.Enrollment, services.ParentChild)
	access := func(ctx context.Context, scope service.StudyScope, user uuid.UUID, admin, generate bool) (bool, error) {
		if scope.LessonID != "" {
			id, _ := uuid.Parse(scope.LessonID)
			return learning.AuthorizeStudyLesson(ctx, id, user, admin)
		}
		id, _ := uuid.Parse(scope.SessionID)
		return studyLiveAccess(ctx, services.Livestream, user, admin, generate, id)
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
	assist := service.NewStudyAssistService(res.Config, res.Redis)
	assist.SetChatHistory(repository.NewAIChatTurnRepository(res.DB)) // hỏi đáp live khôi phục được sau khi harness khởi động lại
	if services.AIPlatformTools != nil {
		assist.SetPlatformTools(services.AIPlatformTools) // giảng viên của buổi live: agent có tool (giao bài, xem lớp)
	}
	h := handler.NewStudyAssistHandler(assist, access, permissions).WithLessonResolver(resolveLessonID)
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
	registerStudyInterventionRoutes(app, res, repos, services, permissions, access, assist)
	router.SetupStudyAssistRoutes(app.Group("/api"), res.Config, res.Redis, h)
	router.SetupStudyTranscriptIngestRoute(app.Group("/api"), handler.NewStudyTranscriptIngestHandler(assist))
	router.SetupStudyAINotesRoutes(app.Group("/api"), res.Config, res.Redis, handler.NewStudyAINotesHandler(services.Livestream, permissions))
}

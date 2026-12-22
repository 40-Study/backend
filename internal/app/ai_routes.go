package app

import (
	"context"
	"log"
	"strings"

	"github.com/gofiber/fiber/v2"
	grpcclient "study.com/v1/internal/grpc"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
)

// registerAIRoutes (lane BE-AI, contract C2): dựng client gRPC + service + handler ngay ở đây (như
// registerLessonAttachmentRoutes) để không phải sửa Resources/Services/Handlers dùng chung nhiều lane.
//
// AI_SERVICE_ADDR rỗng hoặc sai cú pháp -> backend AI nil: server vẫn chạy, /api/ai/health báo healthy:false, các
// route còn lại 503 ai_unavailable. Client gRPC kết nối lười nên AI tắt lúc boot cũng không chặn khởi động.
//
// Trả hàm đóng client (App.Run gọi khi server dừng); không có client thì hàm rỗng.
func registerAIRoutes(fiberApp *fiber.App, res *Resources, services *Services, permChecker *middleware.PermissionChecker) func() {
	var backend service.AIBackend
	closeAI := func() {}
	if addr := strings.TrimSpace(res.Config.AIServiceAddr); addr != "" {
		client, err := grpcclient.NewAIClient(addr)
		if err != nil {
			log.Printf("[AI] không tạo được client tới %s, các route AI sẽ trả 503: %v", addr, err)
		} else {
			backend = client
			closeAI = func() {
				if err := client.Close(); err != nil {
					log.Printf("[AI] đóng client gRPC: %v", err)
				}
			}
		}
	}
	hints := service.NewCodeHintSource(services.Assignment, services.LessonContent, services.Exercise, repository.NewAICodeHintRepository(res.DB))
	svc := service.NewAIAssistantService(backend, hints)
	// Cổng tool nền tảng: AI harness gọi ngược về đây (chữ ký HMAC + actor token) để lấy dữ liệu qua đúng các service
	// đang phục vụ web. Cùng service đó kiểm đính kèm của lượt chat và thẻ hành động AI đề xuất.
	tools := newAIPlatformToolService(res, services)
	tools.SetTeacherManage(newAITeacherManageDeps(res, services, permChecker))
	svc.SetPlatformTools(tools)
	svc.SetChatHistory(repository.NewAIChatTurnRepository(res.DB)) // lịch sử chat do server giữ, nạp lại phiên cho harness
	router.SetupAIPlatformToolRoutes(fiberApp.Group("/api"), handler.NewAIPlatformToolHandler(tools))
	router.SetupAIRoutes(fiberApp.Group("/api"), res.Config, handler.NewAIHandler(svc, permChecker), res.Redis, permChecker)
	services.MCPActions = &service.MCPActionServices{Conversations: services.Conversation, Sessions: services.Schedule,
		Assignments: services.Assignment, Events: services.PersonalEvent}
	// Bài tập AI soạn trong buổi live: tool soạn bản nháp + thẻ/confirm "Giao ngay" dùng chung một service.
	var judge service.Judge0Client
	if services.Submission != nil {
		judge = services.Submission.JudgeClient()
	}
	liveDrafts := service.NewLiveAssignmentDraftService(res.Redis, services.Assignment, judge, services.Livekit,
		service.NewStudyAssistService(res.Config, res.Redis))
	tools.SetLiveTeaching(liveDrafts)
	services.MCPActions.LiveDrafts = liveDrafts
	services.AIPlatformTools = tools
	router.SetupLiveAssignmentDraftRoutes(fiberApp.Group("/api"), res.Config, handler.NewLiveAssignmentDraftHandler(liveDrafts), res.Redis)
	registerMCPRoutes(fiberApp, res, tools, services.MCPActions)
	return closeAI
}

// newAIPlatformToolService gom các service sẵn có cho tool. Phiếu đánh giá buổi học chỉ được ĐỌC ở đây nên dùng một
// SessionEvaluationService riêng không gắn hook hay notifier (bản chính dựng ở registerLearningSessionRoutes).
func newAIPlatformToolService(res *Resources, services *Services) *service.AIPlatformToolService {
	evaluations := service.NewSessionEvaluationService(res.DB, res.Config, res.Redis, repository.NewLearningSessionRepository(res.DB),
		nil, services.Livestream, services.ParentChild, nil)
	// Interface chứa con trỏ nil vẫn khác nil: chỉ nối kho tệp khi MinIO thật sự có.
	var subtitles func(context.Context, string) (string, error)
	if res.MinioWrapper != nil {
		subtitles = service.NewAISubtitleFetcher(res.MinioWrapper)
	}
	parents := repository.NewParentStudentRepository(res.DB)
	return service.NewAIPlatformToolService(service.AIPlatformToolDeps{
		DB:             res.DB,
		ParentStudents: parents,
		Orders:         services.Order,
		// Học phí của con đi qua ParentTuitionService (liên kết + quyền thanh toán); chỉ đọc danh sách đơn nên không cần
		// kho người dùng/lịch sử đơn dùng cho biên lai.
		Tuition:         service.NewParentTuitionService(parents, nil, services.Order, services.Payment, nil),
		ParentDashboard: services.ParentDashboard,
		Schedule:        services.Schedule,
		Assignment:      services.Assignment,
		Grade:           services.Grade,
		Evaluations:     evaluations,
		Course:          services.CourseService,
		Lesson:          services.Lesson,
		Class:           services.Class,
		ClassSelection:  services.ClassSelection,
		TeacherProfile:  service.NewPublicTeacherProfileService(repository.NewPublicTeacherProfileRepository(res.DB)),
		TeacherReach:    repository.NewTeacherReachRepository(res.DB),
		Embedder:        service.HarnessCourseEmbedder,
		SubtitleText:    subtitles,
		Livestream:      services.Livestream,
	})
}

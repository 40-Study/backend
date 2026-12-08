package service

// Cổng tool nền tảng cho AI harness (POST /api/internal/ai-tools/:tool). Harness gọi ngược về đây khi model cần dữ
// liệu thật; danh tính lấy từ actor token do chính backend cấp lúc mở run, KHÔNG từ tham số model gửi. Mỗi tool gọi
// lại đúng service đang phục vụ web/app (nơi quyết định quyền), rồi rút gọn kết quả: không email/SĐT/ngân hàng/địa
// chỉ, không URL tệp, không test ẩn, không đáp án.

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/repository"
)

// Mã lỗi của hợp đồng tool (harness đọc code, model chỉ được nhắc lại message).
const (
	AIToolPermissionDenied = "permission_denied"
	AIToolNotLinked        = "not_linked"
	AIToolNotEnrolled      = "not_enrolled"
	AIToolNotFound         = "not_found"
	AIToolInvalidArgs      = "invalid_args"
	AIToolUnavailable      = "unavailable"
)

// AIToolError: lỗi nghiệp vụ của một lời gọi tool; Message là tiếng Việt, an toàn để nói lại với người dùng.
type AIToolError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *AIToolError) Error() string { return e.Code + ": " + e.Message }

func aiToolErr(code, message string) *AIToolError { return &AIToolError{Code: code, Message: message} }

// AIToolResult: thân phản hồi 200 của cổng tool.
type AIToolResult struct {
	OK    bool         `json:"ok"`
	Data  interface{}  `json:"data,omitempty"`
	Error *AIToolError `json:"error,omitempty"`
}

// aiToolEvaluations: phần đọc của SessionEvaluationService mà tool cần (phiếu đánh giá buổi học).
type aiToolEvaluations interface {
	ListForStudent(ctx context.Context, studentID uuid.UUID, f repository.SessionEvaluationFilter) (*dto.SessionEvaluationListResponseDTO, error)
	ListForParent(ctx context.Context, parentID, childID uuid.UUID, f repository.SessionEvaluationFilter) (*dto.SessionEvaluationListResponseDTO, error)
}

// aiCourseEmbedder: nguồn vector cho xếp hạng ngữ nghĩa (harness /v1/embed). nil hoặc lỗi -> xếp hạng từ khoá.
type aiCourseEmbedder interface {
	Embed(ctx context.Context, texts []string) ([][]float64, error)
}

// AIPlatformToolDeps: các service sẵn có mà tool gọi lại. Trường nil = tool phụ thuộc nó trả "unavailable".
type AIPlatformToolDeps struct {
	DB              *gorm.DB
	ParentStudents  repository.ParentStudentRepositoryInterface
	ParentDashboard *ParentDashboardService
	Schedule        *ScheduleService
	Assignment      *AssignmentService
	Grade           *GradeService
	Evaluations     aiToolEvaluations
	Course          *CourseService
	Lesson          *LessonService
	Class           *ClassService
	ClassSelection  *ClassSelectionService
	TeacherProfile  *PublicTeacherProfileService
	TeacherReach    TeacherReachChecker
	// Orders/Tuition: đơn của học sinh (get_my_tuition) và đơn của con qua ParentTuitionService (get_child_tuition).
	Orders  OrderServiceInterface
	Tuition aiToolTuition
	// Livestream kiểm người gọi có là thành viên của buổi học trực tuyến đang mở trên trang chat; nil = bỏ qua trang đó.
	Livestream *LivestreamService
	// Embedder trả client embedding hiện hành (nil khi harness tắt); gọi mỗi lần tìm để theo đúng cấu hình đang chạy.
	Embedder func() aiCourseEmbedder
	// SubtitleText tải phụ đề (.vtt) của video bài học thành văn bản; nil = không kèm lời thoại video.
	SubtitleText func(ctx context.Context, subtitleURL string) (string, error)
}

type AIPlatformToolService struct {
	d       AIPlatformToolDeps
	vectors *aiCourseVectorCache
	now     func() time.Time
	manage  AITeacherManageDeps // công cụ quản lý của giảng viên (ai_platform_tools_teacher_manage*.go)
}

func NewAIPlatformToolService(d AIPlatformToolDeps) *AIPlatformToolService {
	return &AIPlatformToolService{d: d, vectors: newAICourseVectorCache(), now: time.Now}
}

type aiToolFunc func(s *AIPlatformToolService, ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error)

type aiToolSpec struct {
	roles []string // rỗng = mọi vai trò
	run   aiToolFunc
}

// aiPlatformTools: bảng điều phối tên tool -> vai trò được gọi + hàm xử lý. Tên = tên endpoint trong hợp đồng.
var aiPlatformTools = map[string]aiToolSpec{
	"get_my_schedule":           {roles: []string{"STUDENT", "TEACHER"}, run: (*AIPlatformToolService).toolMySchedule},
	"get_my_recent_learning":    {roles: []string{"STUDENT"}, run: (*AIPlatformToolService).toolMyRecentLearning},
	"get_my_assignments":        {roles: []string{"STUDENT"}, run: (*AIPlatformToolService).toolMyAssignments},
	"get_my_grades":             {roles: []string{"STUDENT"}, run: (*AIPlatformToolService).toolMyGrades},
	"list_my_children":          {roles: []string{"PARENT"}, run: (*AIPlatformToolService).toolListChildren},
	"get_child_overview":        {roles: []string{"PARENT"}, run: (*AIPlatformToolService).toolChildOverview},
	"get_child_schedule":        {roles: []string{"PARENT"}, run: (*AIPlatformToolService).toolChildSchedule},
	"get_child_recent_learning": {roles: []string{"PARENT"}, run: (*AIPlatformToolService).toolChildRecentLearning},
	"get_child_grades":          {roles: []string{"PARENT"}, run: (*AIPlatformToolService).toolChildGrades},
	"get_child_attendance":      {roles: []string{"PARENT"}, run: (*AIPlatformToolService).toolChildAttendance},
	"get_child_assignments":     {roles: []string{"PARENT"}, run: (*AIPlatformToolService).toolChildAssignments},
	"search_courses":            {run: (*AIPlatformToolService).toolSearchCourses},
	"get_course_overview":       {run: (*AIPlatformToolService).toolCourseOverview},
	"get_lesson_content":        {roles: []string{"STUDENT", "TEACHER", "ADMIN"}, run: (*AIPlatformToolService).toolLessonContent},
	"get_teacher_profile":       {run: (*AIPlatformToolService).toolTeacherProfile},
	"get_my_classes":            {roles: []string{"TEACHER"}, run: (*AIPlatformToolService).toolMyClasses},
	"get_my_course_stats":       {roles: []string{"TEACHER", "ADMIN"}, run: (*AIPlatformToolService).toolMyCourseStats},
	"get_child_tuition":         {roles: []string{"PARENT"}, run: (*AIPlatformToolService).toolChildTuition},
	"get_my_tuition":            {roles: []string{"STUDENT"}, run: (*AIPlatformToolService).toolMyTuition},
	"get_class_insights":        {roles: []string{"TEACHER"}, run: (*AIPlatformToolService).toolClassInsights},
}

// HasAIPlatformTool: tên tool có trong hợp đồng không (handler trả 404 khi không).
func HasAIPlatformTool(name string) bool {
	_, ok := aiPlatformTools[name]
	return ok
}

func aiToolRoleAllowed(spec aiToolSpec, role string) bool {
	if len(spec.roles) == 0 {
		return true
	}
	for _, r := range spec.roles {
		if r == role {
			return true
		}
	}
	return false
}

// Call chạy một tool thay mặt actor. Luôn trả kết quả theo hợp đồng (không panic, không lộ lỗi nội bộ).
func (s *AIPlatformToolService) Call(ctx context.Context, actor AIActor, tool string, rawArgs json.RawMessage) (result AIToolResult) {
	spec, ok := aiPlatformTools[tool]
	if !ok {
		return AIToolResult{Error: aiToolErr(AIToolNotFound, "Công cụ không tồn tại.")}
	}
	if !aiToolRoleAllowed(spec, actor.Role) {
		return AIToolResult{Error: aiToolErr(AIToolPermissionDenied, "Vai trò hiện tại của bạn không dùng được chức năng này.")}
	}
	args, err := parseAIToolArgs(rawArgs)
	if err != nil {
		return AIToolResult{Error: aiToolErrorFrom(tool, err)}
	}
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[AITools] %s: panic recovered", tool)
			result = AIToolResult{Error: aiToolErr(AIToolUnavailable, aiToolUnavailableMessage)}
		}
	}()
	data, err := spec.run(s, ctx, actor, args)
	if err != nil {
		return AIToolResult{Error: aiToolErrorFrom(tool, err)}
	}
	return AIToolResult{OK: true, Data: data}
}

const (
	aiToolUnavailableMessage = "Hệ thống tạm thời chưa lấy được dữ liệu này, bạn thử lại sau nhé."
	aiToolNotFoundMessage    = "Không tìm thấy nội dung được yêu cầu."
)

// aiToolErrorFrom đổi lỗi của service sang mã hợp đồng. Lời của lỗi service KHÔNG được chuyển sang model (một lỗi sau
// này có thể mang chi tiết nội bộ): mỗi mã có câu cố định, trừ ERR_CHILD_PERMISSION_DENIED. Lỗi không nhận diện được chỉ ghi loại lỗi vào log (không ghi
// nội dung, id hay tham số) và trả "unavailable".
func aiToolErrorFrom(tool string, err error) *AIToolError {
	var toolErr *AIToolError
	if errors.As(err, &toolErr) {
		return toolErr
	}
	var known *apperr.KnownError
	if errors.As(err, &known) {
		switch {
		case known.Code == childNotLinkedCode:
			return aiToolErr(AIToolNotLinked, "Tài khoản của bạn chưa liên kết với học sinh này.")
		case known.Code == childPermissionDeniedCode:
			// Mã duy nhất được chuyển nguyên lời: câu do ParentDashboardService viết cho phụ huynh (thiếu quyền nào).
			// Kèm cách mở quyền để AI không bảo phụ huynh đi hỏi giảng viên hay nhà trường.
			return aiToolErr(AIToolPermissionDenied, known.Message+" "+aiNoteHowToGrant)
		case known.Code == QuestionRadarRateLimitedCode:
			return aiToolErr(AIToolUnavailable, "Bạn đang xem radar câu hỏi quá nhanh, hãy thử lại sau ít phút.")
		case known == ErrPartnerLocked:
			return aiToolErr(AIToolUnavailable, "Nội dung này đang tạm khoá, bạn thử lại sau nhé.")
		case known.Status == http.StatusNotFound:
			return aiToolErr(AIToolNotFound, aiToolNotFoundMessage)
		case known.Status == http.StatusForbidden:
			return aiToolErr(AIToolPermissionDenied, "Bạn không có quyền xem thông tin này.")
		case known.Status == http.StatusBadRequest:
			return aiToolErr(AIToolInvalidArgs, "Thông tin yêu cầu chưa hợp lệ, bạn kiểm tra lại giúp nhé.")
		}
	}
	switch {
	case errors.Is(err, ErrCourseHidden), errors.Is(err, ErrClassNotFound), errors.Is(err, ErrSessionNotFound), errors.Is(err, ErrTeacherPublicProfileNotFound),
		errors.Is(err, ErrLessonNotInCourse), errors.Is(err, gorm.ErrRecordNotFound):
		return aiToolErr(AIToolNotFound, aiToolNotFoundMessage)
	case errors.Is(err, ErrNotClassMember), errors.Is(err, ErrNotClassTeacher):
		return aiToolErr(AIToolPermissionDenied, "Bạn không có quyền xem thông tin của lớp này.")
	case errors.Is(err, ErrLessonLocked):
		return aiToolErr(AIToolPermissionDenied, "Bài học này đang khoá với bạn.")
	}
	log.Printf("[AITools] %s: unavailable (%T)", tool, err)
	return aiToolErr(AIToolUnavailable, aiToolUnavailableMessage)
}

// errAIToolDependency: tool cần một service chưa được nối (cấu hình thiếu) -> "unavailable".
var errAIToolDependency = aiToolErr(AIToolUnavailable, aiToolUnavailableMessage)

// today trả 00:00 hôm nay theo giờ Việt Nam (lịch học, buổi học đều tính theo ngày Việt Nam).
func (s *AIPlatformToolService) today() time.Time {
	n := s.now().In(vnZone)
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, vnZone)
}

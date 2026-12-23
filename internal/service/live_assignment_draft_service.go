package service

// LiveAssignmentDraftService: AI (agent trong phòng live hoặc AI của giảng viên qua MCP) soạn bài tập cho buổi live.
//   - Draft: kiểm quyền quản trị buổi, kiểm tham số, chạy thử lời giải mẫu, lưu bản nháp (chưa tạo gì trong DB).
//   - PublishDraft: giảng viên đã bấm "Giao ngay" -> tạo bài, nhập test, công bố, qua ĐÚNG AssignmentService của web.
//   - LiveContext: lời giảng gần đây, chương đã tóm tắt và bài đã giao của buổi, cho AI biết lớp đang học gì.

import (
	"context"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

type liveDraftAssignments interface {
	CanManageSession(ctx context.Context, actorID, sessionID uuid.UUID) (bool, error)
	Create(ctx context.Context, actorID uuid.UUID, isAdmin bool, req dto.CreateAssignmentDTO) (*model.Assignment, error)
	ImportTestCases(ctx context.Context, assignmentID uuid.UUID, req dto.ImportTestCasesDTO) ([]model.TestCase, error)
	Publish(ctx context.Context, id uuid.UUID, livekitSvc LivekitServiceInterface) (*model.Assignment, error)
	Delete(ctx context.Context, id uuid.UUID) error
	GetBySession(ctx context.Context, actorID uuid.UUID, isAdmin bool, sessionID uuid.UUID, page, pageSize int) (*dto.AssignmentListDTO, error)
}

type liveDraftLecture interface {
	LoadContext(ctx context.Context, key string) (*StudyLectureContext, error)
}

type LiveAssignmentDraftService struct {
	store       liveDraftStore
	assignments liveDraftAssignments
	judge       Judge0Client
	livekit     LivekitServiceInterface
	lecture     liveDraftLecture
	now         func() time.Time
}

func NewLiveAssignmentDraftService(rdb *redis.Client, assignments liveDraftAssignments, judge Judge0Client, livekit LivekitServiceInterface, lecture liveDraftLecture) *LiveAssignmentDraftService {
	return &LiveAssignmentDraftService{store: liveDraftStore{rdb: rdb}, assignments: assignments, judge: judge, livekit: livekit, lecture: lecture, now: time.Now}
}

// LiveDraftResult: kết quả tool draft_live_assignment.
type LiveDraftResult struct {
	DraftID      string                 `json:"draft_id,omitempty"`
	Stored       bool                   `json:"stored"`
	Preview      map[string]interface{} `json:"preview,omitempty"`
	Verification LiveDraftVerification  `json:"verification"`
	Next         string                 `json:"next"`
}

func (s *LiveAssignmentDraftService) requireManager(ctx context.Context, actorID, sessionID uuid.UUID) error {
	ok, err := s.assignments.CanManageSession(ctx, actorID, sessionID)
	if err != nil {
		return err
	}
	if !ok {
		return aiToolErr(AIToolPermissionDenied, "Bạn không quản trị buổi livestream này nên không giao bài vào đó được.")
	}
	return nil
}

func (s *LiveAssignmentDraftService) Draft(ctx context.Context, actorID uuid.UUID, in LiveDraftInput) (*LiveDraftResult, error) {
	d, err := normalizeLiveDraft(in)
	if err != nil {
		return nil, err
	}
	if err := s.requireManager(ctx, actorID, d.SessionID); err != nil {
		return nil, err
	}
	v := LiveDraftVerification{Status: LiveDraftVerifySkip}
	if d.Kind == LiveDraftKindCode {
		if in.ReferenceSolution != nil && len([]rune(in.ReferenceSolution.SourceCode)) > liveDraftMaxSolution {
			return nil, liveDraftInvalid("Lời giải mẫu tối đa 8000 ký tự.")
		}
		v = verifyLiveDraft(ctx, s.judge, d, in.ReferenceSolution)
	}
	if v.Status == LiveDraftVerifyFailed {
		return &LiveDraftResult{Verification: v,
			Next: "Lời giải mẫu chưa khớp các test trên. Sửa expected_output của test (hoặc sửa lời giải nếu lời giải sai) rồi gọi lại draft_live_assignment; chưa có bản nháp nào được lưu."}, nil
	}
	d.ID, d.OwnerID, d.Verification, d.CreatedAt = uuid.New(), actorID, v.Status, s.now()
	if err := s.store.save(ctx, d); err != nil {
		return nil, err
	}
	next := "Gọi propose_action với kind=create_live_assignment, target_id=" + d.ID.String() + " để giảng viên xem và bấm Giao ngay. Chưa giao cho học sinh."
	if v.Status != LiveDraftVerifyPassed && d.Kind == LiveDraftKindCode {
		next += " Lưu ý: test CHƯA được chạy thử (" + v.Status + "), hãy nói rõ với giảng viên."
	}
	return &LiveDraftResult{DraftID: d.ID.String(), Stored: true, Preview: liveDraftPreview(d), Verification: v, Next: next}, nil
}

func liveDraftPreview(d *LiveAssignmentDraft) map[string]interface{} {
	return map[string]interface{}{"kind": d.Kind, "title": d.Title, "languages": d.Languages, "tests_total": len(d.TestCases),
		"tests_hidden": d.hiddenTests(), "questions": len(d.Questions), "duration_minutes": d.DurationMinutes}
}

// Peek: bản nháp của actor (không tiêu thụ) sau khi kiểm lại quyền buổi — dùng để dựng thẻ hành động.
func (s *LiveAssignmentDraftService) Peek(ctx context.Context, actorID, draftID uuid.UUID) (*LiveAssignmentDraft, error) {
	d, err := s.store.load(ctx, draftID, actorID, false)
	if err != nil {
		return nil, err
	}
	if err := s.requireManager(ctx, actorID, d.SessionID); err != nil {
		return nil, err
	}
	return d, nil
}

// LivePublishedAssignment: kết quả "Giao ngay".
type LivePublishedAssignment struct {
	ID        uuid.UUID  `json:"id"`
	Title     string     `json:"title"`
	SessionID uuid.UUID  `json:"session_id"`
	Kind      string     `json:"kind"`
	EndTime   *time.Time `json:"end_time,omitempty"`
}

// PublishDraft tạo + công bố bài từ bản nháp (dùng một lần). Lỗi giữa chừng thì xoá bài vừa tạo và trả bản nháp về kho
// để giảng viên bấm lại được.
func (s *LiveAssignmentDraftService) PublishDraft(ctx context.Context, actorID, draftID uuid.UUID) (*LivePublishedAssignment, error) {
	d, err := s.store.load(ctx, draftID, actorID, true)
	if err != nil {
		return nil, err
	}
	restore := func() { _ = s.store.save(context.WithoutCancel(ctx), d) }
	if err := s.requireManager(ctx, actorID, d.SessionID); err != nil {
		restore()
		return nil, err
	}
	now := s.now()
	start, end := now.UTC().Format(time.RFC3339), now.Add(time.Duration(d.DurationMinutes)*time.Minute).UTC().Format(time.RFC3339)
	languages, starter, timeLimit, memory := d.assignmentFields()
	created, err := s.assignments.Create(ctx, actorID, false, dto.CreateAssignmentDTO{SessionID: d.SessionID.String(), Type: "live_coding",
		Title: d.Title, Description: liveDraftDescription(d), Difficulty: d.Difficulty, Language: languages, StarterCode: starter,
		TimeLimit: timeLimit, MemoryLimit: memory, StartTime: &start, EndTime: &end})
	if err != nil {
		restore()
		return nil, err
	}
	rollback := func(cause error) (*LivePublishedAssignment, error) {
		_ = s.assignments.Delete(context.WithoutCancel(ctx), created.ID)
		restore()
		return nil, cause
	}
	if len(d.TestCases) > 0 {
		tests := make([]dto.CreateTestCaseDTO, 0, len(d.TestCases))
		for i, t := range d.TestCases {
			tests = append(tests, dto.CreateTestCaseDTO{Input: t.Input, ExpectedOutput: t.ExpectedOutput, IsHidden: t.IsHidden, DisplayOrder: i + 1})
		}
		if _, err := s.assignments.ImportTestCases(ctx, created.ID, dto.ImportTestCasesDTO{TestCases: tests}); err != nil {
			return rollback(err)
		}
	}
	published, err := s.assignments.Publish(ctx, created.ID, s.livekit)
	if err != nil {
		return rollback(err)
	}
	out := &LivePublishedAssignment{ID: created.ID, Title: created.Title, SessionID: d.SessionID, Kind: d.Kind, EndTime: created.EndTime}
	if published != nil {
		out.EndTime = published.EndTime
	}
	return out, nil
}

// liveDraftDescription: bài trắc nghiệm trên web mô tả số câu; còn lại dùng đề AI soạn.
func liveDraftDescription(d *LiveAssignmentDraft) string {
	if d.Kind == LiveDraftKindMC && d.Description == "" {
		return "Bài trắc nghiệm gồm " + strconv.Itoa(len(d.Questions)) + " câu hỏi"
	}
	return d.Description
}

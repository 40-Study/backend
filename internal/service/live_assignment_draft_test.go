package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// fakeLiveAssignments ghi lại các lời gọi tạo/nhập test/công bố/xoá bài.
type fakeLiveAssignments struct {
	mu         sync.Mutex
	managers   map[uuid.UUID]bool
	created    []dto.CreateAssignmentDTO
	imported   []dto.ImportTestCasesDTO
	published  []uuid.UUID
	deleted    []uuid.UUID
	importErr  error
	list       []dto.AssignmentResponseDTO
	createdIDs []uuid.UUID
}

func (f *fakeLiveAssignments) CanManageSession(_ context.Context, actorID, _ uuid.UUID) (bool, error) {
	return f.managers[actorID], nil
}

func (f *fakeLiveAssignments) Create(_ context.Context, _ uuid.UUID, _ bool, req dto.CreateAssignmentDTO) (*model.Assignment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.created = append(f.created, req)
	id := uuid.New()
	f.createdIDs = append(f.createdIDs, id)
	end, _ := time.Parse(time.RFC3339, *req.EndTime)
	a := &model.Assignment{Title: req.Title, EndTime: &end}
	a.ID = id
	return a, nil
}

func (f *fakeLiveAssignments) ImportTestCases(_ context.Context, _ uuid.UUID, req dto.ImportTestCasesDTO) ([]model.TestCase, error) {
	f.imported = append(f.imported, req)
	return nil, f.importErr
}

func (f *fakeLiveAssignments) Publish(_ context.Context, id uuid.UUID, _ LivekitServiceInterface) (*model.Assignment, error) {
	f.published = append(f.published, id)
	return nil, nil
}

func (f *fakeLiveAssignments) Delete(_ context.Context, id uuid.UUID) error {
	f.deleted = append(f.deleted, id)
	return nil
}

func (f *fakeLiveAssignments) GetBySession(context.Context, uuid.UUID, bool, uuid.UUID, int, int) (*dto.AssignmentListDTO, error) {
	return &dto.AssignmentListDTO{Data: f.list}, nil
}

// fakeSumJudge "chạy" lời giải: in ra tổng các số trong stdin (đúng với bài tính tổng), hoặc trả lỗi máy chấm.
type fakeSumJudge struct{ down bool }

func (j fakeSumJudge) Submit(_ context.Context, req dto.Judge0SubmissionDTO) (*dto.Judge0ResponseDTO, error) {
	if j.down {
		return nil, errors.New("judge down")
	}
	sum := 0
	for _, f := range strings.Fields(req.Stdin) {
		n := 0
		for _, c := range f {
			n = n*10 + int(c-'0')
		}
		sum += n
	}
	return &dto.Judge0ResponseDTO{Stdout: itoaTest(sum) + "\n", Status: dto.Judge0StatusDTO{ID: 3}}, nil
}

func (fakeSumJudge) GetResult(context.Context, string) (*dto.Judge0ResponseDTO, error) {
	return nil, nil
}

func itoaTest(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for n > 0 {
		s = string(rune('0'+n%10)) + s
		n /= 10
	}
	return s
}

func newDraftTestService(t *testing.T, judge Judge0Client) (*LiveAssignmentDraftService, *fakeLiveAssignments, uuid.UUID) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	teacher := uuid.New()
	fake := &fakeLiveAssignments{managers: map[uuid.UUID]bool{teacher: true}}
	return NewLiveAssignmentDraftService(rdb, fake, judge, nil, nil), fake, teacher
}

func sumDraftInput(sessionID uuid.UUID, wrongExpected bool) LiveDraftInput {
	second := "7"
	if wrongExpected {
		second = "8"
	}
	return LiveDraftInput{SessionID: sessionID.String(), Kind: "code", Title: "Tổng hai số", Description: "Đọc a b, in a+b",
		TestCases:         []LiveDraftTest{{Input: "1 2", ExpectedOutput: "3"}, {Input: "3 4", ExpectedOutput: second, IsHidden: true}},
		ReferenceSolution: &LiveDraftSolution{Language: "python", SourceCode: "a,b=map(int,input().split());print(a+b)"}}
}

func TestNormalizeLiveDraft_RejectsBadInput(t *testing.T) {
	sid := uuid.NewString()
	cases := map[string]LiveDraftInput{
		"no session":      {Kind: "code", Title: "Tổng hai số", Description: "x", TestCases: []LiveDraftTest{{Input: "1", ExpectedOutput: "1"}}},
		"short title":     {SessionID: sid, Kind: "code", Title: "ab", Description: "x", TestCases: []LiveDraftTest{{Input: "1", ExpectedOutput: "1"}}},
		"no tests":        {SessionID: sid, Kind: "code", Title: "Tổng hai số", Description: "x"},
		"all hidden":      {SessionID: sid, Kind: "code", Title: "Tổng hai số", Description: "x", TestCases: []LiveDraftTest{{Input: "1", ExpectedOutput: "1", IsHidden: true}}},
		"bad language":    {SessionID: sid, Kind: "code", Title: "Tổng hai số", Description: "x", Languages: []string{"dart"}, TestCases: []LiveDraftTest{{Input: "1", ExpectedOutput: "1"}}},
		"mc three answer": {SessionID: sid, Kind: "multiple_choice", Title: "Trắc nghiệm", Questions: []LiveDraftQuestion{{Question: "?", Answers: []string{"a", "b", "c"}}}},
		"essay no prompt": {SessionID: sid, Kind: "essay", Title: "Tự luận"},
		"unknown kind":    {SessionID: sid, Kind: "quiz", Title: "Trắc nghiệm"},
	}
	for name, in := range cases {
		if _, err := normalizeLiveDraft(in); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
	d, err := normalizeLiveDraft(LiveDraftInput{SessionID: sid, Title: "Tổng hai số", Description: "x", TimeLimitMs: 1500,
		TestCases: []LiveDraftTest{{Input: "1", ExpectedOutput: "1"}}})
	if err != nil || d.Kind != "code" || d.Languages[0] != "python" || d.TimeLimitSec != 2 || d.DurationMinutes != 15 || d.Difficulty != "medium" {
		t.Fatalf("defaults: %+v err=%v", d, err)
	}
}

func TestLiveDraft_WrongTestIsNotStoredAndReportsMismatch(t *testing.T) {
	svc, _, teacher := newDraftTestService(t, fakeSumJudge{})
	res, err := svc.Draft(context.Background(), teacher, sumDraftInput(uuid.New(), true))
	if err != nil {
		t.Fatal(err)
	}
	if res.Stored || res.DraftID != "" || res.Verification.Status != LiveDraftVerifyFailed || res.Verification.Passed != 1 {
		t.Fatalf("want failed, not stored: %+v", res)
	}
	if m := res.Verification.Mismatches; len(m) != 1 || m[0].Test != 2 || m[0].Expected != "8" || strings.TrimSpace(m[0].Actual) != "7" {
		t.Fatalf("mismatch: %+v", m)
	}
}

func TestLiveDraft_NonManagerIsRefused(t *testing.T) {
	svc, _, _ := newDraftTestService(t, fakeSumJudge{})
	_, err := svc.Draft(context.Background(), uuid.New(), sumDraftInput(uuid.New(), false))
	var toolErr *AIToolError
	if !errors.As(err, &toolErr) || toolErr.Code != AIToolPermissionDenied {
		t.Fatalf("want permission_denied, got %v", err)
	}
}

func TestLiveDraft_JudgeDownStillStoresWithWarning(t *testing.T) {
	svc, _, teacher := newDraftTestService(t, fakeSumJudge{down: true})
	res, err := svc.Draft(context.Background(), teacher, sumDraftInput(uuid.New(), true))
	if err != nil || !res.Stored || res.Verification.Status != LiveDraftVerifyJudge || !strings.Contains(res.Next, "CHƯA") {
		t.Fatalf("judge down: %+v err=%v", res, err)
	}
}

func TestLiveDraft_PublishCreatesOnceAndOnlyForOwner(t *testing.T) {
	svc, fake, teacher := newDraftTestService(t, fakeSumJudge{})
	session := uuid.New()
	res, err := svc.Draft(context.Background(), teacher, sumDraftInput(session, false))
	if err != nil || !res.Stored || res.Verification.Status != LiveDraftVerifyPassed {
		t.Fatalf("draft: %+v err=%v", res, err)
	}
	draftID := uuid.MustParse(res.DraftID)
	other := uuid.New()
	fake.managers[other] = true
	if _, err := svc.PublishDraft(context.Background(), other, draftID); !errors.Is(err, ErrLiveDraftNotFound) {
		t.Fatalf("other teacher must not use the draft: %v", err)
	}
	out, err := svc.PublishDraft(context.Background(), teacher, draftID)
	if err != nil || out.SessionID != session || out.Title != "Tổng hai số" {
		t.Fatalf("publish: %+v err=%v", out, err)
	}
	c := fake.created[0]
	if c.SessionID != session.String() || c.Language[0] != "python" || c.StartTime == nil || c.EndTime == nil {
		t.Fatalf("create dto: %+v", c)
	}
	if len(fake.imported) != 1 || len(fake.imported[0].TestCases) != 2 || !fake.imported[0].TestCases[1].IsHidden || len(fake.published) != 1 {
		t.Fatalf("tests/publish: %+v %+v", fake.imported, fake.published)
	}
	if _, err := svc.PublishDraft(context.Background(), teacher, draftID); !errors.Is(err, ErrLiveDraftNotFound) {
		t.Fatalf("second click must not create again: %v", err)
	}
}

func TestLiveDraft_PublishFailureRollsBackAndKeepsDraft(t *testing.T) {
	svc, fake, teacher := newDraftTestService(t, fakeSumJudge{})
	res, _ := svc.Draft(context.Background(), teacher, sumDraftInput(uuid.New(), false))
	fake.importErr = errors.New("db down")
	draftID := uuid.MustParse(res.DraftID)
	if _, err := svc.PublishDraft(context.Background(), teacher, draftID); err == nil {
		t.Fatal("want error")
	}
	if len(fake.deleted) != 1 || fake.deleted[0] != fake.createdIDs[0] || len(fake.published) != 0 {
		t.Fatalf("rollback: deleted=%v published=%v", fake.deleted, fake.published)
	}
	if _, err := svc.Peek(context.Background(), teacher, draftID); err != nil {
		t.Fatalf("draft must be back for a retry: %v", err)
	}
}

func TestLiveDraft_MultipleChoiceUsesWebEncoding(t *testing.T) {
	svc, fake, teacher := newDraftTestService(t, nil)
	res, err := svc.Draft(context.Background(), teacher, LiveDraftInput{SessionID: uuid.NewString(), Kind: "multiple_choice", Title: "Ôn đệ quy",
		Questions: []LiveDraftQuestion{{Question: "Điều kiện dừng là gì?", Answers: []string{"a", "b", "c", "d"}, CorrectIndex: 2}}})
	if err != nil || res.Verification.Status != LiveDraftVerifySkip {
		t.Fatalf("draft: %+v err=%v", res, err)
	}
	if _, err := svc.PublishDraft(context.Background(), teacher, uuid.MustParse(res.DraftID)); err != nil {
		t.Fatal(err)
	}
	c := fake.created[0]
	if len(c.Language) != 0 || !strings.Contains(c.StarterCode, `"type":"multiple_choice"`) || !strings.Contains(c.StarterCode, `"correctIndex":2`) ||
		assignmentKind(c.Language, c.StarterCode) != "multiple_choice" || len(fake.imported) != 0 {
		t.Fatalf("mc encoding: %+v", c)
	}
}

func TestLiveAssignmentAction_OnlyOwnerTeacherGetsCard(t *testing.T) {
	drafts, _, teacher := newDraftTestService(t, fakeSumJudge{})
	res, _ := drafts.Draft(context.Background(), teacher, sumDraftInput(uuid.New(), false))
	tools := NewAIPlatformToolService(AIPlatformToolDeps{})
	tools.SetLiveTeaching(drafts)
	outputs := map[string]interface{}{"actions": []interface{}{map[string]interface{}{"kind": "create_live_assignment", "target_id": res.DraftID}}}
	cards := tools.ValidateActions(context.Background(), AIActor{UserID: teacher, Role: "TEACHER"}, outputs)
	if len(cards) != 1 || cards[0].Label != "Giao bài: Tổng hai số" || cards[0].Payload["tests_hidden"] != 1 || cards[0].Payload["verification"] != LiveDraftVerifyPassed {
		t.Fatalf("teacher card: %+v", cards)
	}
	if got := tools.ValidateActions(context.Background(), AIActor{UserID: teacher, Role: "STUDENT"}, outputs); len(got) != 0 {
		t.Fatalf("student must not get the card: %+v", got)
	}
	if got := tools.ValidateActions(context.Background(), AIActor{UserID: uuid.New(), Role: "TEACHER"}, outputs); len(got) != 0 {
		t.Fatalf("another teacher must not get the card: %+v", got)
	}
}

func TestRecentLiveSegments_KeepsLastFiveMinutes(t *testing.T) {
	segs := []StudySegment{{Start: 0, End: 10, Text: "mở đầu"}, {Start: 600, End: 610, Text: "đệ quy", SpeakerRole: "teacher"},
		{Start: 700, End: 710, Text: "em hỏi", SpeakerRole: "student"}}
	got := recentLiveSegments(segs)
	if len(got) != 2 || got[0]["text"] != "đệ quy" || got[1]["speaker"] != "HS" {
		t.Fatalf("recent: %+v", got)
	}
}

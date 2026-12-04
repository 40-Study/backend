package service

// Quản lý bài tập của giảng viên (việc cần làm, nhắc nộp, chốt điểm, gia hạn, đóng/nhân bản, chấm lại). Postgres thật,
// schema tạm riêng (isolatedAPISchema).

import (
	"context"
	"encoding/base64"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// manageNotifier ghi lại mọi thông báo (an toàn khi gọi song song).
type manageNotifier struct {
	mu   sync.Mutex
	sent []dto.CreateNotificationDTO
	fail error // != nil: mọi lần gửi đều lỗi (không ghi lại)
}

func (n *manageNotifier) SendNotification(req dto.CreateNotificationDTO) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.fail != nil {
		return n.fail
	}
	n.sent = append(n.sent, req)
	return nil
}

func (n *manageNotifier) setFail(err error) {
	n.mu.Lock()
	n.fail = err
	n.mu.Unlock()
}

func (n *manageNotifier) ofType(typ string) []dto.CreateNotificationDTO {
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []dto.CreateNotificationDTO
	for _, s := range n.sent {
		if s.NotificationType == typ {
			out = append(out, s)
		}
	}
	return out
}

// expectJudge: đạt khi expected output khác "x"; expected "x" -> sai đáp án. fail != nil: máy chấm không trả lời.
type expectJudge struct {
	mu    sync.Mutex
	fail  error
	calls int
}

func (j *expectJudge) Submit(_ context.Context, req dto.Judge0SubmissionDTO) (*dto.Judge0ResponseDTO, error) {
	j.mu.Lock()
	j.calls++
	fail := j.fail
	j.mu.Unlock()
	if fail != nil {
		return nil, fail
	}
	expected := req.ExpectedOutput
	if req.Base64Encoded {
		if raw, err := base64.StdEncoding.DecodeString(expected); err == nil {
			expected = string(raw)
		}
	}
	if expected == "x" {
		out := "nope"
		if req.Base64Encoded {
			out = base64.StdEncoding.EncodeToString([]byte(out))
		}
		return &dto.Judge0ResponseDTO{Status: dto.Judge0StatusDTO{ID: 4}, Stdout: out, Time: "0.01", Memory: 16}, nil
	}
	return &dto.Judge0ResponseDTO{Status: dto.Judge0StatusDTO{ID: 3}, Stdout: req.ExpectedOutput, Time: "0.01", Memory: 16}, nil
}

func (j *expectJudge) GetResult(context.Context, string) (*dto.Judge0ResponseDTO, error) {
	return nil, errors.New("not used")
}

type manageEnv struct {
	f                         *s2Fixture
	svc                       *AssignmentManageService
	assignments               *AssignmentService
	submissions               *SubmissionService
	grades                    *GradeService
	notifier                  *manageNotifier
	judge                     *expectJudge
	owner, stranger, coOwner  model.User
	s1, s2, s3, departed      model.User
	parent                    model.User
	class, class2, otherClass model.Class
}

func newManageEnv(t *testing.T) *manageEnv {
	t.Helper()
	f := newS2Fixture(t)
	e := &manageEnv{f: f, notifier: &manageNotifier{}, judge: &expectJudge{}}
	e.owner, e.stranger, e.coOwner = f.user("owner"), f.user("stranger"), f.user("co")
	e.s1, e.s2, e.s3, e.departed, e.parent = f.user("s1"), f.user("s2"), f.user("s3"), f.user("gone"), f.user("parent")
	course, other := f.course(e.owner), f.course(e.stranger)
	e.class = model.Class{Name: "QA manage A", CourseID: &course.ID, Status: "active"}
	e.class2 = model.Class{Name: "QA manage B", CourseID: &course.ID, Status: "active"}
	e.otherClass = model.Class{Name: "QA manage lạ", CourseID: &other.ID, Status: "active"}
	for _, c := range []*model.Class{&e.class, &e.class2, &e.otherClass} {
		mustCreate(t, f.db, c)
	}
	for _, s := range []model.User{e.s1, e.s2, e.s3} {
		mustCreate(t, f.db, &model.StudentClass{StudentID: s.ID, ClassID: e.class.ID, Status: "active"})
	}
	mustCreate(t, f.db, &model.StudentClass{StudentID: e.departed.ID, ClassID: e.class.ID, Status: "dropped"})
	mustCreate(t, f.db, &model.ParentStudentRelation{ParentUserID: e.parent.ID, StudentUserID: e.s2.ID, Relationship: "parent", Status: "active", CanViewProgress: true})

	classRepo, courseRepo := repository.NewClassRepository(f.db), repository.NewCourseRepository(f.db)
	e.assignments = NewAssignmentService(repository.NewAssignmentRepository(f.db), repository.NewTestCaseRepository(f.db),
		repository.NewSubmissionRepository(f.db), classRepo, nil)
	e.assignments.SetOrgAccess(NewClassOrgAccess(classRepo, courseRepo, nil))
	e.assignments.SetClassGate(NewClassOrgAccess(classRepo, courseRepo, nil))
	e.submissions = &SubmissionService{repo: repository.NewSubmissionRepository(f.db), assignmentSvc: e.assignments,
		testCaseRepo: repository.NewTestCaseRepository(f.db), judge0Client: e.judge}
	e.grades = NewGradeService(repository.NewGradeRepository(f.db), classRepo, courseRepo, nil, nil)
	e.svc = NewAssignmentManageService(repository.NewAssignmentManageRepository(f.db), e.assignments, repository.NewTestCaseRepository(f.db),
		e.grades, e.notifier, e.submissions, nil)
	e.svc.regrade.pause = 0
	e.assignments.SetTestCasesChangedHook(e.svc.OnTestCasesChanged)
	e.submissions.SetExtensionLookup(e.svc)
	// Job báo phụ huynh coi như đã chạy từ lâu (mốc triển khai đầu không chặn các bài trong test).
	mustCreate(t, f.db, &model.AssignmentJobMarker{Name: overdueParentJobName, StartedAt: time.Now().Add(-30 * 24 * time.Hour)})
	return e
}

func tptr(t time.Time) *time.Time { return &t }

func (e *manageEnv) assignment(t *testing.T, a model.Assignment, tests ...model.TestCase) model.Assignment {
	t.Helper()
	if a.ClassID == nil {
		a.ClassID = &e.class.ID
	}
	if a.Type == "" {
		a.Type = "homework"
	}
	if a.Title == "" {
		a.Title = "Bài " + uuid.NewString()[:6]
	}
	if a.Description == "" {
		a.Description = "d"
	}
	if len(a.Language) == 0 {
		a.Language = []string{"python"}
	}
	a.TimeLimit, a.MemoryLimit = 2, 128
	mustCreate(t, e.f.db, &a)
	for _, tc := range tests {
		tc.AssignmentID = a.ID
		mustCreate(t, e.f.db, &tc)
	}
	return a
}

func (e *manageEnv) submission(t *testing.T, a model.Assignment, u model.User, verdict model.SubmissionVerdict, passed, total, score int, at time.Time) model.Submission {
	t.Helper()
	s := model.Submission{AssignmentID: a.ID, UserID: u.ID, Language: "python", Code: "print(input())", Verdict: verdict,
		TestCasesPassed: passed, TotalTestCases: total, Score: score}
	s.CreatedAt = at
	mustCreate(t, e.f.db, &s)
	return s
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var ke *apperr.KnownError
	if !errors.As(err, &ke) || ke.Code != code {
		t.Fatalf("err=%v, muốn mã %s", err, code)
	}
}

func (e *manageEnv) gradesOf(t *testing.T, a model.Assignment) map[uuid.UUID][]model.Grade {
	t.Helper()
	var gs []model.Grade
	if err := e.f.db.Where("assignment_id = ?", a.ID).Find(&gs).Error; err != nil {
		t.Fatal(err)
	}
	out := map[uuid.UUID][]model.Grade{}
	for _, g := range gs {
		out[g.StudentID] = append(out[g.StudentID], g)
	}
	return out
}

func twoTests() []model.TestCase {
	return []model.TestCase{{Input: "1", ExpectedOutput: "1"}, {Input: "2", ExpectedOutput: "2", IsHidden: true}}
}

// ---------------------------------------------------------------------------

func TestAssignmentManage_AuthzOtherTeacherAndStudent(t *testing.T) {
	e := newManageEnv(t)
	ctx := context.Background()
	now := time.Now()
	a := e.assignment(t, model.Assignment{IsPublished: true, EndTime: tptr(now.Add(-48 * time.Hour))}, twoTests()...)

	// Giảng viên lớp khác: không thấy bài (404), không thấy trong việc cần làm / danh sách.
	calls := map[string]func(uuid.UUID) error{
		"stats":  func(u uuid.UUID) error { _, err := e.svc.Stats(ctx, a.ID, u, false); return err },
		"roster": func(u uuid.UUID) error { _, err := e.svc.Roster(ctx, a.ID, u, false, "", 1, 20); return err },
		"remind": func(u uuid.UUID) error {
			_, err := e.svc.Remind(ctx, a.ID, u, false, dto.RemindAssignmentDTO{})
			return err
		},
		"finalize": func(u uuid.UUID) error {
			_, err := e.svc.FinalizeGrades(ctx, a.ID, u, false, dto.FinalizeAssignmentGradesDTO{})
			return err
		},
		"zero": func(u uuid.UUID) error {
			_, err := e.svc.ZeroGrades(ctx, a.ID, u, false, dto.ZeroGradesDTO{})
			return err
		},
		"extend": func(u uuid.UUID) error {
			_, err := e.svc.Extend(ctx, a.ID, u, false, dto.ExtendAssignmentDTO{EndTime: now.Add(time.Hour).Format(time.RFC3339)})
			return err
		},
		"close": func(u uuid.UUID) error { _, err := e.svc.Close(ctx, a.ID, u, false); return err },
		"duplicate": func(u uuid.UUID) error {
			_, err := e.svc.Duplicate(ctx, a.ID, u, false, dto.DuplicateAssignmentDTO{ClassID: e.otherClass.ID.String()})
			return err
		},
		"regrade": func(u uuid.UUID) error { _, err := e.svc.RequestRegrade(ctx, a.ID, u, false); return err },
	}
	for name, call := range calls {
		if err := call(e.stranger.ID); !errors.Is(err, errManageAssignmentNotFound) {
			t.Errorf("%s bởi giảng viên lạ: err=%v, muốn 404", name, err)
		}
		// Học viên của lớp xem được bài nhưng không quản lý: 403.
		if err := call(e.s1.ID); !errors.Is(err, errManageAssignmentDenied) {
			t.Errorf("%s bởi học viên: err=%v, muốn 403", name, err)
		}
	}
	todo, err := e.svc.Todo(ctx, e.stranger.ID, ManageScope{}, nil, 20)
	if err != nil || todo.BadgeCount != 0 || todo.OverdueMissing.Count != 0 {
		t.Fatalf("việc cần làm của giảng viên lạ lộ bài người khác: %+v err=%v", todo, err)
	}
	list, err := e.svc.ListAssignments(ctx, e.stranger.ID, TeacherAssignmentQuery{ClassID: &e.class.ID})
	if err != nil || list.Total != 0 {
		t.Fatalf("danh sách lọc theo lớp người khác: total=%d err=%v", list.Total, err)
	}
	// Chủ bài nhân bản sang lớp không quản lý: 404 lớp.
	if _, err := e.svc.Duplicate(ctx, a.ID, e.owner.ID, false, dto.DuplicateAssignmentDTO{ClassID: e.otherClass.ID.String()}); !errors.Is(err, errTargetClassNotFound) {
		t.Fatalf("nhân bản sang lớp người khác: err=%v", err)
	}
	// Yêu cầu gia hạn của bài người khác: 404.
	er := model.ExtensionRequest{AssignmentID: a.ID, StudentID: e.s1.ID, Reason: "ốm", RequestedDays: 1, RequestedUntil: tptr(now.Add(24 * time.Hour)), Status: model.ExtensionPending}
	mustCreate(t, e.f.db, &er)
	if _, err := e.svc.DecideExtensionRequest(ctx, er.ID, e.stranger.ID, false, true, dto.DecideExtensionRequestDTO{}); !errors.Is(err, errExtensionNotFound) {
		t.Fatalf("duyệt gia hạn bài người khác: err=%v", err)
	}
}

func TestAssignmentManage_TodoBucketsAndBadge(t *testing.T) {
	e := newManageEnv(t)
	ctx := context.Background()
	now := time.Now()

	awaiting := e.assignment(t, model.Assignment{Title: "chờ chốt", IsPublished: true, EndTime: tptr(now.Add(5 * 24 * time.Hour))}, twoTests()...)
	e.submission(t, awaiting, e.s1, model.VerdictAccepted, 2, 2, 100, now.Add(-time.Hour))
	overdue := e.assignment(t, model.Assignment{Title: "quá hạn", IsPublished: true, EndTime: tptr(now.Add(-48 * time.Hour))}, twoTests()...)
	soon := e.assignment(t, model.Assignment{Title: "sắp hạn", IsPublished: true, EndTime: tptr(now.Add(10 * time.Hour))}, twoTests()...)
	stuck := e.assignment(t, model.Assignment{Title: "kẹt", IsPublished: true, EndTime: tptr(now.Add(6 * 24 * time.Hour))}, twoTests()...)
	e.submission(t, stuck, e.s1, model.VerdictPending, 0, 0, 0, now.Add(-time.Hour))
	e.submission(t, stuck, e.s2, VerdictJudgeUnavailable, 0, 0, 0, now.Add(-time.Hour))
	draft := e.assignment(t, model.Assignment{Title: "nháp", IsPublished: false, EndTime: tptr(now.Add(24 * time.Hour))})
	mustCreate(t, e.f.db, &model.ExtensionRequest{AssignmentID: overdue.ID, StudentID: e.s3.ID, Reason: "ốm", RequestedDays: 2, RequestedUntil: tptr(now.Add(24 * time.Hour)), Status: model.ExtensionPending})
	// Bài sắp hạn có một bài nộp đang chấm (mới tạo) -> không kẹt.
	e.submission(t, soon, e.s1, model.VerdictPending, 0, 0, 0, now)

	todo, err := e.svc.Todo(ctx, e.owner.ID, ManageScope{}, nil, 20)
	if err != nil {
		t.Fatal(err)
	}
	ids := func(b dto.TodoBucket[dto.TeacherAssignmentItem]) map[uuid.UUID]dto.TeacherAssignmentItem {
		out := map[uuid.UUID]dto.TeacherAssignmentItem{}
		for _, it := range b.Items {
			out[it.ID] = it
		}
		return out
	}
	if it, ok := ids(todo.AwaitingFinalization)[awaiting.ID]; !ok || it.AwaitingFinalization != 1 || todo.AwaitingFinalization.Count != 1 {
		t.Errorf("chờ chốt: %+v", todo.AwaitingFinalization)
	}
	if it, ok := ids(todo.OverdueMissing)[overdue.ID]; !ok || it.NotSubmittedCount != 3 || todo.OverdueMissing.Count != 1 {
		t.Errorf("quá hạn chưa nộp: %+v", todo.OverdueMissing)
	}
	if it, ok := ids(todo.DueSoon)[soon.ID]; !ok || it.SubmittedCount != 1 || it.StudentCount != 3 {
		t.Errorf("sắp hạn: %+v", todo.DueSoon)
	}
	if it, ok := ids(todo.StuckSubmissions)[stuck.ID]; !ok || it.StuckPendingCount != 1 || it.JudgeErrorCount != 1 || todo.StuckSubmissions.Count != 1 {
		t.Errorf("kẹt/lỗi chấm: %+v", todo.StuckSubmissions)
	}
	if _, ok := ids(todo.Unpublished)[draft.ID]; !ok {
		t.Errorf("nháp: %+v", todo.Unpublished)
	}
	if todo.PendingExtensions.Count != 1 || len(todo.PendingExtensions.Items) != 1 || todo.PendingExtensions.Items[0].StudentID != e.s3.ID {
		t.Errorf("gia hạn chờ duyệt: %+v", todo.PendingExtensions)
	}
	// Badge = gia hạn + chờ chốt + quá hạn chưa nộp + kẹt; KHÔNG tính sắp hạn, nháp.
	if todo.BadgeCount != 4 {
		t.Errorf("badge=%d, muốn 4", todo.BadgeCount)
	}
	count, err := e.svc.TodoCount(ctx, e.owner.ID, ManageScope{})
	if err != nil || count.BadgeCount != todo.BadgeCount || count.DueSoon != 1 || count.Unpublished != 1 {
		t.Fatalf("todo/count=%+v err=%v", count, err)
	}

	// Cho 0 điểm cả lớp ở bài quá hạn -> bài rời nhóm quá hạn chưa xử lý.
	if _, err := e.svc.ZeroGrades(ctx, overdue.ID, e.owner.ID, false, dto.ZeroGradesDTO{}); err != nil {
		t.Fatal(err)
	}
	count, _ = e.svc.TodoCount(ctx, e.owner.ID, ManageScope{})
	if count.OverdueMissing != 0 {
		t.Errorf("đã cho 0 điểm mà vẫn còn quá hạn chưa nộp: %+v", count)
	}

	// Danh sách lọc + đếm.
	list, err := e.svc.ListAssignments(ctx, e.owner.ID, TeacherAssignmentQuery{ClassID: &e.class.ID, Statuses: []string{"awaiting_finalization"}})
	if err != nil {
		t.Fatal(err)
	}
	if list.Total != 1 || list.Items[0].ID != awaiting.ID {
		t.Errorf("lọc chờ chốt: total=%d items=%+v", list.Total, list.Items)
	}
	list, err = e.svc.ListAssignments(ctx, e.owner.ID, TeacherAssignmentQuery{Statuses: []string{"draft"}})
	if err != nil || list.Total != 1 || list.Items[0].ID != draft.ID {
		t.Errorf("lọc nháp: %+v err=%v", list, err)
	}
	if _, err := e.svc.ListAssignments(ctx, e.owner.ID, TeacherAssignmentQuery{Statuses: []string{"bogus"}}); err == nil {
		t.Error("status lạ phải bị từ chối")
	}
	all, err := e.svc.ListAssignments(ctx, e.owner.ID, TeacherAssignmentQuery{PageSize: 2, Sort: "title_asc"})
	if err != nil || all.Total != 5 || len(all.Items) != 2 {
		t.Errorf("phân trang: total=%d len=%d err=%v", all.Total, len(all.Items), err)
	}
}

func TestAssignmentManage_LastSubmissionOnlyAndFinalize(t *testing.T) {
	e := newManageEnv(t)
	ctx := context.Background()
	now := time.Now()
	a := e.assignment(t, model.Assignment{Title: "Tổng", IsPublished: true, EndTime: tptr(now.Add(-time.Hour))}, twoTests()...)
	// s1: sai rồi đúng -> lần cuối đạt. s2: đúng rồi sai -> lần cuối KHÔNG đạt. s3: đạt nhưng đã có điểm nhập tay chưa chốt.
	e.submission(t, a, e.s1, model.VerdictWrongAnswer, 1, 2, 50, now.Add(-3*time.Hour))
	e.submission(t, a, e.s1, model.VerdictAccepted, 2, 2, 90, now.Add(-2*time.Hour))
	e.submission(t, a, e.s2, model.VerdictAccepted, 2, 2, 100, now.Add(-3*time.Hour))
	e.submission(t, a, e.s2, model.VerdictWrongAnswer, 1, 2, 50, now.Add(-2*time.Hour))
	e.submission(t, a, e.s3, model.VerdictAccepted, 2, 2, 100, now.Add(-2*time.Hour))
	e.submission(t, a, e.departed, model.VerdictAccepted, 2, 2, 100, now.Add(-2*time.Hour))
	manual := model.Grade{StudentID: e.s3.ID, ClassID: e.class.ID, AssignmentID: &a.ID, GradeType: model.GradeAssignment, Title: "Bài tập: Tổng",
		Score: decimal.NewFromInt(7), MaxScore: decimal.NewFromInt(10), Weight: decimal.NewFromInt(1), GradedBy: e.owner.ID, GradedAt: now}
	mustCreate(t, e.f.db, &manual)
	// Điểm tổng kết có chỉnh tay chữ/GPA (PR #240), lớp CHƯA chốt.
	letter, gpa := "A+", decimal.RequireFromString("4.00")
	fg := model.FinalGrade{StudentID: e.s1.ID, ClassID: e.class.ID, WeightedAverage: decimal.NewFromInt(5), LetterGrade: &letter, GPA: &gpa,
		LetterGradeOverridden: true, GPAOverridden: true, Status: "in_progress", CalculatedAt: now}
	mustCreate(t, e.f.db, &fg)

	stats, err := e.svc.Stats(ctx, a.ID, e.owner.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if stats.SubmittedCount != 3 || stats.AcceptedCount != 2 || stats.StudentCount != 3 {
		t.Errorf("thống kê theo bài nộp cuối: submitted=%d accepted=%d students=%d", stats.SubmittedCount, stats.AcceptedCount, stats.StudentCount)
	}
	roster, err := e.svc.Roster(ctx, a.ID, e.owner.ID, false, "", 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range roster.Items {
		if r.StudentID == e.departed.ID {
			t.Error("học viên đã rời lớp vẫn có trong danh sách")
		}
		if r.StudentID == e.s2.ID && (r.Submission == nil || r.Submission.Verdict != string(model.VerdictWrongAnswer) || r.Attempts != 2) {
			t.Errorf("s2 phải theo bài nộp cuối (sai), 2 lần nộp: %+v", r)
		}
	}

	// Xem trước: không ghi gì.
	preview, err := e.svc.FinalizeGrades(ctx, a.ID, e.owner.ID, false, dto.FinalizeAssignmentGradesDTO{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if !preview.DryRun || preview.Finalized != 2 || preview.Created != 1 || preview.KeptManual != 1 || len(preview.Items) != 2 {
		t.Fatalf("xem trước: %+v", preview)
	}
	if gs := e.gradesOf(t, a); len(gs[e.s1.ID]) != 0 || gs[e.s3.ID][0].IsFinal {
		t.Fatalf("xem trước đã ghi điểm: %+v", gs)
	}
	reasons := map[uuid.UUID]string{}
	for _, s := range preview.Skipped {
		reasons[s.StudentID] = s.Reason
	}
	if reasons[e.s2.ID] != "not_accepted" {
		t.Errorf("s2 (bài cuối sai) phải bị bỏ qua not_accepted: %+v", preview.Skipped)
	}

	res, err := e.svc.FinalizeGrades(ctx, a.ID, e.owner.ID, false, dto.FinalizeAssignmentGradesDTO{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Finalized != 2 || res.Created != 1 || res.KeptManual != 1 {
		t.Fatalf("chốt: %+v", res)
	}
	gs := e.gradesOf(t, a)
	if len(gs[e.s1.ID]) != 1 || !gs[e.s1.ID][0].IsFinal || !gs[e.s1.ID][0].Score.Equal(decimal.RequireFromString("9")) || gs[e.s1.ID][0].Title != "Bài tập: Tổng" {
		t.Errorf("s1: %+v", gs[e.s1.ID])
	}
	if len(gs[e.s3.ID]) != 1 || !gs[e.s3.ID][0].IsFinal || !gs[e.s3.ID][0].Score.Equal(decimal.NewFromInt(7)) {
		t.Errorf("s3 phải giữ điểm nhập tay 7 và được chốt: %+v", gs[e.s3.ID])
	}
	if len(gs[e.s2.ID]) != 0 || len(gs[e.departed.ID]) != 0 {
		t.Errorf("s2 / học viên đã rời lớp không được chốt: %+v", gs)
	}
	var after model.FinalGrade
	if err := e.f.db.First(&after, "id = ?", fg.ID).Error; err != nil {
		t.Fatal(err)
	}
	if after.LetterGrade == nil || *after.LetterGrade != "A+" || !after.LetterGradeOverridden || !after.GPAOverridden || !after.GPA.Equal(gpa) {
		t.Errorf("chốt điểm bài làm mất chỉnh tay điểm tổng kết: %+v", after)
	}
	// Chốt lại: đã chốt -> already_final, không tạo trùng.
	again, err := e.svc.FinalizeGrades(ctx, a.ID, e.owner.ID, false, dto.FinalizeAssignmentGradesDTO{})
	if err != nil || again.Finalized != 0 {
		t.Fatalf("chốt lần hai: %+v err=%v", again, err)
	}
	// Lớp đã chốt tổng kết: 409 GRADES_FINALIZED.
	e.f.db.Model(&model.FinalGrade{}).Where("id = ?", fg.ID).Update("finalized_at", now)
	e.f.db.Model(&model.Grade{}).Where("assignment_id = ?", a.ID).Update("is_final", false)
	if _, err := e.svc.FinalizeGrades(ctx, a.ID, e.owner.ID, false, dto.FinalizeAssignmentGradesDTO{}); !errors.Is(err, ErrGradesFinalized) {
		t.Fatalf("lớp đã chốt tổng kết: err=%v", err)
	}
}

func TestAssignmentManage_RemindCooldown(t *testing.T) {
	e := newManageEnv(t)
	ctx := context.Background()
	now := time.Now()
	a := e.assignment(t, model.Assignment{IsPublished: true, EndTime: tptr(now.Add(24 * time.Hour))}, twoTests()...)
	e.submission(t, a, e.s1, model.VerdictAccepted, 2, 2, 100, now.Add(-time.Hour))

	res, err := e.svc.Remind(ctx, a.ID, e.owner.ID, false, dto.RemindAssignmentDTO{Message: "Cố lên"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Reminded) != 2 || res.CooldownHours != 24 {
		t.Fatalf("nhắc cả lớp: %+v", res)
	}
	sent := e.notifier.ofType(model.NotificationTypeAssignmentReminder)
	if len(sent) != 1 || len(sent[0].UserIDs) != 2 {
		t.Fatalf("thông báo nhắc: %+v", sent)
	}
	for _, u := range sent[0].UserIDs {
		if u == e.parent.ID || u == e.s1.ID {
			t.Fatalf("nhắc nộp chỉ gửi học viên chưa nộp, không gửi phụ huynh/người đã nộp: %v", sent[0].UserIDs)
		}
	}
	// Nhắc lại ngay: hết cửa sổ -> 409 REMINDER_COOLDOWN, không gửi thêm.
	_, err = e.svc.Remind(ctx, a.ID, e.owner.ID, false, dto.RemindAssignmentDTO{})
	wantCode(t, err, "REMINDER_COOLDOWN")
	// Nhắc riêng người đã nộp: bỏ qua already_submitted; ai cũng bỏ qua -> NOTHING_TO_REMIND.
	_, err = e.svc.Remind(ctx, a.ID, e.owner.ID, false, dto.RemindAssignmentDTO{StudentIDs: []string{e.s1.ID.String()}})
	wantCode(t, err, "NOTHING_TO_REMIND")
	// Học viên không thuộc lớp.
	_, err = e.svc.Remind(ctx, a.ID, e.owner.ID, false, dto.RemindAssignmentDTO{StudentIDs: []string{e.departed.ID.String()}})
	wantCode(t, err, "STUDENT_NOT_IN_CLASS")
	// Nhắc song song cùng lúc: chỉ một lần ghi.
	var wg sync.WaitGroup
	e.svc.now = func() time.Time { return now.Add(25 * time.Hour) }
	okCount := 0
	var mu sync.Mutex
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if r, err := e.svc.Remind(ctx, a.ID, e.owner.ID, false, dto.RemindAssignmentDTO{StudentIDs: []string{e.s2.ID.String()}}); err == nil && len(r.Reminded) == 1 {
				mu.Lock()
				okCount++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if okCount != 1 {
		t.Fatalf("nhắc song song sau 25 giờ: %d lần thành công, muốn 1", okCount)
	}
	hist, err := e.svc.Reminders(ctx, a.ID, e.owner.ID, false)
	if err != nil || len(hist) != 3 {
		t.Fatalf("lịch sử nhắc: %d dòng err=%v, muốn 3", len(hist), err)
	}
}

func TestAssignmentManage_OverdueParentNotifiedOnce(t *testing.T) {
	e := newManageEnv(t)
	ctx := context.Background()
	now := time.Now()
	a := e.assignment(t, model.Assignment{Title: "Quá hạn", IsPublished: true, EndTime: tptr(now.Add(-2 * time.Hour))}, twoTests()...)
	e.submission(t, a, e.s1, model.VerdictAccepted, 2, 2, 100, now.Add(-3*time.Hour))
	// Bài chưa hết hạn / chưa công bố: không báo.
	e.assignment(t, model.Assignment{IsPublished: true, EndTime: tptr(now.Add(time.Hour))})
	e.assignment(t, model.Assignment{IsPublished: false, EndTime: tptr(now.Add(-time.Hour))})

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := e.svc.RunOverdueParentSweep(ctx, now); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if _, err := e.svc.RunOverdueParentSweep(ctx, now.Add(15*time.Minute)); err != nil {
		t.Fatal(err)
	}
	sent := e.notifier.ofType(model.NotificationTypeChildAssignmentOverdue)
	if len(sent) != 1 || len(sent[0].UserIDs) != 1 || sent[0].UserIDs[0] != e.parent.ID {
		t.Fatalf("báo phụ huynh quá hạn: %+v, muốn đúng 1 thông báo cho phụ huynh của s2", sent)
	}
	var marks int64
	e.f.db.Model(&model.AssignmentOverdueParentNotice{}).Where("assignment_id = ?", a.ID).Count(&marks)
	if marks != 2 { // s2 (có phụ huynh) + s3 (không phụ huynh); s1 đã nộp
		t.Fatalf("dấu đã báo: %d, muốn 2", marks)
	}
}

func TestAssignmentManage_ExtendCloseAndExtensions(t *testing.T) {
	e := newManageEnv(t)
	ctx := context.Background()
	now := time.Now()
	a := e.assignment(t, model.Assignment{IsPublished: true, EndTime: tptr(now.Add(time.Hour))}, twoTests()...)

	// Học viên xin gia hạn; xin trùng -> 409.
	req := dto.CreateExtensionRequestDTO{Reason: "ốm", RequestedUntil: now.Add(72 * time.Hour).Format(time.RFC3339)}
	er, err := e.svc.CreateExtensionRequest(ctx, a.ID, e.s1.ID, req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CreateExtensionRequest(ctx, a.ID, e.s1.ID, req); !errors.Is(err, errExtensionExists) {
		t.Fatalf("xin trùng: err=%v", err)
	}
	if _, err := e.svc.CreateExtensionRequest(ctx, a.ID, e.departed.ID, req); err == nil {
		t.Fatal("học viên đã rời lớp xin gia hạn được")
	}
	own, err := e.svc.ListExtensionRequests(ctx, a.ID, e.s2.ID, false, "")
	if err != nil || len(own) != 0 {
		t.Fatalf("học viên khác thấy yêu cầu của s1: %+v err=%v", own, err)
	}
	if _, err := e.svc.DecideExtensionRequest(ctx, er.ID, e.owner.ID, false, true, dto.DecideExtensionRequestDTO{}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.DecideExtensionRequest(ctx, er.ID, e.owner.ID, false, false, dto.DecideExtensionRequestDTO{}); !errors.Is(err, errExtensionNotPending) {
		t.Fatalf("duyệt lại: err=%v", err)
	}
	if len(e.notifier.ofType(model.NotificationTypeAssignmentExtensionDecided)) != 1 {
		t.Fatal("thiếu thông báo kết quả gia hạn")
	}

	// Đóng sớm: s2 không nộp được, s1 (có gia hạn riêng) vẫn nộp được.
	if _, err := e.svc.Close(ctx, a.ID, e.owner.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Close(ctx, a.ID, e.owner.ID, false); err == nil {
		t.Fatal("đóng lần hai phải lỗi")
	}
	submit := func(u model.User) error {
		_, err := e.submissions.Submit(ctx, false, dto.CreateSubmissionDTO{AssignmentID: a.ID.String(), UserID: u.ID.String(), Language: "python", Code: "print(input())"})
		return err
	}
	if err := submit(e.s2); !errors.Is(err, ErrAssignmentClosed) {
		t.Fatalf("nộp bài đã đóng: err=%v", err)
	}
	if err := submit(e.s1); err != nil {
		t.Fatalf("học viên có gia hạn riêng nộp bài đã đóng: %v", err)
	}
	// Mở lại + gia hạn cả lớp tới +24h: gia hạn riêng của s1 (+72h) muộn hơn nên vẫn giữ.
	if _, err := e.svc.Reopen(ctx, a.ID, e.owner.ID, false); err != nil {
		t.Fatal(err)
	}
	ref, err := e.svc.Extend(ctx, a.ID, e.owner.ID, false, dto.ExtendAssignmentDTO{EndTime: now.Add(24 * time.Hour).Format(time.RFC3339)})
	if err != nil || ref.EndTime == nil || ref.ClosedAt != nil {
		t.Fatalf("gia hạn cả lớp: %+v err=%v", ref, err)
	}
	until, err := e.svc.ApprovedExtensionUntil(ctx, a.ID, e.s1.ID)
	if err != nil || until == nil || !until.After(now.Add(48*time.Hour)) {
		t.Fatalf("gia hạn riêng muộn hơn phải giữ: %v err=%v", until, err)
	}
	if _, err := e.svc.Extend(ctx, a.ID, e.owner.ID, false, dto.ExtendAssignmentDTO{EndTime: now.Add(-time.Hour).Format(time.RFC3339)}); !errors.Is(err, errManageDueInPast) {
		t.Fatalf("gia hạn về quá khứ: err=%v", err)
	}
	if len(e.notifier.ofType(model.NotificationTypeAssignmentDeadlineChanged)) != 3 {
		t.Fatalf("thông báo đổi hạn: %d, muốn 3 (đóng, mở, gia hạn)", len(e.notifier.ofType(model.NotificationTypeAssignmentDeadlineChanged)))
	}
}

func TestAssignmentManage_DuplicateToAnotherClass(t *testing.T) {
	e := newManageEnv(t)
	ctx := context.Background()
	now := time.Now()
	a := e.assignment(t, model.Assignment{Title: "Gốc", IsPublished: true, EndTime: tptr(now.Add(-time.Hour)), LatePenaltyPercent: 10}, twoTests()...)
	e.submission(t, a, e.s1, model.VerdictAccepted, 2, 2, 100, now.Add(-2*time.Hour))
	mustCreate(t, e.f.db, &model.TeacherClass{TeacherID: e.coOwner.ID, ClassID: e.class2.ID, Role: "primary"})

	end := now.Add(7 * 24 * time.Hour).Format(time.RFC3339)
	cp, err := e.svc.Duplicate(ctx, a.ID, e.owner.ID, false, dto.DuplicateAssignmentDTO{ClassID: e.class2.ID.String(), EndTime: &end})
	if err != nil {
		t.Fatal(err)
	}
	var got model.Assignment
	if cp.TestCaseCount != 2 || cp.HiddenTestCaseCount != 1 {
		t.Errorf("phản hồi nhân bản: %+v", cp)
	}
	if err := e.f.db.Preload("TestCases").First(&got, "id = ?", cp.Assignment.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.ClassID == nil || *got.ClassID != e.class2.ID || got.IsPublished || got.Title != "Gốc" || got.LatePenaltyPercent != 10 || got.EndTime == nil {
		t.Errorf("bản sao: %+v", got)
	}
	hidden := 0
	for _, tc := range got.TestCases {
		if tc.IsHidden {
			hidden++
		}
	}
	if len(got.TestCases) != 2 || hidden != 1 {
		t.Errorf("test case sao: %d (ẩn %d), muốn 2 (ẩn 1)", len(got.TestCases), hidden)
	}
	var subs int64
	e.f.db.Model(&model.Submission{}).Where("assignment_id = ?", cp.Assignment.ID).Count(&subs)
	if subs != 0 {
		t.Errorf("bản sao có %d bài nộp", subs)
	}
	// Bài gốc giữ nguyên test.
	var srcTests int64
	e.f.db.Model(&model.TestCase{}).Where("assignment_id = ?", a.ID).Count(&srcTests)
	if srcTests != 2 {
		t.Errorf("bài gốc còn %d test", srcTests)
	}
	// Giảng viên phụ của lớp đích (không quản lý bài gốc): 403 trên bài gốc.
	if _, err := e.svc.Duplicate(ctx, a.ID, e.coOwner.ID, false, dto.DuplicateAssignmentDTO{ClassID: e.class2.ID.String()}); err == nil {
		t.Error("người không quản lý bài gốc nhân bản được")
	}
	// Lớp đích đã lưu trữ.
	e.f.db.Model(&model.Class{}).Where("id = ?", e.class2.ID).Update("status", "archived")
	if _, err := e.svc.Duplicate(ctx, a.ID, e.owner.ID, false, dto.DuplicateAssignmentDTO{ClassID: e.class2.ID.String()}); err == nil {
		t.Error("nhân bản sang lớp đã lưu trữ được")
	}
}

func TestAssignmentManage_TestCaseChangeTriggersRegrade(t *testing.T) {
	e := newManageEnv(t)
	ctx := context.Background()
	now := time.Now()
	a := e.assignment(t, model.Assignment{IsPublished: true, EndTime: tptr(now.Add(24 * time.Hour))}, twoTests()...)
	old := e.submission(t, a, e.s1, model.VerdictAccepted, 2, 2, 100, now.Add(-3*time.Hour))
	latest := e.submission(t, a, e.s1, model.VerdictAccepted, 2, 2, 100, now.Add(-2*time.Hour))
	other := e.submission(t, a, e.s2, model.VerdictAccepted, 2, 2, 100, now.Add(-2*time.Hour))

	// Thêm test mới (expected "x" -> mọi bài trượt test này): bài nộp mới nhất của từng người được chấm lại.
	if _, err := e.assignments.AddTestCase(ctx, a.ID, dto.CreateTestCaseDTO{Input: "3", ExpectedOutput: "x"}); err != nil {
		t.Fatal(err)
	}
	e.svc.waitRegrade()
	load := func(id uuid.UUID) model.Submission {
		var s model.Submission
		if err := e.f.db.First(&s, "id = ?", id).Error; err != nil {
			t.Fatal(err)
		}
		return s
	}
	for _, id := range []uuid.UUID{latest.ID, other.ID} {
		s := load(id)
		if s.Verdict != model.VerdictWrongAnswer || s.TotalTestCases != 3 || s.TestCasesPassed != 2 || s.RegradeRequestedAt != nil {
			t.Errorf("bài %s sau chấm lại: verdict=%s %d/%d mark=%v", id, s.Verdict, s.TestCasesPassed, s.TotalTestCases, s.RegradeRequestedAt)
		}
	}
	if s := load(old.ID); s.Verdict != model.VerdictAccepted || s.TotalTestCases != 2 {
		t.Errorf("bài nộp cũ không được chấm lại: %+v", s.Verdict)
	}

	// Máy chấm sập: giữ verdict cũ và giữ dấu; sweep chấm lại khi máy chấm hồi phục.
	e.judge.mu.Lock()
	e.judge.fail = errors.New("connection refused")
	e.judge.mu.Unlock()
	tests, _ := repository.NewTestCaseRepository(e.f.db).GetByAssignment(ctx, a.ID)
	var bad uuid.UUID
	for _, tc := range tests {
		if tc.ExpectedOutput == "x" {
			bad = tc.ID
		}
	}
	if err := e.assignments.DeleteTestCase(ctx, a.ID, bad); err != nil {
		t.Fatal(err)
	}
	e.svc.waitRegrade()
	if s := load(latest.ID); s.Verdict != model.VerdictWrongAnswer || s.RegradeRequestedAt == nil {
		t.Fatalf("máy chấm sập: verdict=%s mark=%v (muốn giữ verdict cũ + dấu)", s.Verdict, s.RegradeRequestedAt)
	}
	e.judge.mu.Lock()
	e.judge.fail = nil
	e.judge.mu.Unlock()
	if err := e.svc.RunRegradeSweep(ctx); err != nil {
		t.Fatal(err)
	}
	e.svc.waitRegrade()
	if s := load(latest.ID); s.Verdict != model.VerdictAccepted || s.TotalTestCases != 2 || s.RegradeRequestedAt != nil {
		t.Fatalf("sweep sau khi máy chấm hồi phục: verdict=%s %d/%d mark=%v", s.Verdict, s.TestCasesPassed, s.TotalTestCases, s.RegradeRequestedAt)
	}

	// Chấm lại tay: bài không phải code -> 400.
	mc := e.assignment(t, model.Assignment{IsPublished: true, Language: []string{"json"}})
	if _, err := e.svc.RequestRegrade(ctx, mc.ID, e.owner.ID, false); !errors.Is(err, errNotAutoJudged) {
		t.Fatalf("chấm lại bài trắc nghiệm: err=%v", err)
	}
	res, err := e.svc.RequestRegrade(ctx, a.ID, e.owner.ID, false)
	if err != nil || res.Marked != 2 {
		t.Fatalf("chấm lại tay: %+v err=%v", res, err)
	}
	e.svc.waitRegrade()
}

func TestAssignmentManage_ZeroGradesReversibleUntilFinal(t *testing.T) {
	e := newManageEnv(t)
	ctx := context.Background()
	now := time.Now()
	open := e.assignment(t, model.Assignment{IsPublished: true, EndTime: tptr(now.Add(time.Hour))})
	if _, err := e.svc.ZeroGrades(ctx, open.ID, e.owner.ID, false, dto.ZeroGradesDTO{}); err == nil {
		t.Fatal("cho 0 điểm bài chưa quá hạn")
	}
	a := e.assignment(t, model.Assignment{Title: "Trễ", IsPublished: true, EndTime: tptr(now.Add(-time.Hour))}, twoTests()...)
	e.submission(t, a, e.s1, model.VerdictAccepted, 2, 2, 100, now.Add(-2*time.Hour))
	res, err := e.svc.ZeroGrades(ctx, a.ID, e.owner.ID, false, dto.ZeroGradesDTO{})
	if err != nil || len(res.Affected) != 2 {
		t.Fatalf("cho 0 điểm: %+v err=%v", res, err)
	}
	gs := e.gradesOf(t, a)
	if len(gs[e.s2.ID]) != 1 || !gs[e.s2.ID][0].Score.IsZero() || gs[e.s2.ID][0].IsFinal || len(gs[e.s1.ID]) != 0 {
		t.Fatalf("điểm 0: %+v", gs)
	}
	if len(e.notifier.ofType(model.NotificationTypeChildAssignmentOverdue)) != 0 {
		t.Fatal("cho 0 điểm không được báo phụ huynh")
	}
	// Gọi lại: đã có điểm -> has_grade.
	again, err := e.svc.ZeroGrades(ctx, a.ID, e.owner.ID, false, dto.ZeroGradesDTO{StudentIDs: []string{e.s2.ID.String()}})
	if err != nil || len(again.Affected) != 0 || len(again.Skipped) != 1 || again.Skipped[0].Reason != "has_grade" {
		t.Fatalf("cho 0 điểm lần hai: %+v err=%v", again, err)
	}
	// Hoàn tác s2; chốt điểm s3 rồi hoàn tác -> grade_final.
	if r, err := e.svc.UndoZeroGrades(ctx, a.ID, e.owner.ID, false, dto.ZeroGradesUndoDTO{StudentIDs: []string{e.s2.ID.String()}}); err != nil || len(r.Affected) != 1 {
		t.Fatalf("gỡ 0 điểm: %+v err=%v", r, err)
	}
	e.f.db.Model(&model.Grade{}).Where("assignment_id = ? AND student_id = ?", a.ID, e.s3.ID).Update("is_final", true)
	r, err := e.svc.UndoZeroGrades(ctx, a.ID, e.owner.ID, false, dto.ZeroGradesUndoDTO{StudentIDs: []string{e.s3.ID.String()}})
	if err != nil || len(r.Affected) != 0 || len(r.Skipped) != 1 || r.Skipped[0].Reason != "grade_final" {
		t.Fatalf("gỡ điểm đã chốt: %+v err=%v", r, err)
	}
	gs = e.gradesOf(t, a)
	if len(gs[e.s2.ID]) != 0 || len(gs[e.s3.ID]) != 1 {
		t.Fatalf("sau hoàn tác: %+v", gs)
	}
	// Hoàn tác phải có danh sách học viên.
	if _, err := e.svc.UndoZeroGrades(ctx, a.ID, e.owner.ID, false, dto.ZeroGradesUndoDTO{}); err == nil {
		t.Fatal("hoàn tác không có student_ids được chấp nhận")
	}
}

// Mục việc cần làm / danh sách mang luật hạn nộp + zero_grade_allowed khớp với kết quả thật của ZeroGrades.
func TestAssignmentManage_TodoItemsCarryLateRules(t *testing.T) {
	e := newManageEnv(t)
	ctx := context.Background()
	now := time.Now()

	strict := e.assignment(t, model.Assignment{Title: "quá hạn cứng", IsPublished: true, EndTime: tptr(now.Add(-48 * time.Hour)), GracePeriodMinutes: 30})
	lateWindow := e.assignment(t, model.Assignment{Title: "còn hạn muộn", IsPublished: true, EndTime: tptr(now.Add(-24 * time.Hour)),
		AllowLateSubmission: true, MaxLateDays: 3, GracePeriodMinutes: 5})
	unlimited := e.assignment(t, model.Assignment{Title: "muộn không giới hạn", IsPublished: true, EndTime: tptr(now.Add(-5 * 24 * time.Hour)),
		AllowLateSubmission: true})
	// max_late_days = 0 (GORM bỏ giá trị 0 khi tạo, ghi lại bằng Update).
	if err := e.f.db.Model(&model.Assignment{}).Where("id = ?", unlimited.ID).Update("max_late_days", 0).Error; err != nil {
		t.Fatal(err)
	}
	closed := e.assignment(t, model.Assignment{Title: "đóng sớm", IsPublished: true, EndTime: tptr(now.Add(-24 * time.Hour)),
		AllowLateSubmission: true, MaxLateDays: 3, ClosedAt: tptr(now.Add(-time.Hour))})

	todo, err := e.svc.Todo(ctx, e.owner.ID, ManageScope{}, nil, 20)
	if err != nil {
		t.Fatal(err)
	}
	overdue := map[uuid.UUID]dto.TeacherAssignmentItem{}
	for _, it := range todo.OverdueMissing.Items {
		overdue[it.ID] = it
	}
	intp := func(v int) *int { return &v }
	want := []struct {
		a       model.Assignment
		late    bool
		maxDays *int
		grace   int
		allowed bool
		closed  bool
	}{
		{strict, false, intp(3), 30, true, false},
		{lateWindow, true, intp(3), 5, false, false},
		{unlimited, true, nil, 15, false, false},
		{closed, true, intp(3), 15, true, true},
	}
	for _, w := range want {
		it, ok := overdue[w.a.ID]
		if !ok {
			t.Errorf("%s: không ở overdue_missing: %+v", w.a.Title, todo.OverdueMissing)
			continue
		}
		maxOK := (w.maxDays == nil) == (it.MaxLateDays == nil) && (w.maxDays == nil || *w.maxDays == *it.MaxLateDays)
		if it.AllowLateSubmission != w.late || !maxOK || it.GracePeriodMinutes != w.grace || it.ZeroGradeAllowed != w.allowed ||
			(it.ClosedAt != nil) != w.closed {
			t.Errorf("%s: allow_late=%v max_late_days=%v grace=%d zero_grade_allowed=%v closed_at=%v", w.a.Title,
				it.AllowLateSubmission, it.MaxLateDays, it.GracePeriodMinutes, it.ZeroGradeAllowed, it.ClosedAt)
		}
		// Cờ phải khớp với kết quả thật của endpoint cho 0 điểm.
		_, zerr := e.svc.ZeroGrades(ctx, w.a.ID, e.owner.ID, false, dto.ZeroGradesDTO{})
		if w.allowed && zerr != nil {
			t.Errorf("%s: zero_grade_allowed=true nhưng ZeroGrades lỗi %v", w.a.Title, zerr)
		}
		if !w.allowed {
			wantCode(t, zerr, "ASSIGNMENT_NOT_OVERDUE")
		}
	}

	list, err := e.svc.ListAssignments(ctx, e.owner.ID, TeacherAssignmentQuery{ClassID: &e.class.ID, PageSize: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range list.Items {
		if it.ID == lateWindow.ID && (!it.AllowLateSubmission || it.MaxLateDays == nil || *it.MaxLateDays != 3 || it.ZeroGradeAllowed) {
			t.Errorf("danh sách: %+v", it)
		}
		if it.ID == strict.ID && !it.ZeroGradeAllowed {
			t.Errorf("danh sách (bài quá hạn cứng): %+v", it)
		}
	}
}

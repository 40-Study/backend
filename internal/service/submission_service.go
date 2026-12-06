package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

type SubmissionServiceInterface interface {
	// Submit/RunCode/RunCustomCode (S3): người gọi phải XEM được assignment (AssignmentService.CanView), không thì ErrAssignmentNotFound.
	Submit(ctx context.Context, isAdmin bool, req dto.CreateSubmissionDTO) (*model.Submission, error)
	GetByID(ctx context.Context, id, requesterID uuid.UUID, isAdmin bool) (*model.Submission, error)
	GetByAssignment(ctx context.Context, assignmentID, requesterID uuid.UUID, isAdmin bool, page, pageSize int) (*dto.SubmissionListDTO, error)
	GetByUser(ctx context.Context, userID, requesterID uuid.UUID, page, pageSize int) (*dto.SubmissionListDTO, error)
	GetUserSubmissionsForAssignment(ctx context.Context, assignmentID, userID uuid.UUID) ([]model.Submission, error)
	RunCode(ctx context.Context, requesterID uuid.UUID, isAdmin bool, req dto.RunCodeDTO) (*dto.RunCodeResponseDTO, error)
	RunCustomCode(ctx context.Context, requesterID uuid.UUID, isAdmin bool, req dto.RunCustomCodeDTO) (*dto.RunCodeResponseDTO, error)
	ExecuteCode(ctx context.Context, req dto.ExecuteCodeDTO) (*dto.ExecuteCodeResponseDTO, error)
	ProcessSubmission(ctx context.Context, submissionID uuid.UUID) error
}

type Judge0Client interface {
	Submit(ctx context.Context, req dto.Judge0SubmissionDTO) (*dto.Judge0ResponseDTO, error)
	GetResult(ctx context.Context, token string) (*dto.Judge0ResponseDTO, error)
}

type HTTPJudge0Client struct {
	baseURL    string
	httpClient *http.Client
}

func NewHTTPJudge0Client(baseURL string) *HTTPJudge0Client {
	return &HTTPJudge0Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{
			Timeout: judgeHTTPBackstop,
		},
	}
}

// createJudge0Request creates a Judge0 submission request
// cpuTimeLimit is per test case (not total assignment time), default 5 seconds, max 20 seconds
func createJudge0Request(sourceCode string, languageID int, stdin string, expectedOutput string, cpuTimeLimit int, memoryLimit int) dto.Judge0SubmissionDTO {
	// Rows saved before the 64 MB floor: never send a limit the runtimes cannot even start under.
	if memoryLimit < minJudgeMemoryMB*1024 {
		memoryLimit = minJudgeMemoryMB * 1024
	}
	return dto.Judge0SubmissionDTO{
		SourceCode:     sourceCode,
		LanguageID:     languageID,
		Stdin:          stdin,
		ExpectedOutput: expectedOutput,
		CPUTimeLimit:   judgeCPUSeconds(cpuTimeLimit),
		MemoryLimit:    memoryLimit,
	}
}

// judge0WireRequest adds the wall-clock limit derived from the CPU limit. Without it Judge0 uses its
// 20 s default, so a sleeping program costs 20 s per test and overruns the grading budget.
type judge0WireRequest struct {
	dto.Judge0SubmissionDTO
	WallTimeLimit float64 `json:"wall_time_limit"`
}

func (c *HTTPJudge0Client) Submit(ctx context.Context, req dto.Judge0SubmissionDTO) (*dto.Judge0ResponseDTO, error) {
	ctx, cancel := context.WithTimeout(ctx, judgeHTTPBackstop)
	defer cancel()
	wire := judge0WireRequest{Judge0SubmissionDTO: req, WallTimeLimit: judgeWallSeconds(req.CPUTimeLimit)}
	wire.SourceCode = base64.StdEncoding.EncodeToString([]byte(req.SourceCode))
	wire.Stdin = base64.StdEncoding.EncodeToString([]byte(req.Stdin))
	if req.ExpectedOutput != "" {
		wire.ExpectedOutput = base64.StdEncoding.EncodeToString([]byte(req.ExpectedOutput))
	}
	body, err := json.Marshal(wire)
	if err != nil {
		return nil, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/submissions?base64_encoded=true&wait=true&fields="+judge0ResultFields, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")

	got, err := c.do(httpReq)
	if err != nil {
		return nil, err
	}
	result := *got
	// Some installations enqueue even with wait=true. Poll that token, never create another job.
	for result.Status.ID <= 2 && result.Token != "" {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
		next, err := c.GetResult(ctx, result.Token)
		if err != nil {
			return nil, err
		}
		result = *next
	}
	if result.Status.ID < 3 {
		return nil, fmt.Errorf("invalid Judge0 status")
	}
	return &result, nil
}

func (c *HTTPJudge0Client) GetResult(ctx context.Context, token string) (*dto.Judge0ResponseDTO, error) {
	httpReq, err := http.NewRequestWithContext(ctx, "GET", c.baseURL+"/submissions/"+token+"?base64_encoded=true&fields="+judge0ResultFields, nil)
	if err != nil {
		return nil, err
	}
	return c.do(httpReq)
}

// judge0ResultFields: wall_time and exit_code are not in Judge0's default answer.
const judge0ResultFields = "token,stdout,stderr,compile_output,message,status,time,wall_time,memory,exit_code"

// judge0MaxAnswerBytes bounds one Judge0 answer (base64 stdout, stderr and compile output).
const judge0MaxAnswerBytes = 4 << 20

// errOutputTooLarge is the Stderr of a run whose output did not fit judge0MaxAnswerBytes.
const errOutputTooLarge = "Chương trình in ra quá nhiều dữ liệu (vượt giới hạn khoảng 3 MB) nên không chấm được. Hãy kiểm tra vòng lặp in kết quả."

// do sends one request and decodes the answer. An answer larger than judge0MaxAnswerBytes is the
// program printing too much: that is a runtime error of the submission, not a judge outage.
func (c *HTTPJudge0Client) do(httpReq *http.Request) (*dto.Judge0ResponseDTO, error) {
	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, judge0MaxAnswerBytes+1))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("judge0 status %d", resp.StatusCode)
	}
	if len(respBody) > judge0MaxAnswerBytes {
		return &dto.Judge0ResponseDTO{Status: dto.Judge0StatusDTO{ID: 12, Description: "Output Limit Exceeded"}, Stderr: errOutputTooLarge}, nil
	}
	var result dto.Judge0ResponseDTO
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, err
	}
	if err := decodeJudgeResult(&result); err != nil {
		return nil, err
	}
	return &result, nil
}

// ErrSubmissionForbidden: C-10 (audit 260909) — trước đây GetByID/GetByUser/GetMySubmissions
// không kiểm tra quyền, cho phép đọc/liệt kê bài nộp (và điểm) của bất kỳ ai.
var ErrSubmissionForbidden = errors.New("forbidden: not the owner")

type SubmissionService struct {
	repo          repository.SubmissionRepositoryInterface
	assignmentSvc AssignmentServiceInterface
	testCaseRepo  repository.TestCaseRepositoryInterface
	judge0Client  Judge0Client
	redis         *redis.Client
	cfg           *config.Config
	orgAccess     assignmentOrgAccess
	// points: điểm thưởng lần đầu đạt một bài tập, nối bằng SetPointAwards. nil = không cộng.
	points *PointAwardService
	// partnerGate: chặn nộp/chạy bài khi đối tác của lớp hết hạn phí sàn. nil = không chặn.
	partnerGate PartnerGate
	// extensions: hạn riêng đã duyệt của học viên (AssignmentManageService). nil = không có gia hạn riêng.
	extensions submissionExtensionLookup
}

// SetPartnerGate nối kiểm tra khoá phí sàn (gọi một lần lúc khởi tạo).
func (s *SubmissionService) SetPartnerGate(g PartnerGate) { s.partnerGate = g }

// requirePartnerActive: lớp của bài thuộc đối tác đang hết hạn phí sàn -> ErrPartnerLocked (admin không bị chặn).
func (s *SubmissionService) requirePartnerActive(ctx context.Context, assignmentID uuid.UUID, isAdmin bool) error {
	if !isAdmin && s.partnerGate != nil && s.partnerGate.AssignmentLocked(ctx, assignmentID) {
		return ErrPartnerLocked
	}
	return nil
}

func NewSubmissionService(
	repo repository.SubmissionRepositoryInterface,
	assignmentSvc AssignmentServiceInterface,
	testCaseRepo repository.TestCaseRepositoryInterface,
	redis *redis.Client,
	cfg *config.Config,
) *SubmissionService {
	judge0URL := "http://judge_server:2358"
	if cfg.Environment == "dev" {
		judge0URL = "http://localhost:2358"
	}

	if strings.TrimSpace(cfg.Judge0URL) != "" {
		judge0URL = cfg.Judge0URL
	}
	return &SubmissionService{
		repo:          repo,
		assignmentSvc: assignmentSvc,
		testCaseRepo:  testCaseRepo,
		judge0Client:  NewHTTPJudge0Client(judge0URL),
		redis:         redis,
		cfg:           cfg,
	}
}

// canManageAssignment (S4, SSOT): quyền đọc bài nộp của cả assignment CHÍNH LÀ quyền quản lý assignment
// (AssignmentService.CanManage: host phiên, giảng viên lớp, giảng viên chủ khoá, admin) — cùng một định
// nghĩa với quyền sửa/publish/xem test ẩn của S2 và S3. Trước đây đọc bài nộp tự tra một định nghĩa khác
// (class_sessions cho assignment live trong khi assignment.session_id trỏ livestream_sessions; teacher_classes
// cho bài về nhà), nên host, giảng viên lớp và chủ khoá đều bị 403 dù sửa được chính assignment đó.
func (s *SubmissionService) canManageAssignment(ctx context.Context, assignment *model.Assignment, requesterID uuid.UUID, isAdmin bool) (bool, error) {
	if assignment == nil {
		return false, nil
	}
	manage, err := s.assignmentSvc.CanManage(ctx, assignment.ID, requesterID, isAdmin)
	if err != nil || manage {
		return manage, err
	}
	// R4: chủ/quản trị tổ chức của lớp được ĐỌC bài nộp để chấm (cả hai nơi gọi hàm này đều chỉ đọc).
	return orgManagesAssignmentClass(ctx, s.orgAccess, assignment, requesterID)
}

// SetOrgAccess nối kiểm tra quyền tổ chức (tuỳ chọn; nil = không ai được nâng quyền).
func (s *SubmissionService) SetOrgAccess(a assignmentOrgAccess) { s.orgAccess = a }

// canAccessSubmission cho phép: (1) chính chủ bài nộp, hoặc (2) giáo viên "sở hữu" assignment
// (xem canManageAssignment). Trước đây chỉ kiểm SessionID -> giáo viên không xem được bài nộp
// bài tập về nhà (ClassID) của chính lớp mình qua đường hợp lệ này.
func (s *SubmissionService) canAccessSubmission(ctx context.Context, sub *model.Submission, requesterID uuid.UUID, isAdmin bool) (bool, error) {
	if sub.UserID == requesterID {
		return true, nil
	}
	assignment, err := s.assignmentSvc.GetByID(ctx, sub.AssignmentID, false)
	if err != nil {
		return false, err
	}
	return s.canManageAssignment(ctx, assignment, requesterID, isAdmin)
}

// requireViewable (S3): chặn nộp/chạy thử code vào assignment mà người gọi không xem được (chưa publish,
// không thuộc lớp/phiên, hoặc không tồn tại). Dùng đúng AssignmentService.CanView để việc nộp bài và việc
// đọc đề không thể lệch nhau; không xem được thì ErrAssignmentNotFound (handler trả 404, không lộ id).
func (s *SubmissionService) requireViewable(ctx context.Context, assignmentID, userID uuid.UUID, isAdmin bool) error {
	ok, err := s.assignmentSvc.CanView(ctx, assignmentID, userID, isAdmin)
	if err != nil {
		return err
	}
	if !ok {
		return ErrAssignmentNotFound
	}
	return nil
}

func (s *SubmissionService) Submit(ctx context.Context, isAdmin bool, req dto.CreateSubmissionDTO) (*model.Submission, error) {
	assignmentID, err := uuid.Parse(req.AssignmentID)
	if err != nil {
		return nil, errors.New("invalid assignment_id")
	}

	userID, err := uuid.Parse(req.UserID)
	if err != nil {
		return nil, errors.New("invalid user_id")
	}

	if err := s.requireViewable(ctx, assignmentID, userID, isAdmin); err != nil {
		return nil, err
	}
	if err := s.requirePartnerActive(ctx, assignmentID, isAdmin); err != nil {
		return nil, err
	}

	assignment, err := s.assignmentSvc.GetByID(ctx, assignmentID, false)
	if err != nil {
		return nil, err
	}
	if assignment == nil {
		return nil, ErrAssignmentNotFound
	}
	if err := s.requireStarted(ctx, assignment, userID, isAdmin); err != nil {
		return nil, err
	}

	// W3-BE: lớp đã lưu trữ chỉ đọc, học viên không nộp bài mới (quyền xem xét trước ở requireViewable).
	if g, ok := s.assignmentSvc.(interface {
		EnsureWritable(ctx context.Context, a *model.Assignment) error
	}); ok {
		if err := g.EnsureWritable(ctx, assignment); err != nil {
			return nil, err
		}
	}

	if !assignment.IsPublished {
		return nil, errors.New("assignment is not published")
	}

	// QA6 review M3: ngôn ngữ ngoài danh sách của bài bị từ chối TRƯỚC khi lưu (không lọt vào "pending" chấm tay).
	if !assignmentAllowsLanguage([]string(assignment.Language), req.Language) {
		return nil, errLanguageNotAllowed(req.Language)
	}
	// Whitespace-only or oversized code never reaches the judge (Judge0 rejects blank source with 422).
	// Essays and multiple choice keep their own rules.
	if codeLanguageJudgeable(req.Language) && invalidSourceCode(req.Code, "") {
		return nil, errInvalidSourceCode()
	}
	// The deadline binds students. Teachers, managers and admins may still submit (to test the assignment).
	manager, err := s.assignmentSvc.CanManage(ctx, assignmentID, userID, isAdmin)
	if err != nil {
		return nil, err
	}
	late, penalty := false, 0
	if !manager {
		window, err := s.studentWindow(ctx, assignment, userID, time.Now())
		if err != nil {
			return nil, err
		}
		if late, penalty, err = assignmentLateness(window, time.Now()); err != nil {
			return nil, err
		}
	}

	submission := &model.Submission{
		AssignmentID:       assignmentID,
		UserID:             userID,
		Language:           req.Language,
		Code:               req.Code,
		Verdict:            model.VerdictPending,
		IsLate:             late,
		LatePenaltyPercent: penalty,
	}

	// QA6 S6-01 (C11): ngôn ngữ máy chấm không chạy được -> giữ bài ở "pending" chờ giảng viên chấm tay, không chấm.
	judged := isNonJudgeSubmissionLanguage(submission.Language) || codeLanguageJudgeable(submission.Language)
	var tests []model.TestCase
	if codeLanguageJudgeable(submission.Language) {
		if tests, err = s.testCaseRepo.GetByAssignment(ctx, assignmentID); err != nil {
			return nil, err
		}
		// Published before tests were required: there is nothing to grade against, so the code is
		// refused up front instead of being stored and never graded.
		if len(tests) == 0 {
			return nil, ErrAssignmentSubmitNoTestCases
		}
	}
	if judged && codeLanguageJudgeable(submission.Language) {
		// One code submission per student and assignment is graded at a time: a burst of submits
		// cannot fill the shared Judge0 queue.
		created, err := s.repo.CreateUnlessJudging(ctx, submission, time.Now().Add(-judgeBudget(len(tests), assignment.TimeLimit)), judgeableLanguageNames())
		if err != nil {
			return nil, err
		}
		if !created {
			return nil, ErrAssignmentJudgeBusy
		}
	} else if err := s.repo.Create(ctx, submission); err != nil {
		return nil, err
	}
	if !manager {
		if err := s.revokeIfClosedMeanwhile(ctx, submission.ID); err != nil {
			return nil, err
		}
	}

	if !judged {
		return submission, nil
	}
	// M-05 (audit 260909): bọc bằng SafeGo — panic khi chấm bài (vd lỗi parse JSON, Judge0
	// timeout) không được recover trước đây có thể làm sập cả server.
	utils.SafeGo(func() {
		s.gradeAndAward(context.Background(), submission, isAdmin)
	})

	return submission, nil
}

func (s *SubmissionService) ProcessSubmission(ctx context.Context, submissionID uuid.UUID) error {
	submission, err := s.repo.GetByID(ctx, submissionID)
	if err != nil {
		return err
	}
	if submission == nil {
		return errors.New("submission not found")
	}

	assignment, err := s.assignmentSvc.GetByID(ctx, submission.AssignmentID, true)
	if err != nil {
		return err
	}
	if assignment == nil {
		return errors.New("assignment not found")
	}

	// Handle multiple choice assignments (QA6 L1: so khớp chuẩn hoá, "JSON" cũng là trắc nghiệm)
	if normalizeSubmissionLanguage(submission.Language) == "json" {
		return s.processMultipleChoiceSubmission(ctx, submission, assignment)
	}

	// Handle essay assignments (no auto-grading)
	if normalizeSubmissionLanguage(submission.Language) == "text" {
		return s.repo.UpdateVerdict(ctx, submissionID, model.VerdictAccepted, 0, 0, 0, 0)
	}

	// QA6 S6-01 (C11): không chấm được thì để nguyên "pending" (chấm tay), không ghi runtime_error.
	if !codeLanguageJudgeable(submission.Language) {
		return nil
	}

	testCases, err := s.testCaseRepo.GetByAssignment(ctx, assignment.ID)
	if err != nil {
		return err
	}
	// Nothing to judge against: the row stays pending for the teacher to grade by hand. It used to
	// be stored as accepted (0/0) whatever the code was.
	if len(testCases) == 0 {
		return nil
	}

	grade, err := s.gradeAssignmentCode(ctx, submission.Code, submission.Language, assignment, testCases)
	if errors.Is(err, ErrJudgeUnavailable) {
		// Not a verdict on the student's code (it used to be stored as runtime_error): mark the row
		// so the UI can say "judge unavailable, submit again".
		return s.repo.UpdateVerdict(ctx, submissionID, VerdictJudgeUnavailable, 0, 0, 0, 0)
	}
	if err != nil {
		return err
	}
	var errorOutput *string
	if trimmed := strings.TrimSpace(grade.errorOutput); trimmed != "" {
		clipped := clipJudgeText(trimmed)
		errorOutput = &clipped
	}
	tests, _ := json.Marshal(grade.tests)
	return s.repo.UpdateJudgeResult(ctx, submissionID, grade.verdict, grade.avgTime, grade.avgMemory, grade.passed, grade.total, errorOutput, tests)
}

// VerdictJudgeUnavailable marks a live-assignment submission Judge0 could not grade (outage,
// overload). It is not a verdict on the code: the student submits again. Same value the course
// exercise flow already stores ("system_error").
const VerdictJudgeUnavailable model.SubmissionVerdict = "system_error"

type assignmentGrade struct {
	verdict                           model.SubmissionVerdict
	avgTime, avgMemory, passed, total int
	tests                             []dto.ContestCodeTestResult
	errorOutput                       string
}

// gradeAssignmentCode judges every test case of a live/homework assignment. Any judge failure,
// including the budget running out before Judge0 answers, aborts with ErrJudgeUnavailable and no
// verdict. Grading runs in the background, so the budget is not capped like request grading.
func (s *SubmissionService) gradeAssignmentCode(ctx context.Context, code, language string, assignment *model.Assignment, testCases []model.TestCase) (*assignmentGrade, error) {
	if len(testCases) == 0 {
		return nil, errors.New("assignment has no test cases")
	}
	grade := &assignmentGrade{verdict: model.VerdictAccepted, total: len(testCases)}
	ctx, cancel := context.WithTimeout(ctx, judgeBudget(len(testCases), assignment.TimeLimit))
	defer cancel()
	languageID, ok := CodeLanguageID(language)
	if !ok {
		return nil, errLanguageUnsupported(language)
	}
	totalTime, totalMemory := 0, 0
	for i, tc := range testCases {
		result, err := judgeOneTest(ctx, s.judge0Client, createJudge0Request(code, languageID, tc.Input, tc.ExpectedOutput, assignment.TimeLimit, assignment.MemoryLimit*1024))
		if err != nil {
			return nil, err
		}

		verdict := assignmentVerdictOf(result)
		if verdict != model.VerdictAccepted {
			if grade.verdict == model.VerdictAccepted || grade.verdict == model.VerdictWrongAnswer {
				grade.verdict = verdict
			}
		} else {
			grade.passed++
		}

		test := dto.ContestCodeTestResult{Number: i + 1, Hidden: tc.IsHidden, Status: verdict.String()}
		if result.Time != "" {
			var execTime float64
			fmt.Sscanf(result.Time, "%f", &execTime)
			test.ExecutionTime = int(execTime * 1000)
			totalTime += test.ExecutionTime
		}
		totalMemory += result.Memory
		if !tc.IsHidden {
			test.Input = clipJudgeText(tc.Input)
			test.Output = clipJudgeText(result.Stdout)
			test.Expected = clipJudgeText(tc.ExpectedOutput)
			test.Error = clipJudgeText(result.CompileOutput + result.Stderr)
		}
		grade.tests = append(grade.tests, test)
		// Only compiler output, which does not depend on stdin. Runtime output never goes here: a
		// traceback can reveal a hidden test's input (public tests show theirs in tests[].error).
		if grade.errorOutput == "" && result.Status.ID == 6 {
			grade.errorOutput = result.CompileOutput
		}
		// The same broken source does not compile on the next test either: stop queueing jobs.
		if result.Status.ID == 6 {
			for j := i + 1; j < len(testCases); j++ {
				grade.tests = append(grade.tests, dto.ContestCodeTestResult{Number: j + 1, Hidden: testCases[j].IsHidden, Status: model.VerdictCompilationError.String()})
			}
			break
		}
	}

	if grade.passed == len(testCases) {
		grade.verdict = model.VerdictAccepted
	} else if grade.verdict == model.VerdictAccepted {
		grade.verdict = model.VerdictWrongAnswer
	}
	grade.avgTime = totalTime / len(testCases)
	grade.avgMemory = totalMemory / len(testCases)
	return grade, nil
}

// processMultipleChoiceSubmission handles scoring for multiple choice assignments
func (s *SubmissionService) processMultipleChoiceSubmission(ctx context.Context, submission *model.Submission, assignment *model.Assignment) error {
	// Parse assignment config to get correct answers
	var assignmentConfig struct {
		Type      string `json:"type"`
		Questions []struct {
			Question     string   `json:"question"`
			Answers      []string `json:"answers"`
			CorrectIndex int      `json:"correctIndex"`
		} `json:"questions"`
		// Old format support
		OldAnswers      []string `json:"answers"`
		OldCorrectIndex int      `json:"correctIndex"`
	}

	if err := json.Unmarshal([]byte(assignment.StarterCode), &assignmentConfig); err != nil {
		return s.repo.UpdateVerdict(ctx, submission.ID, model.VerdictRuntimeError, 0, 0, 0, 0)
	}

	// Parse student submission
	var studentSubmission struct {
		Answers []int `json:"answers"`
	}

	if err := json.Unmarshal([]byte(submission.Code), &studentSubmission); err != nil {
		return s.repo.UpdateVerdict(ctx, submission.ID, model.VerdictRuntimeError, 0, 0, 0, 0)
	}

	// Handle old format (single question)
	questions := assignmentConfig.Questions
	if len(questions) == 0 && len(assignmentConfig.OldAnswers) > 0 {
		questions = []struct {
			Question     string   `json:"question"`
			Answers      []string `json:"answers"`
			CorrectIndex int      `json:"correctIndex"`
		}{
			{
				Question:     assignment.Description,
				Answers:      assignmentConfig.OldAnswers,
				CorrectIndex: assignmentConfig.OldCorrectIndex,
			},
		}
	}

	// Score the submission
	totalQuestions := len(questions)
	correctCount := 0

	for i, q := range questions {
		if i < len(studentSubmission.Answers) && studentSubmission.Answers[i] == q.CorrectIndex {
			correctCount++
		}
	}

	// Calculate score (0-100)
	score := 0
	if totalQuestions > 0 {
		score = (correctCount * 100) / totalQuestions
	}

	// Update submission with score in Code field (JSON with results)
	// Same late penalty as the stored submissions.score column, so a late quiz shows one number.
	score = score * (100 - min(max(submission.LatePenaltyPercent, 0), 100)) / 100
	resultJSON, _ := json.Marshal(map[string]interface{}{
		"answers": studentSubmission.Answers,
		"score":   score,
		"correct": correctCount,
		"total":   totalQuestions,
	})
	submission.Code = string(resultJSON)

	// Use TestCasesPassed/TotalTestCases to store correct/total
	verdict := model.VerdictAccepted
	if correctCount < totalQuestions {
		verdict = model.VerdictWrongAnswer
	}

	return s.repo.UpdateVerdictWithCode(ctx, submission.ID, verdict, 0, 0, correctCount, totalQuestions, string(resultJSON))
}

func (s *SubmissionService) GetByID(ctx context.Context, id, requesterID uuid.UUID, isAdmin bool) (*model.Submission, error) {
	sub, err := s.repo.GetByID(ctx, id)
	if err != nil || sub == nil {
		return sub, err
	}
	allowed, err := s.canAccessSubmission(ctx, sub, requesterID, isAdmin)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, s.denyOrHide(ctx, sub.AssignmentID, requesterID, isAdmin)
	}
	return sub, nil
}

// denyOrHide (W2-A): luật "không xem được thì 404, xem được mà không có quyền thì 403" cho bài nộp. Người gọi
// không xem được bài tập (lớp tổ chức khác, bài chưa công bố...) nhận ErrAssignmentNotFound để không dò được
// id; người xem được bài tập (học viên cùng lớp) mà không phải chủ bài/người quản lý nhận ErrSubmissionForbidden.
// Dùng đúng AssignmentService.CanView, cùng nguồn với Submit/RunCode (requireViewable).
func (s *SubmissionService) denyOrHide(ctx context.Context, assignmentID, requesterID uuid.UUID, isAdmin bool) error {
	if err := s.requireViewable(ctx, assignmentID, requesterID, isAdmin); err != nil {
		return err
	}
	return ErrSubmissionForbidden
}

// GetByAssignment (H-03, review vòng 1): TRƯỚC ĐÂY không nhận requesterID, không lọc gì —
// bất kỳ user đã đăng nhập nào biết assignment_id đều đọc được TOÀN BỘ bài nộp (mã nguồn,
// điểm) của mọi học sinh cho assignment đó. Giờ chỉ giáo viên "sở hữu" assignment (qua
// canManageAssignment: session hoặc class) hoặc admin mới xem được danh sách này.
func (s *SubmissionService) GetByAssignment(ctx context.Context, assignmentID, requesterID uuid.UUID, isAdmin bool, page, pageSize int) (*dto.SubmissionListDTO, error) {
	assignment, err := s.assignmentSvc.GetByID(ctx, assignmentID, false)
	if err != nil {
		return nil, err
	}
	if assignment == nil {
		return nil, ErrAssignmentNotFound
	}
	allowed, err := s.canManageAssignment(ctx, assignment, requesterID, isAdmin)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, s.denyOrHide(ctx, assignmentID, requesterID, isAdmin)
	}

	submissions, total, err := s.repo.GetByAssignment(ctx, assignmentID, page, pageSize)
	if err != nil {
		return nil, err
	}

	var data []dto.SubmissionResponseDTO
	for _, sub := range submissions {
		data = append(data, s.toResponseDTO(sub))
	}

	return &dto.SubmissionListDTO{
		Data:     data,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}, nil
}

func (s *SubmissionService) GetByUser(ctx context.Context, userID, requesterID uuid.UUID, page, pageSize int) (*dto.SubmissionListDTO, error) {
	// C-10: chỉ chính chủ mới liệt kê được toàn bộ bài nộp của mình qua endpoint này.
	if userID != requesterID {
		return nil, ErrSubmissionForbidden
	}
	submissions, total, err := s.repo.GetByUser(ctx, userID, page, pageSize)
	if err != nil {
		return nil, err
	}

	var data []dto.SubmissionResponseDTO
	for _, sub := range submissions {
		data = append(data, s.toResponseDTO(sub))
	}

	return &dto.SubmissionListDTO{
		Data:     data,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}, nil
}

func (s *SubmissionService) GetUserSubmissionsForAssignment(ctx context.Context, assignmentID, userID uuid.UUID) ([]model.Submission, error) {
	return s.repo.GetByAssignmentAndUser(ctx, assignmentID, userID)
}

func (s *SubmissionService) RunCode(ctx context.Context, requesterID uuid.UUID, isAdmin bool, req dto.RunCodeDTO) (*dto.RunCodeResponseDTO, error) {
	assignmentID, err := uuid.Parse(req.AssignmentID)
	if err != nil {
		return nil, errors.New("invalid assignment_id")
	}
	if invalidSourceCode(req.Code, "") {
		return nil, errInvalidSourceCode()
	}
	if err := s.requireViewable(ctx, assignmentID, requesterID, isAdmin); err != nil {
		return nil, err
	}
	if err := s.requirePartnerActive(ctx, assignmentID, isAdmin); err != nil {
		return nil, err
	}

	assignment, err := s.assignmentSvc.GetByID(ctx, assignmentID, false)
	if err != nil {
		return nil, err
	}
	if assignment == nil {
		return nil, errors.New("assignment not found")
	}
	if err := s.requireStarted(ctx, assignment, requesterID, isAdmin); err != nil {
		return nil, err
	}

	testCases, err := s.testCaseRepo.GetNonHiddenByAssignment(ctx, assignmentID)
	if err != nil {
		return nil, err
	}

	if len(testCases) == 0 {
		return &dto.RunCodeResponseDTO{
			Output:  "",
			Verdict: "no_test_cases",
		}, nil
	}

	tc := testCases[0]
	if !assignmentAllowsLanguage([]string(assignment.Language), req.Language) { // QA6 review M3: kiểm trước ngôn ngữ-không-hỗ-trợ
		return nil, errLanguageNotAllowed(req.Language)
	}
	languageID, ok := CodeLanguageID(req.Language)
	if !ok {
		return nil, errLanguageUnsupported(req.Language)
	}

	judgeReq := createJudge0Request(
		req.Code,
		languageID,
		tc.Input,
		tc.ExpectedOutput,
		assignment.TimeLimit,
		assignment.MemoryLimit*1024,
	)

	// Never echo err.Error(): it carries the Judge0 URL (QA 261021 F5).
	ctx, cancel := context.WithTimeout(ctx, judgeRequestBudget(1, assignment.TimeLimit))
	defer cancel()
	result, err := judgeOneTest(ctx, s.judge0Client, judgeReq)
	if err != nil {
		return nil, err
	}

	response := &dto.RunCodeResponseDTO{
		Output:  clipJudgeText(result.Stdout),
		Verdict: assignmentVerdictOf(result).String(),
	}

	if result.CompileOutput != "" {
		response.Error = result.CompileOutput
	}
	if result.Stderr != "" {
		response.Error = result.Stderr
	}

	if result.Time != "" {
		var execTime float64
		fmt.Sscanf(result.Time, "%f", &execTime)
		response.ExecTime = int(execTime * 1000)
	}
	response.MemUsed = result.Memory

	return response, nil
}

// assignmentVerdictOf maps one Judge0 answer to a class-assignment verdict, including the memory
// limit that Judge0 reports as a runtime error.
func assignmentVerdictOf(r *dto.Judge0ResponseDTO) model.SubmissionVerdict {
	if r.MemoryExceeded {
		return model.VerdictMemoryLimitExceed
	}
	return mapJudge0Status(r.Status.ID)
}

func mapJudge0Status(statusID int) model.SubmissionVerdict {
	switch statusID {
	case 1, 2:
		return model.VerdictPending
	case 3:
		return model.VerdictAccepted
	case 4:
		return model.VerdictWrongAnswer
	case 5:
		return model.VerdictTimeLimitExceed
	case 6:
		return model.VerdictCompilationError
	case 7, 8, 9, 10, 11, 12:
		return model.VerdictRuntimeError
	default:
		return model.VerdictRuntimeError
	}
}

func (s *SubmissionService) toResponseDTO(sub model.Submission) dto.SubmissionResponseDTO {
	resp := dto.SubmissionResponseDTO{
		ID:              sub.ID,
		AssignmentID:    sub.AssignmentID,
		UserID:          sub.UserID,
		Language:        sub.Language,
		Code:            sub.Code,
		Verdict:         string(sub.Verdict),
		ExecutionTime:   sub.ExecutionTime,
		MemoryUsed:      sub.MemoryUsed,
		TestCasesPassed: sub.TestCasesPassed,
		TotalTestCases:  sub.TotalTestCases,
		CreatedAt:       sub.CreatedAt.Format(time.RFC3339),
	}

	// Score: stored with the verdict, late penalty already applied.
	resp.Score = sub.Score
	resp.IsLate, resp.LatePenaltyPercent = sub.IsLate, sub.LatePenaltyPercent
	if sub.CompileOutput != nil {
		resp.CompileOutput = *sub.CompileOutput
	}
	if len(sub.TestResults) > 0 {
		_ = json.Unmarshal(sub.TestResults, &resp.Tests)
	}

	// Include user info if available
	if sub.User != nil && sub.User.ID != uuid.Nil {
		resp.User = &dto.SubmissionUserDTO{
			ID:       sub.User.ID,
			Username: sub.User.UserName,
		}
		if sub.User.FullName != nil {
			resp.User.FullName = *sub.User.FullName
		}
	}

	return resp
}

func (s *SubmissionService) RunCustomCode(ctx context.Context, requesterID uuid.UUID, isAdmin bool, req dto.RunCustomCodeDTO) (*dto.RunCodeResponseDTO, error) {
	assignmentID, err := uuid.Parse(req.AssignmentID)
	if err != nil {
		return nil, errors.New("invalid assignment_id")
	}
	if invalidSourceCode(req.Code, req.CustomInput) {
		return nil, errInvalidSourceCode()
	}
	if err := s.requireViewable(ctx, assignmentID, requesterID, isAdmin); err != nil {
		return nil, err
	}
	if err := s.requirePartnerActive(ctx, assignmentID, isAdmin); err != nil {
		return nil, err
	}

	assignment, err := s.assignmentSvc.GetByID(ctx, assignmentID, false)
	if err != nil {
		return nil, err
	}
	if assignment == nil {
		return nil, errors.New("assignment not found")
	}
	if err := s.requireStarted(ctx, assignment, requesterID, isAdmin); err != nil {
		return nil, err
	}

	if !assignmentAllowsLanguage([]string(assignment.Language), req.Language) { // QA6 review M3: kiểm trước ngôn ngữ-không-hỗ-trợ
		return nil, errLanguageNotAllowed(req.Language)
	}
	languageID, ok := CodeLanguageID(req.Language)
	if !ok {
		return nil, errLanguageUnsupported(req.Language)
	}

	judgeReq := createJudge0Request(
		req.Code,
		languageID,
		req.CustomInput,
		"",
		assignment.TimeLimit,
		assignment.MemoryLimit*1024,
	)

	// Never echo err.Error(): it carries the Judge0 URL (QA 261021 F5).
	ctx, cancel := context.WithTimeout(ctx, judgeRequestBudget(1, assignment.TimeLimit))
	defer cancel()
	result, err := judgeOneTest(ctx, s.judge0Client, judgeReq)
	if err != nil {
		return nil, err
	}

	response := &dto.RunCodeResponseDTO{
		Output:  clipJudgeText(result.Stdout),
		Verdict: assignmentVerdictOf(result).String(),
	}

	if result.CompileOutput != "" {
		response.Error = result.CompileOutput
	}
	if result.Stderr != "" {
		response.Error = result.Stderr
	}

	if result.Time != "" {
		var execTime float64
		fmt.Sscanf(result.Time, "%f", &execTime)
		response.ExecTime = int(execTime * 1000)
	}
	response.MemUsed = result.Memory

	return response, nil
}

// ExecuteCode - Free sandbox execution without assignment (default limits: 5s CPU, 128MB memory)
func (s *SubmissionService) ExecuteCode(ctx context.Context, req dto.ExecuteCodeDTO) (*dto.ExecuteCodeResponseDTO, error) {
	languageID, ok := CodeLanguageID(req.Language)
	if !ok || invalidSourceCode(req.Code, req.Stdin) {
		return nil, invalidField("code", "Mã nguồn, ngôn ngữ hoặc đầu vào không hợp lệ.")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	judgeReq := createJudge0Request(
		req.Code,
		languageID,
		req.Stdin,
		"",
		5,        // 5 seconds default
		128*1024, // 128MB default
	)

	result, err := judgeOneTest(ctx, s.judge0Client, judgeReq)
	if err != nil {
		return nil, err
	}

	response := &dto.ExecuteCodeResponseDTO{
		Stdout:   clipJudgeText(result.Stdout),
		Stderr:   clipJudgeText(result.Stderr),
		Error:    clipJudgeText(result.CompileOutput),
		StatusID: result.Status.ID,
		Verdict:  codeVerdictOf(result),
		Time:     result.Time,
		Memory:   result.Memory,
	}
	if result.ExitCode != nil {
		response.ExitCode = *result.ExitCode
	}
	return response, nil
}

func (s *SubmissionService) JudgeClient() Judge0Client { return s.judge0Client }

func decodeJudgeResult(result *dto.Judge0ResponseDTO) error {
	for _, field := range []*string{&result.Stdout, &result.Stderr, &result.CompileOutput, &result.Message} {
		if *field == "" {
			continue
		}
		decoded, err := base64.StdEncoding.DecodeString(*field)
		if err != nil {
			return fmt.Errorf("invalid Judge0 encoded result")
		}
		*field = string(decoded)
	}
	return nil
}

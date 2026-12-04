package service

// assignment_manage_actions.go: thao tác trên một bài — nhắc nộp, gia hạn cả lớp, đóng sớm / mở lại, nhân bản sang lớp
// khác, chốt điểm hàng loạt.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

var (
	errReminderCooldown      = apperr.ConflictCode("REMINDER_COOLDOWN", fmt.Sprintf("Học viên vừa được nhắc, chỉ nhắc lại được sau %d giờ.", int(model.AssignmentReminderCooldown.Hours())))
	errNothingToRemind       = apperr.ConflictCode("NOTHING_TO_REMIND", "Không còn học viên nào chưa nộp để nhắc.")
	errStudentNotInClass     = apperr.BadRequestCode("STUDENT_NOT_IN_CLASS", "Học viên không thuộc lớp của bài tập.")
	errAssignmentClosedState = apperr.ConflictCode("ASSIGNMENT_ALREADY_CLOSED", "Bài tập đã đóng.")
	errAssignmentNotClosed   = apperr.ConflictCode("ASSIGNMENT_NOT_CLOSED", "Bài tập đang mở.")
	errTargetClassNotFound   = apperr.NotFound("Không tìm thấy lớp.")
	errInvalidStudentID      = apperr.BadRequestCode("ERR_INVALID_ID", "student_ids có phần tử không phải UUID.")
)

// vnLocation: giờ Việt Nam để ghi hạn nộp trong câu thông báo.
var vnLocation = func() *time.Location {
	if loc, err := time.LoadLocation("Asia/Ho_Chi_Minh"); err == nil {
		return loc
	}
	return time.FixedZone("ICT", 7*3600)
}()

func vnTime(t time.Time) string { return t.In(vnLocation).Format("15:04 02/01/2006") }

func assignmentRefType() *string {
	ref := "assignment"
	return &ref
}

func parseStudentIDs(raw []string) ([]uuid.UUID, error) {
	out := make([]uuid.UUID, 0, len(raw))
	seen := map[uuid.UUID]bool{}
	for _, s := range raw {
		id, err := uuid.Parse(strings.TrimSpace(s))
		if err != nil {
			return nil, errInvalidStudentID
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, nil
}

// notify gửi một thông báo; lỗi chỉ ghi log (thao tác chính đã xong).
func (s *AssignmentManageService) notify(req dto.CreateNotificationDTO) {
	if s.notifier == nil || len(req.UserIDs) == 0 {
		return
	}
	if err := s.notifier.SendNotification(req); err != nil {
		log.Printf("[assignment-manage] gửi thông báo %s: %v", req.NotificationType, err)
	}
}

func mustJSON(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return raw
}

// ============================================================================
// Nhắc nộp bài
// ============================================================================

// Remind nhắc học viên chưa nộp (student_ids rỗng = mọi học viên đang học chưa nộp). Mỗi (bài, học viên) chỉ được nhắc một
// lần mỗi model.AssignmentReminderCooldown (12 giờ). Học viên đã nộp bị bỏ qua (already_submitted).
func (s *AssignmentManageService) Remind(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin bool, req dto.RemindAssignmentDTO) (*dto.RemindResultDTO, error) {
	a, err := s.authorizeManage(ctx, assignmentID, actorID, isAdmin)
	if err != nil {
		return nil, err
	}
	if !a.IsPublished {
		return nil, errManageNotPublished
	}
	if err := s.assignments.EnsureWritable(ctx, a); err != nil {
		return nil, err
	}
	requested, err := parseStudentIDs(req.StudentIDs)
	if err != nil {
		return nil, err
	}
	classID, err := s.classOf(ctx, assignmentID)
	if err != nil {
		return nil, err
	}
	now := s.now()
	rows, states, err := s.rosterData(ctx, assignmentID, classID, now)
	if err != nil {
		return nil, err
	}
	stateOf := make(map[uuid.UUID]string, len(rows))
	for i, r := range rows {
		stateOf[r.StudentID] = states[i]
	}
	out := &dto.RemindResultDTO{Reminded: []uuid.UUID{}, Skipped: []dto.ReminderSkipDTO{}, CooldownHours: int(model.AssignmentReminderCooldown.Hours())}
	var targets []uuid.UUID
	if len(requested) == 0 {
		for i, r := range rows {
			if states[i] == RosterNotSubmitted {
				targets = append(targets, r.StudentID)
			}
		}
	} else {
		for _, id := range requested {
			st, ok := stateOf[id]
			if !ok {
				return nil, errStudentNotInClass.WithFields(map[string]any{"student_id": id})
			}
			if st != RosterNotSubmitted {
				out.Skipped = append(out.Skipped, dto.ReminderSkipDTO{StudentID: id, Reason: "already_submitted"})
				continue
			}
			targets = append(targets, id)
		}
	}
	if len(targets) == 0 {
		return nil, errNothingToRemind
	}
	var message *string
	if m := strings.TrimSpace(req.Message); m != "" {
		message = &m
	}
	sent, cooling, err := s.repo.RecordReminders(ctx, assignmentID, actorID, targets, message, now, model.AssignmentReminderCooldown)
	if err != nil {
		return nil, err
	}
	var earliest *time.Time
	for _, id := range targets {
		if next, ok := cooling[id]; ok {
			n := next.UTC()
			out.Skipped = append(out.Skipped, dto.ReminderSkipDTO{StudentID: id, Reason: "cooldown", NextAllowedAt: &n})
			if earliest == nil || n.Before(*earliest) {
				earliest = &n
			}
		}
	}
	if len(sent) == 0 {
		return nil, errReminderCooldown.WithFields(map[string]any{"next_allowed_at": earliest})
	}
	out.Reminded = sent
	content := fmt.Sprintf("Giảng viên nhắc bạn nộp bài \"%s\".", a.Title)
	if a.EndTime != nil {
		if a.EndTime.After(now) {
			content = fmt.Sprintf("Giảng viên nhắc bạn nộp bài \"%s\" trước %s.", a.Title, vnTime(*a.EndTime))
		} else {
			content = fmt.Sprintf("Giảng viên nhắc bạn nộp bài \"%s\" (đã quá hạn %s).", a.Title, vnTime(*a.EndTime))
		}
	}
	if message != nil {
		content += " Lời nhắn: " + *message
	}
	s.notify(dto.CreateNotificationDTO{Title: "Nhắc nộp bài tập", Content: content, NotificationType: model.NotificationTypeAssignmentReminder,
		ReferenceType: assignmentRefType(), ReferenceID: &a.ID, UserIDs: sent,
		Data: mustJSON(map[string]any{"assignment_id": a.ID, "class_id": classID, "end_time": utcPtr(a.EndTime)})})
	return out, nil
}

// Reminders: lịch sử nhắc của bài (mới nhất trước, tối đa 200).
func (s *AssignmentManageService) Reminders(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin bool) ([]dto.ReminderHistoryDTO, error) {
	if _, err := s.authorizeRead(ctx, assignmentID, actorID, isAdmin); err != nil {
		return nil, err
	}
	rows, err := s.repo.ListReminders(ctx, assignmentID, 200)
	if err != nil {
		return nil, err
	}
	out := make([]dto.ReminderHistoryDTO, 0, len(rows))
	for _, r := range rows {
		sender := ""
		if r.SenderUserName != nil {
			sender = personName(r.SenderFullName, *r.SenderUserName)
		}
		out = append(out, dto.ReminderHistoryDTO{ID: r.ID, StudentID: r.StudentID, StudentName: personName(r.StudentFullName, r.StudentUserName),
			SentBy: r.SentBy, SenderName: sender, Message: r.Message, CreatedAt: r.CreatedAt.UTC()})
	}
	return out, nil
}

// ============================================================================
// Hạn nộp
// ============================================================================

// notifyDeadlineChange báo học viên đang học lớp khi bài đã công bố đổi hạn / đóng / mở lại.
func (s *AssignmentManageService) notifyDeadlineChange(ctx context.Context, a *model.Assignment, action, content string) {
	if !a.IsPublished {
		return
	}
	classID, err := s.repo.AssignmentClassID(ctx, a.ID)
	if err != nil || classID == nil {
		return
	}
	students, err := s.repo.ActiveMemberIDs(ctx, *classID, nil)
	if err != nil {
		log.Printf("[assignment-manage] học viên lớp %s: %v", *classID, err)
		return
	}
	s.notify(dto.CreateNotificationDTO{Title: "Bài tập đổi hạn nộp", Content: content, NotificationType: model.NotificationTypeAssignmentDeadlineChanged,
		ReferenceType: assignmentRefType(), ReferenceID: &a.ID, UserIDs: students,
		Data: mustJSON(map[string]any{"assignment_id": a.ID, "class_id": *classID, "action": action, "end_time": utcPtr(a.EndTime), "closed_at": utcPtr(a.ClosedAt)})})
}

func (s *AssignmentManageService) reloadRef(ctx context.Context, id uuid.UUID) (*model.Assignment, *dto.TeacherAssignmentRef, error) {
	a, err := s.assignments.repo.GetByID(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if a == nil {
		return nil, nil, errManageAssignmentNotFound
	}
	now := s.now()
	ref := dto.TeacherAssignmentRef{ID: a.ID, Title: a.Title, Type: a.Type, Kind: assignmentKind(a.Language), Status: assignmentStatus(a, now),
		ClassID: a.ClassID, SessionID: a.SessionID, StartTime: utcPtr(a.StartTime), EndTime: utcPtr(a.EndTime), ClosedAt: utcPtr(a.ClosedAt)}
	if classID, err := s.repo.AssignmentClassID(ctx, a.ID); err == nil && classID != nil {
		ref.ClassID = classID
		if name, err := s.repo.ClassName(ctx, *classID); err == nil && name != "" {
			ref.ClassName = &name
		}
	}
	return a, &ref, nil
}

// Extend gia hạn cả lớp: hạn nộp mới (phải ở tương lai) và mở lại nếu bài đang đóng sớm.
func (s *AssignmentManageService) Extend(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin bool, req dto.ExtendAssignmentDTO) (*dto.TeacherAssignmentRef, error) {
	a, err := s.authorizeManage(ctx, assignmentID, actorID, isAdmin)
	if err != nil {
		return nil, err
	}
	if err := s.assignments.EnsureWritable(ctx, a); err != nil {
		return nil, err
	}
	end, err := parseRFC3339(req.EndTime)
	if err != nil {
		return nil, err
	}
	if !end.After(s.now()) {
		return nil, errManageDueInPast
	}
	if err := s.repo.ExtendDeadline(ctx, assignmentID, end); err != nil {
		return nil, err
	}
	updated, ref, err := s.reloadRef(ctx, assignmentID)
	if err != nil {
		return nil, err
	}
	s.notifyDeadlineChange(ctx, updated, "extended", fmt.Sprintf("Bài \"%s\" được gia hạn tới %s.", updated.Title, vnTime(end)))
	return ref, nil
}

// Close đóng bài sớm: từ bây giờ học viên không nộp được nữa (trừ người có gia hạn riêng đã duyệt còn hiệu lực).
func (s *AssignmentManageService) Close(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin bool) (*dto.TeacherAssignmentRef, error) {
	a, err := s.authorizeManage(ctx, assignmentID, actorID, isAdmin)
	if err != nil {
		return nil, err
	}
	if !a.IsPublished {
		return nil, errManageNotPublished
	}
	if err := s.assignments.EnsureWritable(ctx, a); err != nil {
		return nil, err
	}
	now := s.now()
	changed, err := s.repo.SetClosed(ctx, assignmentID, &now)
	if err != nil {
		return nil, err
	}
	if !changed {
		return nil, errAssignmentClosedState
	}
	updated, ref, err := s.reloadRef(ctx, assignmentID)
	if err != nil {
		return nil, err
	}
	s.notifyDeadlineChange(ctx, updated, "closed", fmt.Sprintf("Bài \"%s\" đã được giảng viên đóng, không nhận bài nộp mới.", updated.Title))
	return ref, nil
}

// Reopen mở lại bài đã đóng sớm (hạn nộp giữ nguyên).
func (s *AssignmentManageService) Reopen(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin bool) (*dto.TeacherAssignmentRef, error) {
	a, err := s.authorizeManage(ctx, assignmentID, actorID, isAdmin)
	if err != nil {
		return nil, err
	}
	if err := s.assignments.EnsureWritable(ctx, a); err != nil {
		return nil, err
	}
	changed, err := s.repo.SetClosed(ctx, assignmentID, nil)
	if err != nil {
		return nil, err
	}
	if !changed {
		return nil, errAssignmentNotClosed
	}
	updated, ref, err := s.reloadRef(ctx, assignmentID)
	if err != nil {
		return nil, err
	}
	s.notifyDeadlineChange(ctx, updated, "reopened", fmt.Sprintf("Bài \"%s\" đã được mở lại.", updated.Title))
	return ref, nil
}

// ============================================================================
// Nhân bản sang lớp khác
// ============================================================================

// Duplicate sao bài (kể cả mọi test case, test ẩn giữ nguyên ẩn; không sao bài nộp, điểm, gia hạn, lịch sử nhắc) sang lớp
// classID mà người gọi quản lý. Bản sao là BẢN NHÁP (chưa công bố, chưa đóng), gắn lớp (không gắn phiên live; bài
// live_coding thành homework). start_time / end_time: theo body, không có thì giữ của bài gốc nếu còn ở tương lai.
func (s *AssignmentManageService) Duplicate(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin bool, req dto.DuplicateAssignmentDTO) (*model.Assignment, error) {
	src, err := s.authorizeManage(ctx, assignmentID, actorID, isAdmin)
	if err != nil {
		return nil, err
	}
	classID, err := uuid.Parse(strings.TrimSpace(req.ClassID))
	if err != nil {
		return nil, apperr.BadRequestCode("ERR_INVALID_ID", "class_id không phải UUID.")
	}
	name, err := s.repo.ClassName(ctx, classID)
	if err != nil {
		return nil, err
	}
	if name == "" {
		return nil, errTargetClassNotFound
	}
	if !isAdmin {
		ok, err := s.assignments.repo.CanManageTarget(ctx, nil, &classID, actorID)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, errTargetClassNotFound
		}
	}
	if err := s.assignments.ensureTargetWritable(ctx, &classID, nil); err != nil {
		return nil, err
	}
	now := s.now()
	keepFuture := func(t *time.Time) *time.Time {
		if t != nil && t.After(now) {
			v := *t
			return &v
		}
		return nil
	}
	cp := model.Assignment{
		ClassID: &classID, Type: src.Type, Title: src.Title, Description: src.Description, Difficulty: src.Difficulty,
		Language: append(pq.StringArray(nil), src.Language...), StarterCode: src.StarterCode, TimeLimit: src.TimeLimit,
		MemoryLimit: src.MemoryLimit, DurationMins: src.DurationMins, StartTime: keepFuture(src.StartTime), EndTime: keepFuture(src.EndTime),
		AllowLateSubmission: src.AllowLateSubmission, LatePenaltyPercent: src.LatePenaltyPercent, MaxLateDays: src.MaxLateDays,
		GracePeriodMinutes: src.GracePeriodMinutes, ShowInRecap: src.ShowInRecap,
	}
	if cp.Type == "live_coding" || cp.Type == "" {
		cp.Type = "homework"
	}
	if req.Title != nil {
		if t := strings.TrimSpace(*req.Title); t != "" {
			cp.Title = t
		}
	}
	if req.StartTime != nil {
		t, err := parseRFC3339(*req.StartTime)
		if err != nil {
			return nil, err
		}
		cp.StartTime = &t
	}
	if req.EndTime != nil {
		t, err := parseRFC3339(*req.EndTime)
		if err != nil {
			return nil, err
		}
		if !t.After(now) {
			return nil, errManageDueInPast
		}
		cp.EndTime = &t
	}
	tests, err := s.testCases.GetByAssignment(ctx, src.ID)
	if err != nil {
		return nil, err
	}
	if err := s.repo.DuplicateAssignment(ctx, &cp, tests); err != nil {
		return nil, err
	}
	cp.TestCases = tests
	return &cp, nil
}

// ============================================================================
// Chốt điểm hàng loạt
// ============================================================================

// AssignmentFinalizeRow: một học viên cần chốt điểm và điểm tự động (0..100) của bài nộp mới nhất.
type AssignmentFinalizeRow struct {
	StudentID    uuid.UUID
	SubmissionID uuid.UUID
	Score        int
}

// AssignmentFinalizeInput: lô chốt điểm của một bài.
type AssignmentFinalizeInput struct {
	AssignmentID uuid.UUID
	Title        string
	GradeType    model.GradeType
	Rows         []AssignmentFinalizeRow
	DryRun       bool
}

// assignmentGradeTitle: tên điểm của bài trong sổ điểm, cùng quy ước với màn chấm bài của web ("Bài tập: <tên>").
func assignmentGradeTitle(title string) string { return "Bài tập: " + title }

// FinalizeGrades chốt điểm tự động của bài nộp MỚI NHẤT vào sổ điểm lớp (grades.is_final = true). mode accepted (mặc định):
// chỉ bài đạt toàn bộ test/câu; auto_graded: mọi bài đã chấm tự động có kết quả. Học viên đã có điểm đã chốt, cần chấm tay,
// đang chấm/kẹt, đã rời lớp thì bỏ qua. Học viên đã có điểm CHƯA chốt (giảng viên nhập tay) giữ nguyên điểm đó và chỉ được
// đánh dấu đã chốt (kept_manual). Quyền: đọc quản lý bài (giảng viên / chủ tổ chức) + quyền chấm sổ điểm lớp.
func (s *AssignmentManageService) FinalizeGrades(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin bool, req dto.FinalizeAssignmentGradesDTO) (*dto.AssignmentFinalizeResultDTO, error) {
	a, err := s.authorizeRead(ctx, assignmentID, actorID, isAdmin)
	if err != nil {
		return nil, err
	}
	requested, err := parseStudentIDs(req.StudentIDs)
	if err != nil {
		return nil, err
	}
	classID, err := s.classOf(ctx, assignmentID)
	if err != nil {
		return nil, err
	}
	rows, states, err := s.rosterData(ctx, assignmentID, classID, s.now())
	if err != nil {
		return nil, err
	}
	mode := req.Mode
	if mode == "" {
		mode = "accepted"
	}
	var skipped []dto.AssignmentFinalizeSkipDTO
	wanted := map[uuid.UUID]bool{}
	for _, id := range requested {
		wanted[id] = true
	}
	inClass := map[uuid.UUID]bool{}
	in := gradeInputFor(a)
	in.DryRun = req.DryRun
	for i, r := range rows {
		inClass[r.StudentID] = true
		explicit := wanted[r.StudentID]
		if len(requested) > 0 && !explicit {
			continue
		}
		reason := finalizeSkipReason(r, states[i], mode)
		if reason == "" {
			in.Rows = append(in.Rows, AssignmentFinalizeRow{StudentID: r.StudentID, SubmissionID: *r.SubmissionID, Score: *r.Score})
			continue
		}
		// Cả lớp: không liệt kê người chưa nộp (không phải việc của nút chốt điểm); gửi danh sách thì báo đủ.
		if explicit || reason != "no_submission" {
			skipped = append(skipped, dto.AssignmentFinalizeSkipDTO{StudentID: r.StudentID, Reason: reason})
		}
	}
	for _, id := range requested {
		if !inClass[id] {
			skipped = append(skipped, dto.AssignmentFinalizeSkipDTO{StudentID: id, Reason: "not_in_class"})
		}
	}
	res := &dto.AssignmentFinalizeResultDTO{DryRun: req.DryRun, Items: []dto.AssignmentFinalizeItemDTO{}}
	if len(in.Rows) > 0 {
		if res, err = s.grades.FinalizeAssignmentGrades(ctx, classID, actorID, in); err != nil {
			return nil, err
		}
	}
	res.Skipped = append(res.Skipped, skipped...)
	if res.Skipped == nil {
		res.Skipped = []dto.AssignmentFinalizeSkipDTO{}
	}
	return res, nil
}

// finalizeSkipReason: "" khi dòng được chốt; ngược lại lý do bỏ qua.
func finalizeSkipReason(r repository.RosterRow, state, mode string) string {
	switch state {
	case RosterNotSubmitted:
		return "no_submission"
	case RosterFinalized:
		return "already_final"
	case RosterNeedsManualGrading:
		return "not_auto_graded"
	case RosterAwaiting:
	default:
		return "not_graded_yet"
	}
	if r.Score == nil {
		return "not_graded_yet"
	}
	if mode == "accepted" && (r.Verdict == nil || *r.Verdict != string(model.VerdictAccepted) || r.TotalTestCases == nil || *r.TotalTestCases <= 0) {
		return "not_accepted"
	}
	return ""
}

// gradeInputFor: tên/loại điểm của bài trong sổ điểm.
func gradeInputFor(a *model.Assignment) AssignmentFinalizeInput {
	in := AssignmentFinalizeInput{AssignmentID: a.ID, Title: assignmentGradeTitle(a.Title), GradeType: model.GradeAssignment}
	if a.Type == "project" {
		in.GradeType = model.GradeProject
	}
	return in
}

var errAssignmentNotOverdue = apperr.ConflictCode("ASSIGNMENT_NOT_OVERDUE", "Chỉ cho 0 điểm khi bài đã quá hạn hoặc đã đóng.")

// ZeroGrades ("Cho 0 điểm", quyết định PO 04/12): ghi điểm 0 CHƯA CHỐT cho học viên đang học chưa nộp của bài đã quá hạn
// (end_time + ân hạn đã qua) hoặc đã đóng. student_ids rỗng = mọi học viên chưa nộp. Bỏ qua: đã nộp (already_submitted),
// có gia hạn riêng còn hiệu lực (extension_active), đã có điểm của bài (has_grade). Không báo phụ huynh. Hoàn tác được bằng
// ClearZeroGrades tới khi điểm được chốt.
func (s *AssignmentManageService) ZeroGrades(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin bool, req dto.ZeroGradesDTO) (*dto.ZeroGradesResultDTO, error) {
	a, err := s.authorizeRead(ctx, assignmentID, actorID, isAdmin)
	if err != nil {
		return nil, err
	}
	now := s.now()
	if !a.IsPublished {
		return nil, errManageNotPublished
	}
	overdue := a.EndTime != nil && a.EndTime.Add(time.Duration(max(a.GracePeriodMinutes, 0))*time.Minute).Before(now)
	closed := a.ClosedAt != nil && !a.ClosedAt.After(now)
	if !overdue && !closed {
		return nil, errAssignmentNotOverdue
	}
	requested, err := parseStudentIDs(req.StudentIDs)
	if err != nil {
		return nil, err
	}
	classID, err := s.classOf(ctx, assignmentID)
	if err != nil {
		return nil, err
	}
	rows, states, err := s.rosterData(ctx, assignmentID, classID, now)
	if err != nil {
		return nil, err
	}
	idx := map[uuid.UUID]int{}
	for i, r := range rows {
		idx[r.StudentID] = i
	}
	var skipped []dto.AssignmentFinalizeSkipDTO
	in := gradeInputFor(a)
	consider := func(i int, explicit bool) {
		r := rows[i]
		switch {
		case states[i] != RosterNotSubmitted:
			if explicit {
				skipped = append(skipped, dto.AssignmentFinalizeSkipDTO{StudentID: r.StudentID, Reason: "already_submitted"})
			}
		case r.ExtensionStatus != nil && *r.ExtensionStatus == string(model.ExtensionApproved) && r.ApprovedUntil != nil && r.ApprovedUntil.After(now):
			skipped = append(skipped, dto.AssignmentFinalizeSkipDTO{StudentID: r.StudentID, Reason: "extension_active"})
		case r.GradeID != nil:
			skipped = append(skipped, dto.AssignmentFinalizeSkipDTO{StudentID: r.StudentID, Reason: "has_grade"})
		default:
			in.Rows = append(in.Rows, AssignmentFinalizeRow{StudentID: r.StudentID})
		}
	}
	if len(requested) == 0 {
		for i := range rows {
			consider(i, false)
		}
	} else {
		for _, id := range requested {
			i, ok := idx[id]
			if !ok {
				return nil, errStudentNotInClass.WithFields(map[string]any{"student_id": id})
			}
			consider(i, true)
		}
	}
	res := &dto.ZeroGradesResultDTO{Affected: []uuid.UUID{}}
	if len(in.Rows) > 0 {
		if res, err = s.grades.SetAssignmentZeroGrades(ctx, classID, actorID, in); err != nil {
			return nil, err
		}
	}
	res.Skipped = append(res.Skipped, skipped...)
	if res.Skipped == nil {
		res.Skipped = []dto.AssignmentFinalizeSkipDTO{}
	}
	return res, nil
}

// ClearZeroGrades hoàn tác "cho 0 điểm": gỡ điểm 0 chưa chốt của học viên chưa nộp (student_ids rỗng = mọi học viên chưa
// nộp có điểm 0 chưa chốt). Điểm đã chốt không gỡ (grade_final).
func (s *AssignmentManageService) ClearZeroGrades(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin bool, req dto.ZeroGradesDTO) (*dto.ZeroGradesResultDTO, error) {
	if _, err := s.authorizeRead(ctx, assignmentID, actorID, isAdmin); err != nil {
		return nil, err
	}
	requested, err := parseStudentIDs(req.StudentIDs)
	if err != nil {
		return nil, err
	}
	classID, err := s.classOf(ctx, assignmentID)
	if err != nil {
		return nil, err
	}
	rows, states, err := s.rosterData(ctx, assignmentID, classID, s.now())
	if err != nil {
		return nil, err
	}
	stateOf := map[uuid.UUID]int{}
	for i, r := range rows {
		stateOf[r.StudentID] = i
	}
	var targets []uuid.UUID
	var skipped []dto.AssignmentFinalizeSkipDTO
	if len(requested) == 0 {
		for i, r := range rows {
			if states[i] == RosterNotSubmitted && r.GradeID != nil {
				targets = append(targets, r.StudentID)
			}
		}
	} else {
		for _, id := range requested {
			i, ok := stateOf[id]
			switch {
			case !ok:
				skipped = append(skipped, dto.AssignmentFinalizeSkipDTO{StudentID: id, Reason: "not_in_class"})
			case states[i] != RosterNotSubmitted:
				skipped = append(skipped, dto.AssignmentFinalizeSkipDTO{StudentID: id, Reason: "already_submitted"})
			default:
				targets = append(targets, id)
			}
		}
	}
	res := &dto.ZeroGradesResultDTO{Affected: []uuid.UUID{}}
	if len(targets) > 0 {
		if res, err = s.grades.ClearAssignmentZeroGrades(ctx, classID, actorID, assignmentID, targets); err != nil {
			return nil, err
		}
	}
	res.Skipped = append(res.Skipped, skipped...)
	if res.Skipped == nil {
		res.Skipped = []dto.AssignmentFinalizeSkipDTO{}
	}
	return res, nil
}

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
// lần mỗi model.AssignmentReminderCooldown (24 giờ trượt từ lần nhắc trước). Học viên đã nộp bị bỏ qua (already_submitted).
func (s *AssignmentManageService) Remind(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin bool, req dto.RemindAssignmentDTO) (*dto.RemindResultDTO, error) {
	a, err := s.authorizeWrite(ctx, assignmentID, actorID, isAdmin)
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
	ref := dto.TeacherAssignmentRef{ID: a.ID, Title: a.Title, Type: a.Type, Kind: assignmentKind(a.Language, a.StarterCode), Status: assignmentStatus(a, now),
		ClassID: a.ClassID, SessionID: a.SessionID, StartTime: utcPtr(a.StartTime), EndTime: utcPtr(a.EndTime), ClosedAt: utcPtr(a.ClosedAt)}
	if classID, err := s.repo.AssignmentClassID(ctx, a.ID); err == nil && classID != nil {
		ref.ClassID = classID
		if name, err := s.repo.ClassName(ctx, *classID); err == nil && name != "" {
			ref.ClassName = &name
		}
	}
	return a, &ref, nil
}

// Extend gia hạn cả lớp: hạn nộp mới (ở tương lai, sau hạn hiện tại và sau start_time) và mở lại nếu bài đang đóng sớm.
// Gia hạn riêng đã duyệt muộn hơn hạn mới vẫn giữ hiệu lực (hạn của học viên = max(end_time, approved_until)).
func (s *AssignmentManageService) Extend(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin bool, req dto.ExtendAssignmentDTO) (*dto.TeacherAssignmentRef, error) {
	a, err := s.authorizeWrite(ctx, assignmentID, actorID, isAdmin)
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
	if a.EndTime != nil && !end.After(*a.EndTime) {
		return nil, errExtendNotLater
	}
	if a.StartTime != nil && !end.After(*a.StartTime) {
		return nil, errStartAfterEnd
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
	a, err := s.authorizeWrite(ctx, assignmentID, actorID, isAdmin)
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
	a, err := s.authorizeWrite(ctx, assignmentID, actorID, isAdmin)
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
// classID. Quyền: ghi trên bài gốc + quản lý lớp đích (CanManageTarget, ORG_ASSIGNMENTS_MANAGE ở tổ chức của lớp đích, hoặc admin). Lớp đích phải
// CÙNG tổ chức với lớp của bài gốc (hoặc cả hai là lớp cá nhân), không thì 404 như lớp không tồn tại. Bản sao là BẢN NHÁP
// (chưa công bố, chưa đóng), gắn lớp (không gắn phiên live; bài live_coding thành homework). start_time / end_time: theo
// body, không có thì giữ của bài gốc nếu còn ở tương lai; start_time phải trước end_time. Phản hồi không chứa test case.
func (s *AssignmentManageService) Duplicate(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin bool, req dto.DuplicateAssignmentDTO) (*dto.DuplicateAssignmentResultDTO, error) {
	src, err := s.authorizeWrite(ctx, assignmentID, actorID, isAdmin)
	if err != nil {
		return nil, err
	}
	classID, err := uuid.Parse(strings.TrimSpace(req.ClassID))
	if err != nil {
		return nil, apperr.BadRequestCode("ERR_INVALID_ID", "class_id không phải UUID.")
	}
	targetOrg, found, err := s.repo.ClassOrganizationID(ctx, classID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errTargetClassNotFound
	}
	if !isAdmin {
		ok, err := s.assignments.repo.CanManageTarget(ctx, nil, &classID, actorID)
		if err != nil {
			return nil, err
		}
		locked := false
		if !ok {
			if access := s.orgAccess(); access != nil {
				if ok, locked, err = access.OrgClassGrant(ctx, classID, actorID, orgAssignmentWritePerms...); err != nil {
					return nil, err
				}
			}
		}
		if !ok {
			return nil, errTargetClassNotFound
		}
		if locked {
			return nil, ErrPartnerFeeExpiredManage
		}
	}
	var srcOrg *uuid.UUID
	if srcClass, err := s.repo.AssignmentClassID(ctx, src.ID); err != nil {
		return nil, err
	} else if srcClass != nil {
		if srcOrg, _, err = s.repo.ClassOrganizationID(ctx, *srcClass); err != nil {
			return nil, err
		}
	}
	if (srcOrg == nil) != (targetOrg == nil) || (srcOrg != nil && *srcOrg != *targetOrg) {
		return nil, errTargetClassNotFound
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
	if cp.StartTime != nil && cp.EndTime != nil && !cp.StartTime.Before(*cp.EndTime) {
		return nil, errStartAfterEnd
	}
	tests, err := s.testCases.GetByAssignment(ctx, src.ID)
	if err != nil {
		return nil, err
	}
	if err := s.repo.DuplicateAssignment(ctx, &cp, tests); err != nil {
		return nil, err
	}
	out := &dto.DuplicateAssignmentResultDTO{Assignment: s.assignments.toResponseDTO(cp), TestCaseCount: len(tests)}
	for _, tc := range tests {
		if tc.IsHidden {
			out.HiddenTestCaseCount++
		}
	}
	return out, nil
}

var errExtendNotLater = apperr.BadRequestCode("EXTEND_NOT_LATER", "Hạn mới phải sau hạn nộp hiện tại.")

var errStartAfterEnd = apperr.BadRequestCode("ERR_INVALID_TIME_RANGE", "start_time phải trước end_time.")

// ============================================================================
// Chốt điểm hàng loạt
// ============================================================================

// AssignmentFinalizeRow: một học viên cần chốt điểm và điểm tự động (0..100) của bài nộp mới nhất.
type AssignmentFinalizeRow struct {
	StudentID    uuid.UUID
	SubmissionID uuid.UUID
	Score        int
	// KeepManualOnly: chỉ chốt khi trong khoá lớp vẫn còn điểm giảng viên nhập (không phải điểm 0 tự động). Dòng bài tự luận
	// đặt cờ này vì điểm máy chấm 0 không phải điểm thật; điểm đã bị xoá / thay bằng 0 tự động giữa lúc đọc roster và lúc chốt
	// thì bỏ qua (not_auto_graded) thay vì tạo điểm 0 đã chốt.
	KeepManualOnly bool
}

// AssignmentFinalizeInput: lô chốt điểm của một bài.
type AssignmentFinalizeInput struct {
	AssignmentID uuid.UUID
	Title        string
	GradeType    model.GradeType
	Rows         []AssignmentFinalizeRow
	DryRun       bool
	// ZeroBlocked (chỉ cho 0 điểm): kiểm lại trong khoá sổ điểm; "" = được cho 0 điểm, ngược lại lý do bỏ qua.
	ZeroBlocked func(submitted bool, activeUntil *time.Time) string
}

// assignmentGradeTitle: tên điểm của bài trong sổ điểm, cùng quy ước với màn chấm bài của web ("Bài tập: <tên>").
func assignmentGradeTitle(title string) string { return "Bài tập: " + title }

// FinalizeGrades chốt điểm tự động của bài nộp MỚI NHẤT vào sổ điểm lớp (grades.is_final = true). mode accepted (mặc định):
// chỉ bài đạt toàn bộ test/câu; auto_graded: mọi bài đã chấm tự động có kết quả. Học viên đã có điểm đã chốt, cần chấm tay,
// đang chấm/kẹt, đã rời lớp thì bỏ qua. Học viên đã có điểm CHƯA chốt (giảng viên nhập tay) giữ nguyên điểm đó và chỉ được
// đánh dấu đã chốt (kept_manual). Quyền: đọc quản lý bài (giảng viên / chủ tổ chức) + quyền chấm sổ điểm lớp.
func (s *AssignmentManageService) FinalizeGrades(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin bool, req dto.FinalizeAssignmentGradesDTO) (*dto.AssignmentFinalizeResultDTO, error) {
	a, err := s.authorizeWrite(ctx, assignmentID, actorID, isAdmin)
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
			autoScore := 0 // bài tự luận đã chấm tay có thể chưa có điểm máy chấm; điểm được chốt là điểm giảng viên đã nhập
			if r.Score != nil {
				autoScore = *r.Score
			}
			in.Rows = append(in.Rows, AssignmentFinalizeRow{StudentID: r.StudentID, SubmissionID: *r.SubmissionID, Score: autoScore,
				KeepManualOnly: isManualOnlyRow(r)})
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
	if isManualOnlyRow(r) && hasManualGrade(r) {
		return "" // bài tự luận giảng viên đã chấm tay: chốt giữ nguyên điểm đó, không phụ thuộc kết quả máy chấm
	}
	if r.Score == nil {
		return "not_graded_yet"
	}
	if mode == "accepted" && (r.Verdict == nil || *r.Verdict != string(model.VerdictAccepted) || r.TotalTestCases == nil || *r.TotalTestCases <= 0) {
		return "not_accepted"
	}
	return ""
}

// isManualOnlyRow: bài nộp của ngôn ngữ chỉ chấm tay (tự luận), không có điểm máy chấm đáng tin.
func isManualOnlyRow(r repository.RosterRow) bool {
	return r.Language != nil && manualOnlyLanguage(*r.Language)
}

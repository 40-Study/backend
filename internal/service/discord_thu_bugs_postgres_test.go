package service

// Các lỗi backend trên forum Discord bug-report (03/12/2026), Postgres THẬT (schema tạm):
//   - lịch của con: mỗi buổi có giảng viên (dạy thay thắng giảng viên chính), lọc from/to, phân trang, tổng số buổi;
//   - thời khoá biểu/lịch của con không còn buổi của lớp đã lưu trữ;
//   - danh sách bài tập của con chỉ có best_score khi phụ huynh được xem điểm;
//   - /invitations/pending: bỏ lời mời quá hạn, kèm học viên, không lộ token_hash / invitee_email;
//   - GET /api/enrollments?status=active|completed lọc đúng, giá trị khác trả ERR_INVALID_STATUS;
//   - tin nhắn mới cho người nhận offline ghi MỘT thông báo new_message mỗi hội thoại, mở hội thoại thì đánh dấu đã đọc.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/socket"
)

func TestDiscordThuBugs_ChildScheduleInstructorRangePaging_Postgres(t *testing.T) {
	f := newS2Fixture(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	parent, student, teacher, sub := f.user("sch-parent"), f.user("sch-student"), f.user("sch-teacher"), f.user("sch-sub")
	full := "Cô Lan"
	must(f.db.Model(&teacher).Update("full_name", full).Error)
	must(f.db.Create(&model.ParentStudentRelation{ParentUserID: parent.ID, StudentUserID: student.ID, Status: "active", CanViewAttendance: true}).Error)

	active := model.Class{Name: "Toán 9A", Status: "active"}
	archived := model.Class{Name: "Lý 9A", Status: "archived"}
	must(f.db.Create(&active).Error)
	must(f.db.Create(&archived).Error)
	for _, c := range []model.Class{active, archived} {
		must(f.db.Create(&model.StudentClass{StudentID: student.ID, ClassID: c.ID, Status: "active"}).Error)
	}
	must(f.db.Create(&model.TeacherClass{TeacherID: teacher.ID, ClassID: active.ID, Role: "primary"}).Error)
	must(f.db.Create(&model.TeacherClass{TeacherID: teacher.ID, ClassID: archived.ID, Role: "primary"}).Error)

	// 25 buổi sắp tới của lớp đang học (ngày +1..+25), buổi +1 có giảng viên dạy thay; 3 buổi của lớp đã lưu trữ.
	today := time.Now().In(sessionDayZone)
	day := func(n int) time.Time {
		d := today.AddDate(0, 0, n)
		return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC)
	}
	var firstID uuid.UUID
	for i := 1; i <= 25; i++ {
		id := uuid.New()
		if i == 1 {
			firstID = id
		}
		must(f.db.Exec(`INSERT INTO class_sessions (id,class_id,session_number,date,start_time,end_time,status) VALUES (?,?,?,?,'19:00','20:30','scheduled')`,
			id, active.ID, i, day(i).Format("2006-01-02")).Error)
	}
	must(f.db.Exec(`UPDATE class_sessions SET substitute_teacher_id = ? WHERE id = ?`, sub.ID, firstID).Error)
	for i := 1; i <= 3; i++ {
		must(f.db.Exec(`INSERT INTO class_sessions (id,class_id,session_number,date,start_time,end_time,status) VALUES (?,?,?,?,'08:00','09:00','scheduled')`,
			uuid.New(), archived.ID, i, day(i).Format("2006-01-02")).Error)
	}

	svc := &ParentDashboardService{parentStudentRepo: repository.NewParentStudentRepository(f.db), scheduleRepo: repository.NewScheduleRepository(f.db)}

	first, err := svc.GetChildSchedule(ctx, parent.ID, student.ID)
	must(err)
	if first.UpcomingTotal != 25 || len(first.UpcomingSessions) != 20 || first.Page != 1 || first.PageSize != 20 {
		t.Fatalf("trang đầu: total=%d len=%d page=%d size=%d, muốn 25/20/1/20 (không có buổi lớp lưu trữ)",
			first.UpcomingTotal, len(first.UpcomingSessions), first.Page, first.PageSize)
	}
	for _, s := range first.UpcomingSessions {
		if s.ClassID == archived.ID.String() {
			t.Fatalf("lịch của con còn buổi của lớp đã lưu trữ: %+v", s)
		}
	}
	if s := first.UpcomingSessions[0]; s.ID != firstID.String() || s.InstructorID != sub.ID.String() {
		t.Fatalf("buổi dạy thay: %+v, muốn instructor_id = giảng viên dạy thay %s", s, sub.ID)
	}
	if s := first.UpcomingSessions[1]; s.InstructorID != teacher.ID.String() || s.InstructorName != full {
		t.Fatalf("buổi thường: instructor=%q/%q, muốn giảng viên chính %s/%s", s.InstructorID, s.InstructorName, teacher.ID, full)
	}

	second, err := svc.GetChildScheduleRange(ctx, parent.ID, student.ID, dto.ChildScheduleQuery{Page: 2})
	must(err)
	if len(second.UpcomingSessions) != 5 || second.UpcomingSessions[0].SessionNumber != 21 {
		t.Fatalf("trang 2: %d buổi, buổi đầu %+v; muốn 5 buổi bắt đầu từ buổi 21", len(second.UpcomingSessions), second.UpcomingSessions)
	}

	ranged, err := svc.GetChildScheduleRange(ctx, parent.ID, student.ID, dto.ChildScheduleQuery{From: day(3), To: day(5)})
	must(err)
	if ranged.UpcomingTotal != 3 || len(ranged.UpcomingSessions) != 3 || ranged.UpcomingSessions[0].SessionNumber != 3 {
		t.Fatalf("from +3 tới +5: total=%d %+v, muốn đúng buổi 3,4,5", ranged.UpcomingTotal, ranged.UpcomingSessions)
	}

	var known *apperr.KnownError
	if _, err := svc.GetChildScheduleRange(ctx, parent.ID, student.ID, dto.ChildScheduleQuery{From: day(5), To: day(3)}); !errors.As(err, &known) || known.Code != "ERR_INVALID_DATE_RANGE" {
		t.Fatalf("to trước from: err=%v, muốn ERR_INVALID_DATE_RANGE", err)
	}

	// Thời khoá biểu học viên dùng cùng tập lớp: lớp đã lưu trữ không còn.
	ids, err := repository.NewScheduleRepository(f.db).GetStudentClassIDs(ctx, student.ID)
	must(err)
	if len(ids) != 1 || ids[0] != active.ID {
		t.Fatalf("GetStudentClassIDs = %v, muốn chỉ lớp đang học %s", ids, active.ID)
	}
	// Giảng viên: thời khoá biểu bỏ lớp lưu trữ, còn danh sách lớp chung (đơn xin nghỉ) vẫn giữ.
	ids, err = repository.NewScheduleRepository(f.db).GetTeacherScheduleClassIDs(ctx, teacher.ID)
	must(err)
	if len(ids) != 1 || ids[0] != active.ID {
		t.Fatalf("GetTeacherScheduleClassIDs = %v, muốn chỉ lớp đang dạy %s", ids, active.ID)
	}
	ids, err = repository.NewScheduleRepository(f.db).GetTeacherClassIDs(ctx, teacher.ID)
	must(err)
	if len(ids) != 2 {
		t.Fatalf("GetTeacherClassIDs = %v, muốn cả lớp lưu trữ (đơn xin nghỉ cũ vẫn xem được)", ids)
	}
}

func TestDiscordThuBugs_ChildAssignmentsBestScoreNeedsGrades_Postgres(t *testing.T) {
	pf := newParentLinkFixture(t)
	parent, child := pf.user("p", "PARENT"), pf.user("c", "STUDENT")
	rel := model.ParentStudentRelation{ParentUserID: parent.ID, StudentUserID: child.ID, Status: model.ParentStudentStatusActive, CanViewProgress: true, CanViewGrades: true}
	if err := pf.db.Create(&rel).Error; err != nil {
		t.Fatal(err)
	}
	f := &assignmentsFx{t: t, db: pf.db, child: child}
	svc := NewParentDashboardService(repository.NewParentStudentRepository(pf.db), repository.NewUserRepository(pf.db),
		repository.NewEnrollmentRepository(pf.db), nil, nil, repository.NewSubmissionRepository(pf.db), nil)
	class := f.class("Lớp điểm", "active")
	a := model.Assignment{Title: "bai-1", Description: "d", Language: pq.StringArray{"python"}, Type: "homework", ClassID: &class.ID, IsPublished: true}
	if err := pf.db.Create(&a).Error; err != nil {
		t.Fatal(err)
	}
	sub := model.Submission{AssignmentID: a.ID, UserID: child.ID, Language: "python", Code: "x", Verdict: model.VerdictAccepted, TestCasesPassed: 4, TotalTestCases: 4, Score: 90}
	if err := pf.db.Create(&sub).Error; err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	got, err := svc.GetChildAssignments(ctx, parent.ID, child.ID, "", 1, 20)
	if err != nil || len(got.Assignments) != 1 || got.Assignments[0].BestScore == nil || *got.Assignments[0].BestScore != 90 {
		t.Fatalf("có quyền xem điểm: err=%v %+v, muốn best_score 90", err, got)
	}

	if err := pf.db.Model(&rel).Update("can_view_grades", false).Error; err != nil {
		t.Fatal(err)
	}
	got, err = svc.GetChildAssignments(ctx, parent.ID, child.ID, "", 1, 20)
	if err != nil || len(got.Assignments) != 1 {
		t.Fatalf("không quyền xem điểm: err=%v %+v", err, got)
	}
	if got.Assignments[0].BestScore != nil {
		t.Fatalf("không quyền xem điểm vẫn có best_score=%d", *got.Assignments[0].BestScore)
	}
	raw, _ := json.Marshal(got.Assignments[0])
	if strings.Contains(string(raw), "best_score") {
		t.Fatalf("JSON vẫn có best_score: %s", raw)
	}
	if got.Assignments[0].TestCasesPassed != 4 {
		t.Fatalf("số test đạt (tiến độ) phải giữ: %+v", got.Assignments[0])
	}
}

func TestDiscordThuBugs_PendingInvitationsShape_Postgres(t *testing.T) {
	pf := newParentLinkFixture(t)
	ctx := context.Background()
	parent, student := pf.user("p", "PARENT"), pf.user("s", "STUDENT")
	full := "Lê Văn C"
	if err := pf.db.Model(&student).Update("full_name", full).Error; err != nil {
		t.Fatal(err)
	}
	mk := func(expires time.Time) model.ParentInvitation {
		inv := model.ParentInvitation{StudentUserID: student.ID, InviteeEmail: parent.Email, InviteeUserID: &parent.ID, Relationship: "parent",
			Status: model.ParentInvitationStatusPending, TokenHash: "hash-" + uuid.NewString(), ExpiresAt: expires}
		if err := pf.db.Create(&inv).Error; err != nil {
			t.Fatal(err)
		}
		return inv
	}
	live := mk(time.Now().Add(48 * time.Hour))
	mk(time.Now().Add(-time.Hour)) // quá hạn, chưa ai đổi trạng thái

	svc := &ParentInvitationService{invitationRepo: repository.NewParentInvitationRepository(pf.db)}
	got, err := svc.GetPendingInvitations(ctx, parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != live.ID {
		t.Fatalf("pending = %+v, muốn chỉ lời mời còn hạn %s", got, live.ID)
	}
	if got[0].Student == nil || got[0].Student.ID != student.ID || got[0].Student.FullName == nil || *got[0].Student.FullName != full {
		t.Fatalf("thiếu học viên đã mời: %+v", got[0].Student)
	}
	raw, _ := json.Marshal(got)
	for _, leak := range []string{"token_hash", "invitee_email", live.TokenHash, parent.Email} {
		if strings.Contains(string(raw), leak) {
			t.Fatalf("pending lộ %q: %s", leak, raw)
		}
	}
	// Model cũng không bao giờ đưa token_hash ra JSON (GET /invitations/sent trả model).
	if raw, _ := json.Marshal(live); strings.Contains(string(raw), live.TokenHash) {
		t.Fatalf("model.ParentInvitation lộ token_hash: %s", raw)
	}

	// Danh sách đã gửi của học viên: lời mời quá hạn hiện là expired.
	sent, err := svc.GetSentInvitations(ctx, student.ID)
	if err != nil {
		t.Fatal(err)
	}
	statuses := map[uuid.UUID]string{}
	for _, inv := range sent {
		statuses[inv.ID] = inv.Status
	}
	expired := 0
	for id, st := range statuses {
		if id != live.ID && st == model.ParentInvitationStatusExpired {
			expired++
		}
	}
	if statuses[live.ID] != model.ParentInvitationStatusPending || expired != 1 {
		t.Fatalf("sent statuses = %v, muốn lời mời còn hạn pending và lời mời quá hạn expired", statuses)
	}
}

func TestDiscordThuBugs_EnrollmentStatusFilter_Postgres(t *testing.T) {
	f := newS2Fixture(t)
	ctx := context.Background()
	teacher, student := f.user("en-teacher"), f.user("en-student")
	now := time.Now()
	past := now.Add(-time.Hour)
	mk := func(completed, expires *time.Time) model.Enrollment {
		c := f.course(teacher)
		e := model.Enrollment{UserID: student.ID, CourseID: c.ID, CompletedAt: completed, ExpiresAt: expires}
		if err := f.db.Create(&e).Error; err != nil {
			t.Fatal(err)
		}
		return e
	}
	learning := mk(nil, nil)
	done := mk(&past, nil)
	mk(nil, &past) // hết hạn truy cập: không "đang học"

	repo := repository.NewEnrollmentRepository(f.db)
	ids := func(status string) map[uuid.UUID]bool {
		t.Helper()
		list, _, err := repo.GetByUserIDWithStatus(ctx, student.ID, status, 1, 20)
		if err != nil {
			t.Fatal(err)
		}
		out := map[uuid.UUID]bool{}
		for _, e := range list {
			out[e.ID] = true
		}
		return out
	}
	if got := ids(repository.EnrollmentListStatusActive); len(got) != 1 || !got[learning.ID] {
		t.Fatalf("status=active: %v, muốn chỉ %s", got, learning.ID)
	}
	if got := ids(repository.EnrollmentListStatusCompleted); len(got) != 1 || !got[done.ID] {
		t.Fatalf("status=completed: %v, muốn chỉ %s", got, done.ID)
	}
	if got := ids(""); len(got) != 3 {
		t.Fatalf("không lọc: %d ghi danh, muốn 3", len(got))
	}

	svc := &EnrollmentService{enrollmentRepo: repo}
	var known *apperr.KnownError
	if _, err := svc.GetMyEnrollments(ctx, student.ID, "refunded", 1, 20); !errors.As(err, &known) || known.Code != "ERR_INVALID_STATUS" {
		t.Fatalf("status lạ: err=%v, muốn ERR_INVALID_STATUS", err)
	}
}

func TestDiscordThuBugs_NewMessageNoticeGroupedPerConversation_Postgres(t *testing.T) {
	f := newS2Fixture(t)
	sender, offline, muted := f.user("msg-sender"), f.user("msg-offline"), f.user("msg-muted")
	repo := repository.NewNotificationRepository(f.db)
	svc := &ConversationService{notifier: socket.NewNotifier(socket.NewHub())}
	svc.SetMessageNoticeStore(repo)

	convID := uuid.New()
	senderID := sender.ID
	full := "Nguyễn Văn A"
	send := func(content string) {
		msg := dto.MessageResponse{ID: uuid.New(), ConversationID: convID, SenderID: &senderID, SenderName: sender.UserName, SenderFullName: &full, Content: &content}
		for _, p := range []repository.ParticipantRecipient{{UserID: offline.ID}, {UserID: muted.ID, IsMuted: true}} {
			svc.recordNewMessageNotice(p, msg, content)
		}
	}
	notices := func(userID uuid.UUID) []model.Notification {
		t.Helper()
		var out []model.Notification
		if err := f.db.Where("user_id = ? AND notification_type = ?", userID, model.NotificationTypeNewMessage).Find(&out).Error; err != nil {
			t.Fatal(err)
		}
		return out
	}

	send("chào em")
	send("mai học nhé")
	got := notices(offline.ID)
	if len(got) != 1 {
		t.Fatalf("2 tin cùng hội thoại: %d thông báo, muốn gộp thành 1", len(got))
	}
	var data map[string]any
	if err := json.Unmarshal(got[0].Data, &data); err != nil {
		t.Fatal(err)
	}
	if got[0].Content != "mai học nhé" || !strings.Contains(got[0].Title, full) || data["message_count"] != float64(2) ||
		got[0].ReferenceID == nil || *got[0].ReferenceID != convID || data["conversation_id"] != convID.String() {
		t.Fatalf("thông báo gộp: %+v data=%v", got[0], data)
	}
	if n := notices(muted.ID); len(n) != 0 {
		t.Fatalf("người tắt tiếng hội thoại vẫn nhận: %+v", n)
	}

	// Nhiều tin tới cùng lúc (nhóm chat): vẫn một dòng chưa đọc, đếm đủ số tin.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := repo.UpsertConversationMessageNotice(offline.ID, convID, "t", "c", []byte(`{}`)); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if got = notices(offline.ID); len(got) != 1 {
		t.Fatalf("ghi đồng thời: %d thông báo, muốn 1", len(got))
	}
	if err := json.Unmarshal(got[0].Data, &data); err != nil || data["message_count"] != float64(10) {
		t.Fatalf("ghi đồng thời: data=%v err=%v, muốn message_count 10", data, err)
	}

	// Mở hội thoại: thông báo thành đã đọc; tin sau đó tạo thông báo mới.
	if err := repo.MarkConversationMessageNoticesRead(offline.ID, convID); err != nil {
		t.Fatal(err)
	}
	send("có ở đó không")
	got = notices(offline.ID)
	unread := 0
	for _, n := range got {
		if !n.IsRead {
			unread++
		}
	}
	if len(got) != 2 || unread != 1 {
		t.Fatalf("sau khi đọc rồi có tin mới: %d thông báo (%d chưa đọc), muốn 2 (1 chưa đọc)", len(got), unread)
	}
}

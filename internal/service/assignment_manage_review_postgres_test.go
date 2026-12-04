package service

// Các lỗi review độc lập (04/12): hoàn tác cho 0 điểm không xoá điểm 0 giảng viên nhập, cho 0 điểm theo cửa sổ nộp bài,
// quyền chủ tổ chức + scope=org, chấm lại theo lô, báo phụ huynh thử lại khi gửi lỗi, mốc triển khai đầu, các nit.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// orgOwnerOf tạo tổ chức có vai ORG_OWNER (đủ quyền tổ chức như sau backfill GD0) với owner là chủ, trả id tổ chức. Gắn bộ kiểm
// quyền tổ chức thật (PermissionChecker) cho bài tập: từ GD0 B0b quyền ghi bài của tổ chức đi theo ORG_ASSIGNMENTS_MANAGE qua
// org_access.go, không theo tên vai bằng SQL riêng. Test cần authorizer giả thì SetOrgAccess lại sau khi gọi hàm này.
func orgOwnerOf(t *testing.T, e *manageEnv, owner model.User) uuid.UUID {
	t.Helper()
	fx := newOrgPermFx(t, e.f.db)
	org := fx.org("QA org")
	fx.owner(owner, org)
	classRepo, courseRepo := repository.NewClassRepository(e.f.db), repository.NewCourseRepository(e.f.db)
	e.assignments.SetOrgAccess(NewClassOrgAccess(classRepo, courseRepo, fx.checker))
	return org.ID
}

func TestAssignmentManageReview_UndoKeepsTeacherZeroAndLateWindow(t *testing.T) {
	e := newManageEnv(t)
	ctx := context.Background()
	now := time.Now()

	// Cho nộp muộn tối đa 2 ngày: hạn qua 1 ngày vẫn còn cửa sổ nộp muộn -> chưa được cho 0 điểm.
	late := e.assignment(t, model.Assignment{IsPublished: true, EndTime: tptr(now.Add(-24 * time.Hour)), AllowLateSubmission: true, MaxLateDays: 2})
	if _, err := e.svc.ZeroGrades(ctx, late.ID, e.owner.ID, false, dto.ZeroGradesDTO{}); !errors.Is(err, errAssignmentNotOverdue) {
		t.Fatalf("còn cửa sổ nộp muộn: err=%v", err)
	}
	// Đóng sớm thì được.
	if _, err := e.svc.Close(ctx, late.ID, e.owner.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ZeroGrades(ctx, late.ID, e.owner.ID, false, dto.ZeroGradesDTO{StudentIDs: []string{e.s1.ID.String()}}); err != nil {
		t.Fatalf("bài đã đóng: %v", err)
	}

	a := e.assignment(t, model.Assignment{Title: "Z", IsPublished: true, EndTime: tptr(now.Add(-2 * time.Hour)), GracePeriodMinutes: 30}, twoTests()...)
	// s1: giảng viên tự nhập điểm 0. s3: có gia hạn riêng còn hiệu lực.
	teacherZero := model.Grade{StudentID: e.s1.ID, ClassID: e.class.ID, AssignmentID: &a.ID, GradeType: model.GradeAssignment, Title: "Bài tập: Z",
		Score: decimal.Zero, MaxScore: decimal.NewFromInt(10), Weight: decimal.NewFromInt(1), GradedBy: e.owner.ID, GradedAt: now}
	mustCreate(t, e.f.db, &teacherZero)
	mustCreate(t, e.f.db, &model.ExtensionRequest{AssignmentID: a.ID, StudentID: e.s3.ID, Reason: "ốm", RequestedDays: 1,
		Status: model.ExtensionApproved, ApprovedUntil: tptr(now.Add(time.Hour))})
	res, err := e.svc.ZeroGrades(ctx, a.ID, e.owner.ID, false, dto.ZeroGradesDTO{})
	if err != nil {
		t.Fatal(err)
	}
	reasons := map[uuid.UUID]string{}
	for _, sk := range res.Skipped {
		reasons[sk.StudentID] = sk.Reason
	}
	if len(res.Affected) != 1 || res.Affected[0] != e.s2.ID || reasons[e.s1.ID] != "has_grade" || reasons[e.s3.ID] != "extension_active" {
		t.Fatalf("cho 0 điểm: %+v", res)
	}
	gs := e.gradesOf(t, a)
	if gs[e.s2.ID][0].AutoZeroAt == nil {
		t.Fatal("điểm 0 tự động thiếu dấu auto_zero_at")
	}
	// Hoàn tác cả s1 lẫn s2: điểm 0 giảng viên nhập của s1 phải còn.
	undo, err := e.svc.UndoZeroGrades(ctx, a.ID, e.owner.ID, false, dto.ZeroGradesUndoDTO{StudentIDs: []string{e.s1.ID.String(), e.s2.ID.String()}})
	if err != nil {
		t.Fatal(err)
	}
	if len(undo.Affected) != 1 || undo.Affected[0] != e.s2.ID || len(undo.Skipped) != 1 || undo.Skipped[0].Reason != "no_auto_zero_grade" {
		t.Fatalf("hoàn tác: %+v", undo)
	}
	gs = e.gradesOf(t, a)
	if len(gs[e.s1.ID]) != 1 || gs[e.s1.ID][0].ID != teacherZero.ID || len(gs[e.s2.ID]) != 0 {
		t.Fatalf("điểm 0 giảng viên nhập bị xoá: %+v", gs)
	}

	// Cho 0 điểm s2 lại, rồi s2 nộp bài (nộp muộn được giảng viên chấp nhận): chốt điểm thay điểm 0 tự động bằng điểm bài nộp.
	if _, err := e.svc.ZeroGrades(ctx, a.ID, e.owner.ID, false, dto.ZeroGradesDTO{StudentIDs: []string{e.s2.ID.String()}}); err != nil {
		t.Fatal(err)
	}
	e.submission(t, a, e.s2, model.VerdictAccepted, 2, 2, 80, now)
	fin, err := e.svc.FinalizeGrades(ctx, a.ID, e.owner.ID, false, dto.FinalizeAssignmentGradesDTO{StudentIDs: []string{e.s2.ID.String()}})
	if err != nil {
		t.Fatal(err)
	}
	if fin.ReplacedAutoZero != 1 || len(fin.Items) != 1 || fin.Items[0].Action != "replace_auto_zero" {
		t.Fatalf("chốt sau khi nộp: %+v", fin)
	}
	gs = e.gradesOf(t, a)
	if g := gs[e.s2.ID][0]; !g.IsFinal || g.AutoZeroAt != nil || !g.Score.Equal(decimal.NewFromInt(8)) {
		t.Fatalf("điểm s2 sau chốt: %+v", g)
	}

	// Giảng viên sửa điểm 0 tự động -> mất dấu, hoàn tác không gỡ được nữa.
	b := e.assignment(t, model.Assignment{Title: "Y", IsPublished: true, EndTime: tptr(now.Add(-2 * time.Hour))})
	if _, err := e.svc.ZeroGrades(ctx, b.ID, e.owner.ID, false, dto.ZeroGradesDTO{StudentIDs: []string{e.s1.ID.String()}}); err != nil {
		t.Fatal(err)
	}
	g := e.gradesOf(t, b)[e.s1.ID][0]
	zero := 0.0
	if _, err := e.grades.UpdateGrade(ctx, g.ID, e.owner.ID, dto.UpdateGradeDTO{Score: &zero}); err != nil {
		t.Fatal(err)
	}
	if u, err := e.svc.UndoZeroGrades(ctx, b.ID, e.owner.ID, false, dto.ZeroGradesUndoDTO{StudentIDs: []string{e.s1.ID.String()}}); err != nil || len(u.Affected) != 0 {
		t.Fatalf("hoàn tác điểm giảng viên đã sửa: %+v err=%v", u, err)
	}
}

func TestAssignmentManageReview_OrgOwnerWritesAndOrgScope(t *testing.T) {
	e := newManageEnv(t)
	ctx := context.Background()
	now := time.Now()
	orgOwner, otherOwner := e.f.user("org-owner"), e.f.user("org-b-owner")
	orgA, orgB := orgOwnerOf(t, e, orgOwner), orgOwnerOf(t, e, otherOwner)
	e.f.db.Model(&model.Class{}).Where("id = ?", e.class.ID).Update("organization_id", orgA)
	e.f.db.Model(&model.Class{}).Where("id = ?", e.otherClass.ID).Update("organization_id", orgB)

	a := e.assignment(t, model.Assignment{Title: "Org", IsPublished: true, EndTime: tptr(now.Add(-48 * time.Hour))}, twoTests()...)
	b := e.assignment(t, model.Assignment{Title: "Org B", ClassID: &e.otherClass.ID, IsPublished: true, EndTime: tptr(now.Add(-48 * time.Hour))})

	// Chủ tổ chức A ghi được trên bài của lớp thuộc A.
	if _, err := e.svc.Remind(ctx, a.ID, orgOwner.ID, false, dto.RemindAssignmentDTO{}); err != nil {
		t.Fatalf("chủ tổ chức nhắc nộp: %v", err)
	}
	if _, err := e.svc.Extend(ctx, a.ID, orgOwner.ID, false, dto.ExtendAssignmentDTO{EndTime: now.Add(24 * time.Hour).Format(time.RFC3339)}); err != nil {
		t.Fatalf("chủ tổ chức gia hạn: %v", err)
	}
	// ... nhưng không trên bài của tổ chức B.
	if _, err := e.svc.Close(ctx, b.ID, orgOwner.ID, false); !errors.Is(err, errManageAssignmentNotFound) {
		t.Fatalf("chủ tổ chức A đóng bài tổ chức B: err=%v", err)
	}

	// scope=org: chỉ chủ tổ chức đang chọn; active_org giả (tổ chức mình không làm chủ) -> 403.
	if _, err := e.svc.ResolveOrgScope(ctx, orgOwner.ID, &orgB); !errors.Is(err, errOrgScopeDenied) {
		t.Fatalf("chủ A xin scope tổ chức B: err=%v", err)
	}
	if _, err := e.svc.ResolveOrgScope(ctx, e.owner.ID, &orgA); !errors.Is(err, errOrgScopeDenied) {
		t.Fatalf("giảng viên không phải chủ xin scope=org: err=%v", err)
	}
	if _, err := e.svc.ResolveOrgScope(ctx, orgOwner.ID, nil); !errors.Is(err, errOrgScopeDenied) {
		t.Fatalf("không có tổ chức đang chọn: err=%v", err)
	}
	scope, err := e.svc.ResolveOrgScope(ctx, orgOwner.ID, &orgA)
	if err != nil {
		t.Fatal(err)
	}
	list, err := e.svc.ListAssignments(ctx, orgOwner.ID, TeacherAssignmentQuery{Scope: scope})
	if err != nil || list.Total != 1 || list.Items[0].ID != a.ID || !list.Items[0].CanWrite {
		t.Fatalf("danh sách scope=org: %+v err=%v", list, err)
	}
	// Bài cá nhân của chủ tổ chức (không có) không lẫn vào, bài tổ chức B không lộ.
	mustCreate(t, e.f.db, &model.ExtensionRequest{AssignmentID: a.ID, StudentID: e.s1.ID, Reason: "ốm", RequestedDays: 1,
		RequestedUntil: tptr(now.Add(48 * time.Hour)), Status: model.ExtensionPending})
	todo, err := e.svc.Todo(ctx, orgOwner.ID, scope, nil, 20)
	if err != nil {
		t.Fatal(err)
	}
	if todo.Scope != "org" || todo.BadgeCount != 0 || todo.OrgBadgeCount == nil || *todo.OrgBadgeCount != 1 || todo.PendingExtensions.Count != 1 {
		t.Fatalf("todo scope=org: %+v", todo)
	}
	personal, err := e.svc.TodoCount(ctx, orgOwner.ID, ManageScope{})
	if err != nil || personal.BadgeCount != 0 || personal.OrgBadgeCount != nil {
		t.Fatalf("badge cá nhân của chủ tổ chức không được cộng việc tổ chức: %+v err=%v", personal, err)
	}
	// Nhân bản sang lớp khác tổ chức: 404 dù người gọi quản lý cả hai lớp.
	mustCreate(t, e.f.db, &model.TeacherClass{TeacherID: e.owner.ID, ClassID: e.otherClass.ID, Role: "primary"})
	if _, err := e.svc.Duplicate(ctx, a.ID, e.owner.ID, false, dto.DuplicateAssignmentDTO{ClassID: e.otherClass.ID.String()}); !errors.Is(err, errTargetClassNotFound) {
		t.Fatalf("nhân bản khác tổ chức: err=%v", err)
	}
}

func TestAssignmentManageReview_RegradeMarksAllInBatches(t *testing.T) {
	e := newManageEnv(t)
	ctx := context.Background()
	now := time.Now()
	a := e.assignment(t, model.Assignment{IsPublished: true}, twoTests()...)
	for _, u := range []model.User{e.s1, e.s2, e.s3} {
		e.submission(t, a, u, model.VerdictAccepted, 2, 2, 100, now.Add(-time.Hour))
	}
	repo := repository.NewAssignmentManageRepository(e.f.db)
	n, err := repo.MarkLatestForRegrade(ctx, a.ID, judgeableLanguageNames(), now, 1)
	if err != nil || n != 3 {
		t.Fatalf("đánh dấu theo lô 1: %d err=%v, muốn 3", n, err)
	}
	marks, _ := repo.ListRegradeMarks(ctx, a.ID, 10)
	if len(marks) != 3 {
		t.Fatalf("dấu: %d", len(marks))
	}
	// Đánh dấu lại: dấu cũ chỉ được đặt mốc mới, không thêm dòng.
	later := now.Add(time.Minute)
	if n, err := repo.MarkLatestForRegrade(ctx, a.ID, judgeableLanguageNames(), later, 1); err != nil || n != 3 {
		t.Fatalf("đánh dấu lại: %d err=%v", n, err)
	}
	marks, _ = repo.ListRegradeMarks(ctx, a.ID, 10)
	for _, m := range marks {
		if !m.RegradeRequestedAt.After(now.Add(30 * time.Second)) {
			t.Fatalf("mốc dấu không được đặt lại: %v", m.RegradeRequestedAt)
		}
	}
	// Có điểm đã chốt: phản hồi chấm lại tay báo số điểm đã chốt.
	mustCreate(t, e.f.db, &model.Grade{StudentID: e.s1.ID, ClassID: e.class.ID, AssignmentID: &a.ID, GradeType: model.GradeAssignment,
		Title: "Bài tập", Score: decimal.NewFromInt(10), MaxScore: decimal.NewFromInt(10), Weight: decimal.NewFromInt(1), GradedBy: e.owner.ID,
		GradedAt: now, IsFinal: true})
	res, err := e.svc.RequestRegrade(ctx, a.ID, e.owner.ID, false)
	if err != nil || res.FinalizedGrades != 1 {
		t.Fatalf("chấm lại tay: %+v err=%v", res, err)
	}
	e.svc.waitRegrade()
}

func TestAssignmentManageReview_OverdueRetryAndDeployMarker(t *testing.T) {
	e := newManageEnv(t)
	ctx := context.Background()
	now := time.Now()
	a := e.assignment(t, model.Assignment{Title: "Q", IsPublished: true, EndTime: tptr(now.Add(-2 * time.Hour))})

	e.notifier.setFail(errors.New("db down"))
	if _, err := e.svc.RunOverdueParentSweep(ctx, now); err != nil {
		t.Fatal(err)
	}
	var marks int64
	e.f.db.Model(&model.AssignmentOverdueParentNotice{}).Where("assignment_id = ? AND student_id = ?", a.ID, e.s2.ID).Count(&marks)
	if marks != 0 {
		t.Fatal("gửi lỗi mà dấu vẫn còn: sẽ không bao giờ báo lại")
	}
	e.notifier.setFail(nil)
	if _, err := e.svc.RunOverdueParentSweep(ctx, now.Add(15*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := e.notifier.ofType(model.NotificationTypeChildAssignmentOverdue); len(got) != 1 {
		t.Fatalf("lần quét sau khi hết lỗi: %d thông báo, muốn 1", len(got))
	}

	// Hạn riêng đã duyệt: chỉ báo sau max(end_time, approved_until) + ân hạn.
	b := e.assignment(t, model.Assignment{Title: "Ext", IsPublished: true, EndTime: tptr(now.Add(-2 * time.Hour))})
	ext := model.ExtensionRequest{AssignmentID: b.ID, StudentID: e.s2.ID, Reason: "ốm", RequestedDays: 1,
		Status: model.ExtensionApproved, ApprovedUntil: tptr(now.Add(time.Hour))}
	mustCreate(t, e.f.db, &ext)
	if _, err := e.svc.RunOverdueParentSweep(ctx, now); err != nil {
		t.Fatal(err)
	}
	if got := e.notifier.ofType(model.NotificationTypeChildAssignmentOverdue); len(got) != 1 {
		t.Fatalf("hạn riêng còn hiệu lực mà vẫn báo: %d thông báo", len(got))
	}
	e.f.db.Model(&model.ExtensionRequest{}).Where("id = ?", ext.ID).Update("approved_until", now.Add(-20*time.Minute)) // ân hạn mặc định 15 phút
	if _, err := e.svc.RunOverdueParentSweep(ctx, now); err != nil {
		t.Fatal(err)
	}
	if got := e.notifier.ofType(model.NotificationTypeChildAssignmentOverdue); len(got) != 2 {
		t.Fatalf("hạn riêng (+ ân hạn) đã qua: %d thông báo, muốn 2", len(got))
	}

	// Mốc triển khai đầu: bài hết hạn TRƯỚC lần đầu job chạy không bị báo dồn.
	e.f.db.Exec("UPDATE assignment_job_markers SET started_at = ? WHERE name = ?", now.Add(-time.Hour), overdueParentJobName)
	e.assignment(t, model.Assignment{Title: "Cũ", IsPublished: true, EndTime: tptr(now.Add(-3 * time.Hour))})
	if _, err := e.svc.RunOverdueParentSweep(ctx, now.Add(30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := e.notifier.ofType(model.NotificationTypeChildAssignmentOverdue); len(got) != 2 {
		t.Fatalf("bài quá hạn trước mốc triển khai vẫn bị báo: %d", len(got))
	}
}

func TestAssignmentManageReview_Nits(t *testing.T) {
	e := newManageEnv(t)
	ctx := context.Background()
	now := time.Now()
	a := e.assignment(t, model.Assignment{IsPublished: true, StartTime: tptr(now.Add(-time.Hour)), EndTime: tptr(now.Add(10 * time.Hour))})

	// Gia hạn phải sau hạn hiện tại.
	_, err := e.svc.Extend(ctx, a.ID, e.owner.ID, false, dto.ExtendAssignmentDTO{EndTime: now.Add(5 * time.Hour).Format(time.RFC3339)})
	wantCode(t, err, "EXTEND_NOT_LATER")
	// Lý do chỉ có khoảng trắng.
	if _, err := e.svc.CreateExtensionRequest(ctx, a.ID, e.s1.ID, dto.CreateExtensionRequestDTO{Reason: "   ", RequestedUntil: now.Add(20 * time.Hour).Format(time.RFC3339)}); err == nil {
		t.Fatal("lý do rỗng được chấp nhận")
	}
	er, err := e.svc.CreateExtensionRequest(ctx, a.ID, e.s1.ID, dto.CreateExtensionRequestDTO{Reason: "ốm", RequestedUntil: now.Add(20 * time.Hour).Format(time.RFC3339)})
	if err != nil || er.StudentName == "" {
		t.Fatalf("tạo yêu cầu: %+v err=%v (student_name phải có)", er, err)
	}
	// Duyệt quá 30 ngày sau hạn.
	tooLate := now.Add(40 * 24 * time.Hour).Format(time.RFC3339)
	if _, err := e.svc.DecideExtensionRequest(ctx, er.ID, e.owner.ID, false, true, dto.DecideExtensionRequestDTO{ApprovedUntil: &tooLate}); !errors.Is(err, errExtensionTooLong) {
		t.Fatalf("duyệt quá 30 ngày: err=%v", err)
	}
	// Nhân bản: start_time sau end_time.
	start, end := now.Add(48*time.Hour).Format(time.RFC3339), now.Add(24*time.Hour).Format(time.RFC3339)
	if _, err := e.svc.Duplicate(ctx, a.ID, e.owner.ID, false, dto.DuplicateAssignmentDTO{ClassID: e.class2.ID.String(), StartTime: &start, EndTime: &end}); !errors.Is(err, errStartAfterEnd) {
		t.Fatalf("nhân bản start > end: err=%v", err)
	}

	// Đóng sớm rồi một bài nộp được ghi SAU lúc đóng (đua với kiểm tra): bị thu hồi.
	if _, err := e.svc.Close(ctx, a.ID, e.owner.ID, false); err != nil {
		t.Fatal(err)
	}
	raced := e.submission(t, a, e.s2, model.VerdictPending, 0, 0, 0, time.Now().Add(time.Second))
	if revoked, err := e.svc.RevokeIfClosedBefore(ctx, raced.ID); err != nil || !revoked {
		t.Fatalf("bài nộp sau lúc đóng: revoked=%v err=%v", revoked, err)
	}
	early := e.submission(t, a, e.s3, model.VerdictPending, 0, 0, 0, now.Add(-time.Hour))
	if revoked, _ := e.svc.RevokeIfClosedBefore(ctx, early.ID); revoked {
		t.Fatal("bài nộp trước lúc đóng bị thu hồi")
	}

	// status là phép HỢP: draft + awaiting_finalization trả cả hai loại bài.
	draft := e.assignment(t, model.Assignment{Title: "nháp", IsPublished: false})
	await := e.assignment(t, model.Assignment{Title: "chờ", IsPublished: true, EndTime: tptr(now.Add(72 * time.Hour))}, twoTests()...)
	e.submission(t, await, e.s1, model.VerdictAccepted, 2, 2, 100, now.Add(-time.Hour))
	list, err := e.svc.ListAssignments(ctx, e.owner.ID, TeacherAssignmentQuery{Statuses: []string{"draft", "awaiting_finalization"}})
	if err != nil {
		t.Fatal(err)
	}
	got := map[uuid.UUID]bool{}
	for _, it := range list.Items {
		got[it.ID] = true
	}
	if !got[draft.ID] || !got[await.ID] {
		t.Fatalf("status hợp: %+v", list.Items)
	}

	// Học viên bị xoá mềm không được tính vào sĩ số.
	e.f.db.Exec("UPDATE users SET deleted_at = now() WHERE id = ?", e.s3.ID)
	list, err = e.svc.ListAssignments(ctx, e.owner.ID, TeacherAssignmentQuery{Statuses: []string{"awaiting_finalization"}})
	if err != nil || list.Total != 1 || list.Items[0].StudentCount != 2 {
		t.Fatalf("sĩ số loại user đã xoá: %+v err=%v", list.Items, err)
	}
}

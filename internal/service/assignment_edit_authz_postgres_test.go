package service

// Nhóm sửa bài /assignments/:id (PUT, xoá, công bố/huỷ, test case) theo luật ghi của quản lý bài tập — quyết định PO 04/12:
// chủ tổ chức của lớp sửa được; chủ tổ chức khác 404; học viên 403; lớp đối tác hết hạn phí sàn 403 PLATFORM_FEE_EXPIRED
// trên đường chủ tổ chức. Kèm kiểm tra dữ liệu của PUT bài và PUT test case (chấm lại khi đổi nội dung test). Postgres thật.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestAssignmentEdit_OrgOwnerEditsWholeGroup(t *testing.T) {
	e := newManageEnv(t)
	ctx := context.Background()
	now := time.Now()
	orgOwner, otherOwner := e.f.user("edit-owner"), e.f.user("edit-b-owner")
	orgA, orgB := orgOwnerOf(t, e, orgOwner), orgOwnerOf(t, e, otherOwner)
	e.f.db.Model(&model.Class{}).Where("id = ?", e.class.ID).Update("organization_id", orgA)
	e.f.db.Model(&model.Class{}).Where("id = ?", e.otherClass.ID).Update("organization_id", orgB)

	a := e.assignment(t, model.Assignment{Title: "Bài sửa", EndTime: tptr(now.Add(48 * time.Hour))}, twoTests()...)
	tcs, err := repository.NewTestCaseRepository(e.f.db).GetByAssignment(ctx, a.ID)
	if err != nil || len(tcs) != 2 {
		t.Fatalf("test case: %v %v", tcs, err)
	}

	// Chủ tổ chức của lớp: được sửa cả nhóm.
	if err := e.svc.AuthorizeEdit(ctx, a.ID, orgOwner.ID, false); err != nil {
		t.Fatalf("chủ tổ chức sửa bài: %v", err)
	}
	title := "Bài sửa bởi chủ tổ chức"
	if got, err := e.assignments.Update(ctx, a.ID, dto.UpdateAssignmentDTO{Title: &title}); err != nil || got.Title != title {
		t.Fatalf("PUT bài: %+v err=%v", got, err)
	}
	newOut := "11"
	if got, err := e.assignments.UpdateTestCase(ctx, a.ID, tcs[0].ID, dto.UpdateTestCaseDTO{ExpectedOutput: &newOut}); err != nil || got.ExpectedOutput != newOut {
		t.Fatalf("PUT test case: %+v err=%v", got, err)
	}
	if _, err := e.assignments.Publish(ctx, a.ID, nil); err != nil {
		t.Fatalf("công bố: %v", err)
	}

	// Học viên (xem được bài đã công bố): 403; chủ tổ chức khác: 404 (không lộ bài).
	if err := e.svc.AuthorizeEdit(ctx, a.ID, e.s1.ID, false); !errors.Is(err, errManageAssignmentDenied) {
		t.Fatalf("học viên sửa bài: err=%v, muốn 403", err)
	}
	if err := e.svc.AuthorizeEdit(ctx, a.ID, otherOwner.ID, false); !errors.Is(err, errManageAssignmentNotFound) {
		t.Fatalf("chủ tổ chức B sửa bài tổ chức A: err=%v, muốn 404", err)
	}
	if err := e.svc.AuthorizeEdit(ctx, a.ID, e.stranger.ID, false); !errors.Is(err, errManageAssignmentNotFound) {
		t.Fatalf("người lạ: err=%v, muốn 404", err)
	}

	// Lớp đối tác hết hạn phí sàn: chủ tổ chức 403 PLATFORM_FEE_EXPIRED; giảng viên quản lý bài trực tiếp không bị nhánh này.
	locked := WithPartnerGate(ctx, manageLockGate{db: e.f.db, classes: map[uuid.UUID]bool{e.class.ID: true, e.otherClass.ID: true}})
	if err := e.svc.AuthorizeEdit(locked, a.ID, orgOwner.ID, false); !errors.Is(err, ErrPartnerFeeExpiredManage) {
		t.Fatalf("chủ tổ chức khi khoá: err=%v", err)
	}
	if err := e.svc.AuthorizeEdit(locked, a.ID, otherOwner.ID, false); !errors.Is(err, errManageAssignmentNotFound) {
		t.Fatalf("kiểm quyền trước khoá: err=%v, muốn 404", err)
	}
	if err := e.svc.AuthorizeEdit(locked, a.ID, e.owner.ID, false); err != nil {
		t.Fatalf("giảng viên quản lý bài: %v", err)
	}
	// Người không có quyền trên bài ở lớp đang khoá: 404 như bài không xem được (không lộ bài tồn tại / đang khoá).
	if err := e.svc.AuthorizeEdit(locked, a.ID, e.s1.ID, false); !errors.Is(err, errManageAssignmentNotFound) {
		t.Fatalf("học viên khi lớp khoá: err=%v, muốn 404", err)
	}
	if err := e.svc.AuthorizeEdit(locked, a.ID, e.stranger.ID, false); !errors.Is(err, errManageAssignmentNotFound) {
		t.Fatalf("người lạ khi lớp khoá: err=%v, muốn 404", err)
	}

	// Huỷ công bố + xoá (chưa có bài nộp) qua chủ tổ chức.
	if _, err := e.assignments.Unpublish(ctx, a.ID); err != nil {
		t.Fatalf("huỷ công bố: %v", err)
	}
	if err := e.assignments.DeleteTestCase(ctx, a.ID, tcs[1].ID); err != nil {
		t.Fatalf("xoá test case: %v", err)
	}
	if err := e.assignments.Delete(ctx, a.ID); err != nil {
		t.Fatalf("xoá bài: %v", err)
	}
	var left int64
	e.f.db.Model(&model.Assignment{}).Where("id = ?", a.ID).Count(&left)
	if left != 0 {
		t.Fatalf("bài vẫn còn sau khi xoá")
	}
}

func TestAssignmentEdit_UpdateValidationAndTestCaseRegrade(t *testing.T) {
	e := newManageEnv(t)
	ctx := context.Background()
	now := time.Now()
	start, end := now.Add(24*time.Hour), now.Add(72*time.Hour)
	a := e.assignment(t, model.Assignment{IsPublished: true, StartTime: &start, EndTime: &end}, twoTests()...)

	bad := "2026-13-45 10:00"
	_, err := e.assignments.Update(ctx, a.ID, dto.UpdateAssignmentDTO{StartTime: &bad})
	wantCode(t, err, "ERR_INVALID_TIME")
	_, err = e.assignments.Update(ctx, a.ID, dto.UpdateAssignmentDTO{EndTime: &bad})
	wantCode(t, err, "ERR_INVALID_TIME")
	// Chỉ gửi end_time, gộp với start_time đang lưu: end <= start -> ERR_INVALID_TIME_RANGE.
	early := now.Add(12 * time.Hour).Format(time.RFC3339)
	_, err = e.assignments.Update(ctx, a.ID, dto.UpdateAssignmentDTO{EndTime: &early})
	wantCode(t, err, "ERR_INVALID_TIME_RANGE")
	late := now.Add(96 * time.Hour).Format(time.RFC3339)
	_, err = e.assignments.Update(ctx, a.ID, dto.UpdateAssignmentDTO{StartTime: &late})
	wantCode(t, err, "ERR_INVALID_TIME_RANGE")
	var stored model.Assignment
	e.f.db.First(&stored, "id = ?", a.ID)
	if stored.StartTime == nil || !stored.StartTime.Round(time.Second).Equal(start.Round(time.Second)) {
		t.Fatalf("start_time bị ghi dù lỗi: %v", stored.StartTime)
	}
	okStart, okEnd := now.Add(2*time.Hour).Format(time.RFC3339), now.Add(100*time.Hour).Format(time.RFC3339)
	if _, err := e.assignments.Update(ctx, a.ID, dto.UpdateAssignmentDTO{StartTime: &okStart, EndTime: &okEnd}); err != nil {
		t.Fatalf("đổi cả start/end hợp lệ: %v", err)
	}

	// PUT test case: test của bài khác / không tồn tại -> 404.
	other := e.assignment(t, model.Assignment{IsPublished: true, EndTime: tptr(now.Add(24 * time.Hour))}, twoTests()...)
	otherTests, _ := repository.NewTestCaseRepository(e.f.db).GetByAssignment(ctx, other.ID)
	x := "x"
	_, err = e.assignments.UpdateTestCase(ctx, a.ID, otherTests[0].ID, dto.UpdateTestCaseDTO{ExpectedOutput: &x})
	wantCode(t, err, "ERR_NOT_FOUND")
	_, err = e.assignments.UpdateTestCase(ctx, a.ID, uuid.New(), dto.UpdateTestCaseDTO{ExpectedOutput: &x})
	wantCode(t, err, "ERR_NOT_FOUND")

	sub := e.submission(t, a, e.s1, model.VerdictAccepted, 2, 2, 100, now.Add(-time.Hour))
	tests, _ := repository.NewTestCaseRepository(e.f.db).GetByAssignment(ctx, a.ID)
	load := func() model.Submission {
		var s model.Submission
		if err := e.f.db.First(&s, "id = ?", sub.ID).Error; err != nil {
			t.Fatal(err)
		}
		return s
	}
	// Máy chấm "sập" để dấu chấm lại được giữ: thấy rõ thao tác nào có đánh dấu.
	setJudgeFail := func(err error) {
		e.judge.mu.Lock()
		e.judge.fail = err
		e.judge.mu.Unlock()
	}
	setJudgeFail(errors.New("connection refused"))

	// Chỉ đổi display_order: không chấm lại; trả dòng mới (updated_at mới).
	order := 7
	got, err := e.assignments.UpdateTestCase(ctx, a.ID, tests[0].ID, dto.UpdateTestCaseDTO{DisplayOrder: &order})
	if err != nil || got.DisplayOrder != 7 || !got.UpdatedAt.After(tests[0].UpdatedAt) {
		t.Fatalf("đổi display_order: %+v err=%v (updated_at cũ %v)", got, err, tests[0].UpdatedAt)
	}
	e.svc.waitRegrade()
	if s := load(); s.RegradeRequestedAt != nil {
		t.Fatalf("đổi display_order mà bị đánh dấu chấm lại: %v", s.RegradeRequestedAt)
	}

	// Đổi is_hidden: chấm lại (làm mới test_results của bài nộp cũ theo trạng thái ẩn mới).
	hidden := true
	if got, err := e.assignments.UpdateTestCase(ctx, a.ID, tests[0].ID, dto.UpdateTestCaseDTO{IsHidden: &hidden}); err != nil || !got.IsHidden {
		t.Fatalf("đổi is_hidden: %+v err=%v", got, err)
	}
	e.svc.waitRegrade()
	if s := load(); s.RegradeRequestedAt == nil || s.Verdict != model.VerdictAccepted {
		t.Fatalf("đổi is_hidden phải đánh dấu chấm lại: verdict=%s mark=%v", s.Verdict, s.RegradeRequestedAt)
	}
	setJudgeFail(nil)
	if err := e.svc.RunRegradeSweep(ctx); err != nil {
		t.Fatal(err)
	}
	e.svc.waitRegrade()
	if s := load(); s.RegradeRequestedAt != nil || s.Verdict != model.VerdictAccepted {
		t.Fatalf("sweep sau khi máy chấm hồi phục: verdict=%s mark=%v", s.Verdict, s.RegradeRequestedAt)
	}

	// UpdateContent không ghi được dòng nào (test case bị xoá giữa chừng) -> nil, service trả 404.
	if row, err := repository.NewTestCaseRepository(e.f.db).UpdateContent(ctx, &model.TestCase{BaseModel: model.BaseModel{ID: uuid.New()}, AssignmentID: a.ID, Input: "1", ExpectedOutput: "1"}); err != nil || row != nil {
		t.Fatalf("UpdateContent test case không tồn tại: %+v err=%v", row, err)
	}

	// Đổi expected_output: cùng hook chấm lại như thêm/xoá — bài nộp mới nhất trượt test này.
	if _, err := e.assignments.UpdateTestCase(ctx, a.ID, tests[0].ID, dto.UpdateTestCaseDTO{ExpectedOutput: &x}); err != nil {
		t.Fatal(err)
	}
	e.svc.waitRegrade()
	if s := load(); s.Verdict != model.VerdictWrongAnswer || s.TestCasesPassed != 1 || s.TotalTestCases != 2 || s.RegradeRequestedAt != nil {
		t.Fatalf("sau khi đổi expected_output: verdict=%s %d/%d mark=%v", s.Verdict, s.TestCasesPassed, s.TotalTestCases, s.RegradeRequestedAt)
	}
}

// Tạo bài: thời điểm sai RFC3339 -> ERR_INVALID_TIME (trước đây bỏ qua im lặng); start >= end -> ERR_INVALID_TIME_RANGE;
// chuỗi rỗng = không gửi. Sửa bài: chỉ xét start < end khi start/end THỰC SỰ đổi (dòng cũ lệch vẫn sửa được tiêu đề).
func TestAssignmentEdit_CreateTimesAndUnchangedRange(t *testing.T) {
	e := newManageEnv(t)
	ctx := context.Background()
	now := time.Now()
	sp := func(s string) *string { return &s }
	base := func() dto.CreateAssignmentDTO {
		return dto.CreateAssignmentDTO{ClassID: e.class.ID.String(), Type: "homework", Title: "Bài tạo", Description: "d",
			Difficulty: "easy", Language: []string{"text"}}
	}

	req := base()
	req.EndTime = sp("ngày mai")
	_, err := e.assignments.Create(ctx, e.owner.ID, false, req)
	wantCode(t, err, "ERR_INVALID_TIME")
	req = base()
	req.StartTime = sp("2026-12-05 08:00")
	_, err = e.assignments.Create(ctx, e.owner.ID, false, req)
	wantCode(t, err, "ERR_INVALID_TIME")
	req = base()
	req.StartTime, req.EndTime = sp(now.Add(48*time.Hour).Format(time.RFC3339)), sp(now.Add(24*time.Hour).Format(time.RFC3339))
	_, err = e.assignments.Create(ctx, e.owner.ID, false, req)
	wantCode(t, err, "ERR_INVALID_TIME_RANGE")

	// Hợp lệ: cả định dạng của web (toISOString, có mili giây, Z) và mobile; start rỗng = không gửi.
	req = base()
	req.StartTime, req.EndTime = sp(""), sp(now.Add(24*time.Hour).UTC().Format("2006-01-02T15:04:05.000Z"))
	created, err := e.assignments.Create(ctx, e.owner.ID, false, req)
	if err != nil || created.StartTime != nil || created.EndTime == nil {
		t.Fatalf("tạo bài hợp lệ: %+v err=%v", created, err)
	}

	// Dòng cũ lệch (start sau end): sửa tiêu đề, hoặc gửi lại đúng start/end cũ, vẫn được; đổi end thì bị xét.
	start, end := now.Add(72*time.Hour), now.Add(48*time.Hour)
	legacy := e.assignment(t, model.Assignment{StartTime: &start, EndTime: &end})
	title := "Sửa tiêu đề bài cũ"
	if _, err := e.assignments.Update(ctx, legacy.ID, dto.UpdateAssignmentDTO{Title: &title}); err != nil {
		t.Fatalf("sửa tiêu đề dòng lệch: %v", err)
	}
	if _, err := e.assignments.Update(ctx, legacy.ID, dto.UpdateAssignmentDTO{Title: &title,
		StartTime: sp(start.Format(time.RFC3339)), EndTime: sp(end.Format(time.RFC3339))}); err != nil {
		t.Fatalf("gửi lại start/end cũ: %v", err)
	}
	_, err = e.assignments.Update(ctx, legacy.ID, dto.UpdateAssignmentDTO{EndTime: sp(now.Add(60 * time.Hour).Format(time.RFC3339))})
	wantCode(t, err, "ERR_INVALID_TIME_RANGE")

	// can_write trên danh sách: phạm vi cá nhân = bài mình quản lý -> true.
	list, err := e.svc.ListAssignments(ctx, e.owner.ID, TeacherAssignmentQuery{PageSize: 100})
	if err != nil || len(list.Items) == 0 {
		t.Fatalf("danh sách: %+v err=%v", list, err)
	}
	for _, it := range list.Items {
		if !it.CanWrite {
			t.Errorf("bài %s: can_write=false ở phạm vi cá nhân", it.ID)
		}
	}
}

package service

// Postgres thật: khoá của tổ chức đi hai cửa duyệt. Tổ chức duyệt nội bộ trước (COURSES_APPROVE_OWN_ORG), rồi admin hệ thống
// duyệt công khai như cũ. Vai thật theo bộ vai mặc định. Bỏ kiểm org_approved_at ở ApplyReviewAction thì ca "admin duyệt khi chưa
// qua tổ chức" ĐỎ; bỏ ForOrganization thì ca "chủ tổ chức khác" ĐỎ; bỏ bộ lọc hàng chờ thì ca "hàng chờ admin" ĐỎ.

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type reviewNotes struct {
	mu   sync.Mutex
	sent []dto.CreateNotificationDTO
}

func (n *reviewNotes) SendNotification(req dto.CreateNotificationDTO) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.sent = append(n.sent, req)
	return nil
}

func (e *courseOrgEnv) reviewSvc() (*CourseReviewService, *reviewNotes) {
	svc := NewCourseReviewService(repository.NewCourseReviewRepository(e.db)).WithOrgAccess(repository.NewClassRepository(e.db), e.checker)
	notes := &reviewNotes{}
	svc.SetNotifier(notes)
	return svc, notes
}

// readyCourse: khoá đủ điều kiện nộp duyệt (ảnh bìa, mô tả, một bài có nội dung), thuộc tổ chức org hoặc cá nhân (org nil).
func (e *courseOrgEnv) readyCourse(org *model.Organization, author model.User) model.Course {
	e.t.Helper()
	c := e.course(author)
	updates := map[string]any{"status": model.CourseStatusDraft, "is_free": true, "thumbnail_url": "https://cdn.test/c.png", "description": "Mô tả"}
	if org != nil {
		updates["organization_id"] = org.ID
	}
	if err := e.db.Model(&model.Course{}).Where("id = ?", c.ID).Updates(updates).Error; err != nil {
		e.t.Fatal(err)
	}
	lesson := e.lessonOf(c)
	body := "<p>nội dung</p>"
	if err := e.db.Create(&model.LessonContent{LessonID: lesson.ID, Type: model.LessonContentTypeArticle, ArticleBody: &body}).Error; err != nil {
		e.t.Fatal(err)
	}
	return e.reload(c)
}

func adminQueueIDs(t *testing.T, svc *CourseReviewService) map[uuid.UUID]dto.AdminCourseReviewItemDTO {
	t.Helper()
	list, err := svc.ListForReview(context.Background(), model.CourseStatusPendingReview, "", 1, 100)
	if err != nil {
		t.Fatal(err)
	}
	out := map[uuid.UUID]dto.AdminCourseReviewItemDTO{}
	for _, c := range list.Courses {
		out[c.ID] = c
	}
	return out
}

func TestOrgReview_KhoaToChucDiHaiCua(t *testing.T) {
	e := newCourseOrgEnv(t)
	ctx := context.Background()
	svc, notes := e.reviewSvc()
	c := e.readyCourse(&e.orgA, e.authorTeacher)
	personal := e.readyCourse(nil, e.authorTeacher)

	for _, id := range []uuid.UUID{c.ID, personal.ID} {
		if _, err := svc.SubmitForReview(ctx, id, e.authorTeacher.ID); err != nil {
			t.Fatalf("nộp duyệt: %v", err)
		}
	}
	// Cửa 1: khoá của tổ chức chưa qua tổ chức thì admin không thấy trong hàng chờ và không duyệt / từ chối được.
	queue := adminQueueIDs(t, svc)
	if _, ok := queue[c.ID]; ok {
		t.Fatal("khoá của tổ chức chưa được tổ chức duyệt không được hiện trong hàng chờ admin")
	}
	if _, ok := queue[personal.ID]; !ok {
		t.Fatal("khoá cá nhân vẫn lên hàng chờ admin ngay như cũ")
	}
	if _, err := svc.Approve(ctx, c.ID, e.outsider.ID); !errors.Is(err, repository.ErrCourseOrgApprovalRequired) {
		t.Fatalf("admin duyệt khoá chưa qua tổ chức: muốn ErrCourseOrgApprovalRequired, được %v", err)
	}
	if _, err := svc.Reject(ctx, c.ID, e.outsider.ID, "lý do"); !errors.Is(err, repository.ErrCourseOrgApprovalRequired) {
		t.Fatalf("admin từ chối khoá chưa qua tổ chức: muốn ErrCourseOrgApprovalRequired, được %v", err)
	}
	if got := e.reload(c); got.Status != model.CourseStatusPendingReview || got.OrgApprovedAt != nil {
		t.Fatalf("bị từ chối thì không đổi gì: %+v", got.Status)
	}

	// Cửa 2: giáo vụ duyệt nội bộ, khoá vẫn chờ duyệt và lên hàng chờ admin kèm tên tổ chức.
	res, err := svc.OrgApprove(ctx, e.orgA.ID, c.ID, e.academic.ID)
	if err != nil || res.Status != model.CourseStatusPendingReview {
		t.Fatalf("giáo vụ duyệt nội bộ: %+v %v", res, err)
	}
	got := e.reload(c)
	if got.OrgApprovedAt == nil || got.OrgApprovedBy == nil || *got.OrgApprovedBy != e.academic.ID {
		t.Fatalf("phải lưu org_approved_at / org_approved_by: %+v", got)
	}
	item, ok := adminQueueIDs(t, svc)[c.ID]
	if !ok || item.OrganizationName == nil || *item.OrganizationName != e.orgA.Name {
		t.Fatalf("sau khi tổ chức duyệt khoá phải lên hàng chờ admin kèm tên tổ chức: %+v", item)
	}
	if len(notes.sent) == 0 || notes.sent[len(notes.sent)-1].UserIDs[0] != e.authorTeacher.ID {
		t.Fatal("phải báo giảng viên khi tổ chức duyệt")
	}
	// Đã duyệt nội bộ rồi: duyệt hay từ chối nội bộ lần nữa đều sai trạng thái.
	if _, err := svc.OrgApprove(ctx, e.orgA.ID, c.ID, e.owner.ID); !errors.Is(err, repository.ErrCourseInvalidReviewStatus) {
		t.Fatalf("duyệt nội bộ hai lần: %v", err)
	}
	if _, err := svc.OrgReject(ctx, e.orgA.ID, c.ID, e.owner.ID, "muộn rồi"); !errors.Is(err, repository.ErrCourseInvalidReviewStatus) {
		t.Fatalf("từ chối nội bộ sau khi đã duyệt: %v", err)
	}
	if _, err := svc.Approve(ctx, c.ID, e.outsider.ID); err != nil {
		t.Fatalf("admin duyệt khoá đã qua tổ chức: %v", err)
	}
	if got = e.reload(c); got.Status != model.CourseStatusPublished || got.OrgApprovedAt == nil {
		t.Fatalf("xuất bản và giữ dấu duyệt nội bộ: %+v", got.Status)
	}

	// Khoá cá nhân: admin duyệt thẳng như cũ.
	if _, err := svc.Approve(ctx, personal.ID, e.outsider.ID); err != nil {
		t.Fatalf("khoá cá nhân: admin duyệt thẳng: %v", err)
	}
	if got = e.reload(personal); got.Status != model.CourseStatusPublished || got.OrgApprovedAt != nil {
		t.Fatalf("khoá cá nhân không dùng cột duyệt nội bộ: %+v", got)
	}
}

func TestOrgReview_PhanQuyenDuyetNoiBo(t *testing.T) {
	e := newCourseOrgEnv(t)
	ctx := context.Background()
	svc, _ := e.reviewSvc()
	for name, tc := range map[string]struct {
		who  model.User
		want error
	}{
		"chủ tổ chức": {e.owner, nil}, "quản trị": {e.admin, nil}, "giáo vụ": {e.academic, nil},
		"kế toán": {e.accountant, ErrOrgApprovalForbidden}, "giảng viên (tác giả)": {e.authorTeacher, ErrOrgApprovalForbidden},
		"người ngoài": {e.outsider, ErrOrgApprovalForbidden}, "chủ tổ chức khác": {e.ownerB, ErrOrgApprovalForbidden},
		"vai đã bị gỡ": {e.revoked, ErrOrgApprovalForbidden},
	} {
		c := e.orgCourse(e.orgA, e.authorTeacher, model.CourseStatusPendingReview)
		if _, err := svc.OrgApprove(ctx, e.orgA.ID, c.ID, tc.who.ID); !errors.Is(err, tc.want) {
			t.Errorf("%s duyệt nội bộ: muốn %v, được %v", name, tc.want, err)
		}
		if (tc.want == nil) != (e.reload(c).OrgApprovedAt != nil) {
			t.Errorf("%s: dấu duyệt nội bộ sai", name)
		}
		c2 := e.orgCourse(e.orgA, e.authorTeacher, model.CourseStatusPendingReview)
		if _, err := svc.OrgReject(ctx, e.orgA.ID, c2.ID, tc.who.ID, "chưa đạt"); !errors.Is(err, tc.want) {
			t.Errorf("%s từ chối nội bộ: muốn %v, được %v", name, tc.want, err)
		}
		if (tc.want == nil) != (e.reload(c2).Status == model.CourseStatusRejected) {
			t.Errorf("%s: trạng thái sau từ chối nội bộ sai: %s", name, e.reload(c2).Status)
		}
	}
	// Admin hệ thống (không có org role) không duyệt thay tổ chức.
	c := e.orgCourse(e.orgA, e.authorTeacher, model.CourseStatusPendingReview)
	if _, err := svc.OrgApprove(ctx, e.orgA.ID, c.ID, e.outsider.ID); !errors.Is(err, ErrOrgApprovalForbidden) {
		t.Fatalf("người không có vai tổ chức: %v", err)
	}
	// Tổ chức hết hạn phí sàn: chỉ đọc.
	if _, err := svc.OrgApprove(lockedCtx(e.orgA), e.orgA.ID, c.ID, e.owner.ID); !errors.Is(err, ErrPartnerFeeExpiredManage) {
		t.Fatalf("tổ chức hết hạn phí sàn: %v", err)
	}
	// Không gắn authorizer thì không ai duyệt (fail-closed).
	bare := NewCourseReviewService(repository.NewCourseReviewRepository(e.db))
	if _, err := bare.OrgApprove(ctx, e.orgA.ID, c.ID, e.owner.ID); !errors.Is(err, ErrOrgApprovalForbidden) {
		t.Fatalf("không gắn authorizer: %v", err)
	}
}

func TestOrgReview_KhongDuyetKhoaCuaToChucKhac(t *testing.T) {
	e := newCourseOrgEnv(t)
	ctx := context.Background()
	svc, _ := e.reviewSvc()
	inA := e.orgCourse(e.orgA, e.authorTeacher, model.CourseStatusPendingReview)
	personal := e.orgCourse(e.orgA, e.authorTeacher, model.CourseStatusPendingReview)
	e.db.Model(&model.Course{}).Where("id = ?", personal.ID).Update("organization_id", nil)
	draft := e.orgCourse(e.orgA, e.authorTeacher, model.CourseStatusDraft)

	// Chủ tổ chức B có quyền ở B, nhưng khoá thuộc A: coi như không có, không đổi gì.
	if _, err := svc.OrgApprove(ctx, e.orgB.ID, inA.ID, e.ownerB.ID); !errors.Is(err, repository.ErrCourseReviewNotFound) {
		t.Fatalf("chủ B duyệt khoá của A qua URL tổ chức B: muốn không tìm thấy, được %v", err)
	}
	if _, err := svc.OrgReject(ctx, e.orgB.ID, inA.ID, e.ownerB.ID, "x"); !errors.Is(err, repository.ErrCourseReviewNotFound) {
		t.Fatalf("chủ B từ chối khoá của A: %v", err)
	}
	if got := e.reload(inA); got.OrgApprovedAt != nil || got.Status != model.CourseStatusPendingReview {
		t.Fatalf("khoá của A không được đổi: %+v", got.Status)
	}
	// Khoá cá nhân không bị tổ chức duyệt, kể cả chủ tổ chức của tác giả.
	if _, err := svc.OrgApprove(ctx, e.orgA.ID, personal.ID, e.owner.ID); !errors.Is(err, repository.ErrCourseReviewNotFound) {
		t.Fatalf("khoá cá nhân: %v", err)
	}
	// Khoá chưa nộp (draft) không duyệt nội bộ được.
	if _, err := svc.OrgApprove(ctx, e.orgA.ID, draft.ID, e.owner.ID); !errors.Is(err, repository.ErrCourseInvalidReviewStatus) {
		t.Fatalf("khoá nháp: %v", err)
	}
}

func TestOrgReview_TuChoiNoiBoVaNopLai(t *testing.T) {
	e := newCourseOrgEnv(t)
	ctx := context.Background()
	svc, notes := e.reviewSvc()
	c := e.readyCourse(&e.orgA, e.authorTeacher)

	if _, err := svc.SubmitForReview(ctx, c.ID, e.authorTeacher.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.OrgReject(ctx, e.orgA.ID, c.ID, e.academic.ID, "  "); !errors.Is(err, ErrReviewReasonRequired) {
		t.Fatalf("từ chối nội bộ phải có lý do: %v", err)
	}
	if _, err := svc.OrgReject(ctx, e.orgA.ID, c.ID, e.academic.ID, "Thiếu bài kiểm tra"); err != nil {
		t.Fatalf("từ chối nội bộ: %v", err)
	}
	got := e.reload(c)
	if got.Status != model.CourseStatusRejected || got.RejectionReason == nil || *got.RejectionReason != "Thiếu bài kiểm tra" || got.OrgApprovedAt != nil {
		t.Fatalf("bị tổ chức từ chối: %+v", got.Status)
	}
	if n := notes.sent[len(notes.sent)-1]; n.UserIDs[0] != e.authorTeacher.ID || n.Title != "Khoá học bị tổ chức từ chối" {
		t.Fatalf("phải báo giảng viên kèm lý do: %+v", n)
	}
	// Nộp lại: lại phải qua tổ chức trước; tổ chức duyệt, admin từ chối thì lần nộp sau lại bắt đầu từ tổ chức.
	for round := 0; round < 2; round++ {
		if _, err := svc.SubmitForReview(ctx, c.ID, e.authorTeacher.ID); err != nil {
			t.Fatalf("nộp lại: %v", err)
		}
		if e.reload(c).OrgApprovedAt != nil {
			t.Fatal("nộp lại phải xoá dấu duyệt nội bộ cũ")
		}
		if _, err := svc.OrgApprove(ctx, e.orgA.ID, c.ID, e.owner.ID); err != nil {
			t.Fatal(err)
		}
		if round == 0 {
			if _, err := svc.Reject(ctx, c.ID, e.outsider.ID, "Admin chưa đồng ý"); err != nil {
				t.Fatalf("admin từ chối sau khi tổ chức duyệt: %v", err)
			}
			if e.reload(c).OrgApprovedAt != nil {
				t.Fatal("admin từ chối thì lần nộp sau phải qua tổ chức lại")
			}
		}
	}
	// Rút yêu cầu duyệt sau khi tổ chức đã duyệt: về nháp, xoá dấu duyệt nội bộ.
	if _, err := svc.WithdrawReview(ctx, c.ID, e.authorTeacher.ID); err != nil {
		t.Fatal(err)
	}
	if got = e.reload(c); got.Status != model.CourseStatusDraft || got.OrgApprovedAt != nil {
		t.Fatalf("rút duyệt: %+v", got.Status)
	}
}

func TestOrgReview_LocHangChoNoiBoTheoToChuc(t *testing.T) {
	e := newCourseOrgEnv(t)
	ctx := context.Background()
	waiting := e.orgCourse(e.orgA, e.authorTeacher, model.CourseStatusPendingReview)
	approved := e.orgCourse(e.orgA, e.authorTeacher, model.CourseStatusPendingReview)
	e.db.Model(&model.Course{}).Where("id = ?", approved.ID).Update("org_approved_at", e.reload(approved).UpdatedAt)
	otherOrg := e.orgCourse(e.orgB, e.outsider, model.CourseStatusPendingReview)
	draft := e.orgCourse(e.orgA, e.authorTeacher, model.CourseStatusDraft)

	list := func(approval string) map[uuid.UUID]bool {
		got, err := e.svc().GetAllCourses(ctx, dto.CourseFilterParams{OrganizationID: &e.orgA.ID, OrgApproval: approval})
		if err != nil {
			t.Fatal(err)
		}
		ids := map[uuid.UUID]bool{}
		for _, c := range got.Courses {
			ids[c.ID] = true
		}
		return ids
	}
	if ids := list("pending"); len(ids) != 1 || !ids[waiting.ID] {
		t.Fatalf("chờ tổ chức duyệt: %v", ids)
	}
	if ids := list("approved"); len(ids) != 1 || !ids[approved.ID] {
		t.Fatalf("đã qua tổ chức, chờ admin: %v", ids)
	}
	if ids := list(""); len(ids) != 3 || ids[otherOrg.ID] || !ids[draft.ID] {
		t.Fatalf("không lọc: %v", ids)
	}
}

func TestOrgCourseDelete_PhanQuyenTheoVai(t *testing.T) {
	e := newCourseOrgEnv(t)
	ctx := context.Background()
	for name, tc := range map[string]struct {
		who   model.User
		isSys bool
		want  error
		org   bool // được cấp nhờ quyền tổ chức
	}{
		"chủ tổ chức": {e.owner, false, nil, true}, "quản trị": {e.admin, false, nil, true},
		"giáo vụ (không COURSES_DELETE_ORG)": {e.academic, false, ErrNotCourseOwner, false},
		"kế toán":                            {e.accountant, false, ErrNotCourseOwner, false}, "giảng viên khác": {e.orgTeacher, false, ErrNotCourseOwner, false},
		"người ngoài": {e.outsider, false, ErrNotCourseOwner, false}, "chủ tổ chức khác": {e.ownerB, false, ErrNotCourseOwner, false},
		"vai đã bị gỡ": {e.revoked, false, ErrNotCourseOwner, false},
		"tác giả":      {e.authorTeacher, false, nil, false}, "admin hệ thống": {e.outsider, true, nil, false},
	} {
		c := e.orgCourse(e.orgA, e.authorTeacher, model.CourseStatusDraft)
		byOrg, err := e.svc().DeleteCourseReportingOrg(ctx, c.ID, tc.who.ID, tc.isSys)
		if !errors.Is(err, tc.want) {
			t.Errorf("%s xoá: muốn %v, được %v", name, tc.want, err)
			continue
		}
		var n int64
		e.db.Model(&model.Course{}).Where("id = ?", c.ID).Count(&n)
		if (tc.want == nil) != (n == 0) {
			t.Errorf("%s: khoá phải bị xoá đúng khi được phép (còn %d)", name, n)
		}
		if tc.org != (byOrg != nil && *byOrg == e.orgA.ID) {
			t.Errorf("%s: DeleteCourseReportingOrg phải báo tổ chức khi xoá nhờ quyền tổ chức: %v", name, byOrg)
		}
	}
	// Khoá cá nhân của thành viên tổ chức: chủ tổ chức không xoá được.
	personal := e.course(e.authorTeacher)
	if err := e.svc().DeleteCourse(ctx, personal.ID, e.owner.ID, false); !errors.Is(err, ErrNotCourseOwner) {
		t.Fatalf("khoá cá nhân: %v", err)
	}
	// Chờ duyệt, còn học viên, tổ chức hết hạn phí sàn: vẫn chặn như luật xoá khoá, kể cả với chủ tổ chức.
	pending := e.orgCourse(e.orgA, e.authorTeacher, model.CourseStatusPendingReview)
	if err := e.svc().DeleteCourse(ctx, pending.ID, e.owner.ID, false); !errors.Is(err, ErrCourseLockedForReview) {
		t.Fatalf("khoá chờ duyệt: %v", err)
	}
	enrolled := e.orgCourse(e.orgA, e.authorTeacher, model.CourseStatusPublished)
	mustCreate(t, e.db, &model.Enrollment{UserID: e.outsider.ID, CourseID: enrolled.ID})
	if err := e.svc().DeleteCourse(ctx, enrolled.ID, e.owner.ID, false); !errors.Is(err, ErrCourseHasEnrollments) {
		t.Fatalf("khoá còn học viên: %v", err)
	}
	locked := e.orgCourse(e.orgA, e.authorTeacher, model.CourseStatusDraft)
	if err := e.svc().DeleteCourse(lockedCtx(e.orgA), locked.ID, e.owner.ID, false); !errors.Is(err, ErrPartnerFeeExpiredManage) {
		t.Fatalf("tổ chức hết hạn phí sàn: %v", err)
	}
}

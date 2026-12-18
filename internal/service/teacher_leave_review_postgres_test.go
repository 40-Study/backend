package service

// Postgres thật: duyệt/từ chối đơn xin nghỉ của giảng viên (teacher_leave_review_service.go). Ma trận quyền (chủ lớp, giảng viên
// chính, quản trị tổ chức, admin được; trợ giảng/học viên 403; người ngoài 404; không ai tự duyệt), máy trạng thái (chỉ đơn
// pending đổi được, duyệt và rút đồng thời chỉ một bên thắng), duyệt ghi substitute_teacher_id của buổi và người dạy thay dùng
// được quyền dạy thay sẵn có, kiểm người dạy thay (hợp lệ, không trùng giờ, không đè người dạy thay khác).

import (
	"context"
	"sync"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// leaveOrgAuthz: quản trị tổ chức giả — manager có quyền vai tổ chức trong orgID, không ai là admin hệ thống.
type leaveOrgAuthz struct{ manager, orgID uuid.UUID }

func (a leaveOrgAuthz) IsSystemAdmin(context.Context, uuid.UUID) (bool, error) { return false, nil }
func (a leaveOrgAuthz) HasAnyOrgRolePermission(_ context.Context, userID, orgID uuid.UUID, _ ...string) (bool, error) {
	return userID == a.manager && orgID == a.orgID, nil
}

// listBy: List với bộ lọc lớp + trạng thái (dáng cũ của List), cho các test viết trước khi có TeacherLeaveReviewQuery.
func (s *TeacherLeaveReviewService) listBy(ctx context.Context, actorID uuid.UUID, isAdmin bool, classID *uuid.UUID, status string, page, pageSize int) (*dto.TeacherLeaveRequestListDTO, error) {
	return s.List(ctx, actorID, isAdmin, dto.TeacherLeaveReviewQuery{ClassID: classID, Status: status, Page: page, PageSize: pageSize})
}

type leaveNotifierSpy struct {
	mu   sync.Mutex
	sent []dto.CreateNotificationDTO
}

func (s *leaveNotifierSpy) SendNotification(req dto.CreateNotificationDTO) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = append(s.sent, req)
	return nil
}

type leaveReviewEnv struct {
	*teacherScheduleEnv
	leave    *TeacherLeaveRequestService
	review   *TeacherLeaveReviewService
	notifier *leaveNotifierSpy
}

// grantLeaveTeachers cấp system role TEACHER active thật: transaction duyệt kiểm lại người dạy thay bằng SQL trên
// user_system_roles (SubstituteEligibleForShare), không qua leaveTeacherSet giả.
func grantLeaveTeachers(t *testing.T, db *gorm.DB, users ...model.User) {
	t.Helper()
	role := model.SystemRole{Name: "TEACHER", Status: "active"}
	if err := db.Where("name = ?", "TEACHER").FirstOrCreate(&role).Error; err != nil {
		t.Fatalf("system role TEACHER: %v", err)
	}
	for _, u := range users {
		mustCreate(t, db, &model.UserSystemRole{UserID: u.ID, SystemRoleID: role.ID, Status: model.UserSystemRoleStatusActive})
	}
}

func newLeaveReviewEnv(t *testing.T, authz ClassAuthorizer) *leaveReviewEnv {
	e := &leaveReviewEnv{teacherScheduleEnv: newTeacherScheduleEnv(t), notifier: &leaveNotifierSpy{}}
	e.leave = newLeaveService(e.teacherScheduleEnv)
	// stranger có trong tập giả nhưng KHÔNG có vai TEACHER thật: dùng để chứng minh transaction kiểm lại người dạy thay.
	teachers := leaveTeacherSet{e.coTeacher.ID: true, e.assistant.ID: true, e.substitute.ID: true, e.newTeacher.ID: true, e.stranger.ID: true}
	grantLeaveTeachers(t, e.f.db, e.coTeacher, e.assistant, e.substitute, e.newTeacher)
	e.review = NewTeacherLeaveReviewService(repository.NewTeacherLeaveRequestRepository(e.f.db), repository.NewClassRepository(e.f.db),
		repository.NewCourseRepository(e.f.db), teachers, authz, e.notifier).WithSessionCanceller(e.svc.WithSessionNotifier(e.notifier))
	return e
}

// request: actor xin nghỉ buổi sess, đề xuất sub (nil = không đề xuất).
func (e *leaveReviewEnv) request(t *testing.T, actor model.User, sess model.ClassSession, sub *model.User) *dto.TeacherLeaveRequestDTO {
	t.Helper()
	req := dto.CreateTeacherLeaveRequestDTO{SessionID: sess.ID.String(), Reason: "Bận việc gia đình"}
	if sub != nil {
		s := sub.ID.String()
		req.SubstituteTeacherID = &s
	}
	out, err := e.leave.Create(context.Background(), actor.ID, req)
	if err != nil {
		t.Fatalf("gửi đơn xin nghỉ: %v", err)
	}
	return out
}

func (e *leaveReviewEnv) sessionSubstitute(t *testing.T, id uuid.UUID) *uuid.UUID {
	t.Helper()
	var s model.ClassSession
	if err := e.f.db.Unscoped().First(&s, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	return s.SubstituteTeacherID
}

func (e *leaveReviewEnv) sessionStatus(t *testing.T, id uuid.UUID) model.ClassSessionStatus {
	t.Helper()
	var s model.ClassSession
	if err := e.f.db.Unscoped().First(&s, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	return s.Status
}

func (e *leaveReviewEnv) leaveRow(t *testing.T, id uuid.UUID) model.TeacherLeaveRequest {
	t.Helper()
	var r model.TeacherLeaveRequest
	if err := e.f.db.First(&r, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	return r
}

func TestTeacherLeaveReview_MaTranQuyenXemVaDuyet(t *testing.T) {
	e := newLeaveReviewEnv(t, nil)
	ctx := context.Background()
	created := e.request(t, e.assistant, e.session(t, ictDateOffset(2), "08:00", "09:00", nil), nil)

	cases := []struct {
		name     string
		actor    model.User
		isAdmin  bool
		status   int
		code     string
		inListOf bool
	}{
		{"người tạo lớp", e.creator, false, 0, "", true},
		{"giảng viên chủ khoá", e.owner, false, 0, "", true},
		{"giảng viên chính", e.coTeacher, false, 0, "", true},
		{"admin hệ thống", e.admin, true, 0, "", true},
		{"người xin nghỉ tự xem ở luồng duyệt", e.assistant, false, 403, ErrTeacherLeaveSelfReviewCode, false},
		{"học viên của lớp", e.student, false, 403, ErrTeacherLeaveForbiddenCode, false},
		{"giảng viên ngoài lớp", e.stranger, false, 404, "ERR_NOT_FOUND", false},
		{"người dạy thay không liên quan", e.substitute, false, 404, "ERR_NOT_FOUND", false},
	}
	for _, c := range cases {
		got, err := e.review.Get(ctx, c.actor.ID, c.isAdmin, created.ID)
		if c.status == 0 {
			if err != nil || got.ID != created.ID || got.TeacherName == "" {
				t.Errorf("%s xem đơn: %+v err=%v", c.name, got, err)
			}
		} else {
			wantLeaveErr(t, c.name+" xem đơn", err, c.status, c.code)
		}
		list, err := e.review.listBy(ctx, c.actor.ID, c.isAdmin, nil, "pending", 1, 20)
		if err != nil {
			t.Errorf("%s danh sách: %v", c.name, err)
			continue
		}
		found := false
		for _, it := range list.Items {
			found = found || it.ID == created.ID
		}
		if found != c.inListOf {
			t.Errorf("%s: đơn có trong danh sách = %v, muốn %v", c.name, found, c.inListOf)
		}
	}

	// Lọc theo lớp: người không duyệt được lớp nhận 404, không đoán được lớp tồn tại.
	_, err := e.review.listBy(ctx, e.stranger.ID, false, &e.class.ID, "", 1, 20)
	wantLeaveErr(t, "người ngoài lọc theo lớp", err, 404, "ERR_NOT_FOUND")
	_, err = e.review.listBy(ctx, e.assistant.ID, false, &e.class.ID, "", 1, 20)
	wantLeaveErr(t, "trợ giảng lọc theo lớp", err, 404, "ERR_NOT_FOUND")
	if l, err := e.review.listBy(ctx, e.coTeacher.ID, false, &e.class.ID, "", 1, 20); err != nil || l.Total != 1 {
		t.Fatalf("giảng viên chính lọc theo lớp: %+v err=%v", l, err)
	}
	wantLeaveErr(t, "lọc trạng thái lạ", func() error { _, err := e.review.listBy(ctx, e.coTeacher.ID, false, nil, "bogus", 1, 20); return err }(), 400, ErrTeacherLeaveInvalidStatus)
	// Đơn không tồn tại.
	_, err = e.review.Approve(ctx, e.coTeacher.ID, false, uuid.New(), dto.ReviewTeacherLeaveRequestDTO{})
	wantLeaveErr(t, "duyệt đơn không tồn tại", err, 404, "ERR_NOT_FOUND")

	// Người không có quyền không đổi được đơn.
	_, err = e.review.Approve(ctx, e.student.ID, false, created.ID, dto.ReviewTeacherLeaveRequestDTO{})
	wantLeaveErr(t, "học viên duyệt", err, 403, ErrTeacherLeaveForbiddenCode)
	_, err = e.review.Reject(ctx, e.stranger.ID, false, created.ID, "không")
	wantLeaveErr(t, "người ngoài từ chối", err, 404, "ERR_NOT_FOUND")
	if r := e.leaveRow(t, created.ID); r.Status != model.TeacherLeavePending {
		t.Fatalf("đơn bị đổi sang %s bởi người không có quyền", r.Status)
	}
}

func TestTeacherLeaveReview_TroGiangKhongDuyetDonCuaGiangVienChinh(t *testing.T) {
	e := newLeaveReviewEnv(t, nil)
	created := e.request(t, e.coTeacher, e.session(t, ictDateOffset(2), "08:00", "09:00", nil), nil)
	_, err := e.review.Approve(context.Background(), e.assistant.ID, false, created.ID, dto.ReviewTeacherLeaveRequestDTO{})
	wantLeaveErr(t, "trợ giảng duyệt đơn của giảng viên chính", err, 403, ErrTeacherLeaveForbiddenCode)
	if out, err := e.review.Approve(context.Background(), e.creator.ID, false, created.ID, dto.ReviewTeacherLeaveRequestDTO{}); err != nil || out.Status != "approved" {
		t.Fatalf("người tạo lớp duyệt: %+v err=%v", out, err)
	}
}

func TestTeacherLeaveReview_KhongTuDuyetDonCuaMinhKeCaAdmin(t *testing.T) {
	e := newLeaveReviewEnv(t, nil)
	ctx := context.Background()
	created := e.request(t, e.coTeacher, e.session(t, ictDateOffset(2), "08:00", "09:00", nil), nil)
	_, err := e.review.Approve(ctx, e.coTeacher.ID, true, created.ID, dto.ReviewTeacherLeaveRequestDTO{})
	wantLeaveErr(t, "tự duyệt dù là admin", err, 403, ErrTeacherLeaveSelfReviewCode)
	_, err = e.review.Reject(ctx, e.coTeacher.ID, true, created.ID, "tự từ chối")
	wantLeaveErr(t, "tự từ chối", err, 403, ErrTeacherLeaveSelfReviewCode)
	if l, _ := e.review.listBy(ctx, e.coTeacher.ID, true, nil, "", 1, 20); l.Total != 0 {
		t.Fatalf("danh sách duyệt của admin có %d đơn của chính mình", l.Total)
	}
	if r := e.leaveRow(t, created.ID); r.Status != model.TeacherLeavePending {
		t.Fatalf("đơn bị đổi sang %s", r.Status)
	}
}

func TestTeacherLeaveReview_DuyetGanNguoiDayThayChoBuoiVaThongBao(t *testing.T) {
	e := newLeaveReviewEnv(t, nil)
	ctx := context.Background()
	sess := e.session(t, ictDateOffset(2), "08:00", "09:00", nil)
	created := e.request(t, e.assistant, sess, &e.substitute)

	out, err := e.review.Approve(ctx, e.coTeacher.ID, false, created.ID, dto.ReviewTeacherLeaveRequestDTO{Note: "  Đã sắp xếp  "})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != "approved" || out.ReviewedBy == nil || *out.ReviewedBy != e.coTeacher.ID || out.ReviewedAt == nil ||
		out.ReviewNote == nil || *out.ReviewNote != "Đã sắp xếp" || out.SubstituteTeacherID == nil || *out.SubstituteTeacherID != e.substitute.ID {
		t.Fatalf("đơn sau duyệt = %+v", out)
	}
	if sub := e.sessionSubstitute(t, sess.ID); sub == nil || *sub != e.substitute.ID {
		t.Fatalf("substitute_teacher_id của buổi = %v, muốn %s", sub, e.substitute.ID)
	}

	// Người dạy thay dùng được đúng các quyền dạy thay sẵn có (cùng nguồn class_sessions.substitute_teacher_id).
	classRepo := repository.NewClassRepository(e.f.db)
	subs, err := classRepo.ListSubstituteSessionsInClass(ctx, e.class.ID, e.substitute.ID, ictDateOffset(0), ictDateOffset(4))
	if err != nil || len(subs) != 1 || subs[0].ID != sess.ID {
		t.Fatalf("buổi dạy thay của người dạy thay: %+v err=%v", subs, err)
	}
	start, _ := subs[0].StartTime.On(subs[0].Date, sessionDayZone)
	if !isActiveSubstitute(&subs[0], e.substitute.ID, start) {
		t.Fatal("người dạy thay không có quyền dạy thay đúng giờ buổi học")
	}

	// Thông báo: người xin nghỉ nhận kết quả, người dạy thay nhận việc được giao.
	byType := map[string]dto.CreateNotificationDTO{}
	for _, n := range e.notifier.sent {
		byType[n.NotificationType] = n
	}
	if n, ok := byType[model.NotificationTypeTeacherLeaveApproved]; !ok || len(n.UserIDs) != 1 || n.UserIDs[0] != e.assistant.ID || n.ReferenceID == nil || *n.ReferenceID != created.ID {
		t.Errorf("thông báo duyệt = %+v (có=%v)", n, ok)
	}
	if n, ok := byType[model.NotificationTypeSubstituteAssigned]; !ok || len(n.UserIDs) != 1 || n.UserIDs[0] != e.substitute.ID {
		t.Errorf("thông báo dạy thay = %+v (có=%v)", n, ok)
	}
	// Thêm một thông báo "đổi người dạy" cho học viên của lớp (fixture có sẵn một học viên; chưa có phụ huynh liên kết).
	if len(e.notifier.sent) != 3 || byType[model.NotificationTypeSessionSubstituteChanged].UserIDs[0] != e.student.ID {
		t.Errorf("gửi %d thông báo, muốn 3 (kết quả, giao dạy thay, báo học viên)", len(e.notifier.sent))
	}

	// Đơn đã duyệt: duyệt lại / từ chối / rút đều 409, buổi giữ nguyên người dạy thay.
	_, err = e.review.Approve(ctx, e.creator.ID, false, created.ID, dto.ReviewTeacherLeaveRequestDTO{SubstituteTeacherID: strPtr(e.newTeacher.ID.String())})
	wantLeaveErr(t, "duyệt lại", err, 409, ErrTeacherLeaveNotPendingCode)
	_, err = e.review.Reject(ctx, e.creator.ID, false, created.ID, "đổi ý")
	wantLeaveErr(t, "từ chối đơn đã duyệt", err, 409, ErrTeacherLeaveNotPendingCode)
	_, err = e.leave.Cancel(ctx, e.assistant.ID, created.ID)
	wantLeaveErr(t, "rút đơn đã duyệt", err, 409, ErrTeacherLeaveNotPendingCode)
	if sub := e.sessionSubstitute(t, sess.ID); sub == nil || *sub != e.substitute.ID {
		t.Fatalf("buổi bị đổi người dạy thay sau thao tác bị từ chối: %v", sub)
	}
}

func TestTeacherLeaveReview_NguoiDuyetDoiNguoiDayThay(t *testing.T) {
	e := newLeaveReviewEnv(t, nil)
	sess := e.session(t, ictDateOffset(2), "08:00", "09:00", nil)
	created := e.request(t, e.assistant, sess, &e.substitute)
	out, err := e.review.Approve(context.Background(), e.owner.ID, false, created.ID,
		dto.ReviewTeacherLeaveRequestDTO{SubstituteTeacherID: strPtr(e.newTeacher.ID.String())})
	if err != nil {
		t.Fatal(err)
	}
	if out.SubstituteTeacherID == nil || *out.SubstituteTeacherID != e.newTeacher.ID {
		t.Fatalf("người dạy thay của đơn = %v, muốn người duyệt chọn", out.SubstituteTeacherID)
	}
	if sub := e.sessionSubstitute(t, sess.ID); sub == nil || *sub != e.newTeacher.ID {
		t.Fatalf("người dạy thay của buổi = %v", sub)
	}
}

func TestTeacherLeaveReview_DuyetKhongCoNguoiDayThayThiBuoiGiuNguyen(t *testing.T) {
	e := newLeaveReviewEnv(t, nil)
	sess := e.session(t, ictDateOffset(2), "08:00", "09:00", nil)
	created := e.request(t, e.assistant, sess, nil)
	out, err := e.review.Approve(context.Background(), e.coTeacher.ID, false, created.ID, dto.ReviewTeacherLeaveRequestDTO{})
	if err != nil || out.Status != "approved" || out.SubstituteTeacherID != nil {
		t.Fatalf("duyệt không người dạy thay: %+v err=%v", out, err)
	}
	if sub := e.sessionSubstitute(t, sess.ID); sub != nil {
		t.Fatalf("buổi có người dạy thay %v, muốn NULL", sub)
	}
	for _, n := range e.notifier.sent {
		if n.NotificationType == model.NotificationTypeSubstituteAssigned {
			t.Fatal("gửi thông báo dạy thay khi không có người dạy thay")
		}
	}
}

func TestTeacherLeaveReview_NguoiDayThayKhongHopLeThiKhongDoiGi(t *testing.T) {
	e := newLeaveReviewEnv(t, nil)
	ctx := context.Background()
	sess := e.session(t, ictDateOffset(2), "08:00", "09:00", nil)
	created := e.request(t, e.assistant, sess, nil)
	approve := func(sub string) error {
		_, err := e.review.Approve(ctx, e.coTeacher.ID, false, created.ID, dto.ReviewTeacherLeaveRequestDTO{SubstituteTeacherID: &sub})
		return err
	}
	wantLeaveErr(t, "người dạy thay là người xin nghỉ", approve(e.assistant.ID.String()), 400, ErrTeacherLeaveSubstituteCode)
	wantLeaveErr(t, "người dạy thay không phải giảng viên", approve(e.student.ID.String()), 400, ErrTeacherLeaveSubstituteCode)
	wantLeaveErr(t, "người dạy thay không tồn tại", approve(uuid.NewString()), 400, ErrTeacherLeaveSubstituteCode)
	wantLeaveErr(t, "id người dạy thay hỏng", approve("abc"), 400, "ERR_INVALID_ID")
	if r := e.leaveRow(t, created.ID); r.Status != model.TeacherLeavePending || r.SubstituteTeacherID != nil {
		t.Fatalf("đơn bị đổi: %+v", r)
	}
	if sub := e.sessionSubstitute(t, sess.ID); sub != nil {
		t.Fatalf("buổi bị gán người dạy thay %v", sub)
	}
}

func TestTeacherLeaveReview_NguoiDayThayTrungGioBiTuChoi(t *testing.T) {
	e := newLeaveReviewEnv(t, nil)
	ctx := context.Background()
	day := ictDateOffset(2)
	sess := e.session(t, day, "08:00", "09:00", nil)
	created := e.request(t, e.assistant, sess, nil)

	// newTeacher dạy lớp khác cùng ngày 08:30-09:30: trùng giờ.
	other := model.Class{Name: "QA leave other", Status: "active", CreatedBy: &e.newTeacher.ID}
	mustCreate(t, e.f.db, &other)
	mustCreate(t, e.f.db, &model.TeacherClass{TeacherID: e.newTeacher.ID, ClassID: other.ID, Role: "primary"})
	busy := model.ClassSession{ClassID: other.ID, SessionNumber: 1, Date: day, StartTime: "08:30", EndTime: "09:30", Status: model.SessionScheduled}
	mustCreate(t, e.f.db, &busy)
	// substitute đã được giao dạy thay một buổi khác cùng giờ.
	mustCreate(t, e.f.db, &model.ClassSession{ClassID: other.ID, SessionNumber: 2, Date: day, StartTime: "07:30", EndTime: "08:15",
		Status: model.SessionScheduled, SubstituteTeacherID: &e.substitute.ID})

	for _, who := range []model.User{e.newTeacher, e.substitute} {
		_, err := e.review.Approve(ctx, e.coTeacher.ID, false, created.ID, dto.ReviewTeacherLeaveRequestDTO{SubstituteTeacherID: strPtr(who.ID.String())})
		wantLeaveErr(t, "người dạy thay trùng giờ "+who.UserName, err, 409, ErrTeacherLeaveSubstituteBusyCode)
	}
	if sub := e.sessionSubstitute(t, sess.ID); sub != nil {
		t.Fatalf("buổi bị gán người dạy thay %v dù trùng giờ", sub)
	}

	// Buổi trùng giờ đã huỷ thì không còn bận; trợ giảng của chính lớp (buổi đang duyệt bị loại khỏi phép kiểm) cũng không bận.
	e.f.db.Model(&model.ClassSession{}).Where("id = ?", busy.ID).Update("status", model.SessionCancelled)
	if _, err := e.review.Approve(ctx, e.coTeacher.ID, false, created.ID, dto.ReviewTeacherLeaveRequestDTO{SubstituteTeacherID: strPtr(e.newTeacher.ID.String())}); err != nil {
		t.Fatalf("duyệt sau khi buổi trùng đã huỷ: %v", err)
	}
	sess2 := e.session(t, ictDateOffset(3), "08:00", "09:00", nil)
	created2 := e.request(t, e.coTeacher, sess2, nil)
	if _, err := e.review.Approve(ctx, e.creator.ID, false, created2.ID, dto.ReviewTeacherLeaveRequestDTO{SubstituteTeacherID: strPtr(e.assistant.ID.String())}); err != nil {
		t.Fatalf("trợ giảng của lớp dạy thay giảng viên chính: %v", err)
	}
}

func TestTeacherLeaveReview_BuoiDaCoNguoiKhacDayThayThiKhongDe(t *testing.T) {
	e := newLeaveReviewEnv(t, nil)
	ctx := context.Background()
	sess := e.session(t, ictDateOffset(2), "08:00", "09:00", &e.newTeacher)
	created := e.request(t, e.assistant, sess, nil)
	_, err := e.review.Approve(ctx, e.coTeacher.ID, false, created.ID, dto.ReviewTeacherLeaveRequestDTO{SubstituteTeacherID: strPtr(e.substitute.ID.String())})
	wantLeaveErr(t, "đè người dạy thay khác", err, 409, ErrTeacherLeaveSessionHasSubstitute)
	if sub := e.sessionSubstitute(t, sess.ID); sub == nil || *sub != e.newTeacher.ID {
		t.Fatalf("người dạy thay của buổi bị đổi thành %v", sub)
	}
	if r := e.leaveRow(t, created.ID); r.Status != model.TeacherLeavePending {
		t.Fatalf("đơn bị đổi sang %s", r.Status)
	}
}

func TestTeacherLeaveReview_NguoiDayThayXinNghiKhongAiThayThiHuyBuoi(t *testing.T) {
	e := newLeaveReviewEnv(t, nil)
	sess := e.session(t, ictDateOffset(2), "08:00", "09:00", &e.substitute)
	created := e.request(t, e.substitute, sess, nil)
	out, err := e.review.Approve(context.Background(), e.coTeacher.ID, false, created.ID, dto.ReviewTeacherLeaveRequestDTO{})
	if err != nil || out.SessionOutcome != dto.LeaveOutcomeSessionCancelled {
		t.Fatalf("người dạy thay xin nghỉ, không ai thay: %+v err=%v", out, err)
	}
	// Không còn ai dạy buổi (giảng viên chính đã được thay bằng người này): buổi bị huỷ thay vì quay về giảng viên chính.
	if st := e.sessionStatus(t, sess.ID); st != model.SessionCancelled {
		t.Fatalf("buổi không ai dạy có status %q, muốn cancelled", st)
	}

	// Người dạy thay xin nghỉ và người duyệt chọn người khác: buổi chuyển sang người mới.
	sess2 := e.session(t, ictDateOffset(3), "08:00", "09:00", &e.substitute)
	created2 := e.request(t, e.substitute, sess2, nil)
	if _, err := e.review.Approve(context.Background(), e.coTeacher.ID, false, created2.ID,
		dto.ReviewTeacherLeaveRequestDTO{SubstituteTeacherID: strPtr(e.newTeacher.ID.String())}); err != nil {
		t.Fatal(err)
	}
	if sub := e.sessionSubstitute(t, sess2.ID); sub == nil || *sub != e.newTeacher.ID {
		t.Fatalf("buổi 2 giao cho %v, muốn người mới", sub)
	}
}

func TestTeacherLeaveReview_TuChoiCanLyDoVaKhongDoiBuoi(t *testing.T) {
	e := newLeaveReviewEnv(t, nil)
	ctx := context.Background()
	sess := e.session(t, ictDateOffset(2), "08:00", "09:00", nil)
	created := e.request(t, e.assistant, sess, &e.substitute)
	_, err := e.review.Reject(ctx, e.coTeacher.ID, false, created.ID, "   ")
	wantLeaveErr(t, "từ chối không lý do", err, 400, "ERR_VALIDATION")

	out, err := e.review.Reject(ctx, e.coTeacher.ID, false, created.ID, "Không đủ người dạy")
	if err != nil || out.Status != "rejected" || out.ReviewNote == nil || *out.ReviewNote != "Không đủ người dạy" ||
		out.SubstituteTeacherID == nil || *out.SubstituteTeacherID != e.substitute.ID {
		t.Fatalf("từ chối: %+v err=%v", out, err)
	}
	if sub := e.sessionSubstitute(t, sess.ID); sub != nil {
		t.Fatalf("từ chối mà buổi bị gán %v", sub)
	}
	if len(e.notifier.sent) != 1 || e.notifier.sent[0].NotificationType != model.NotificationTypeTeacherLeaveRejected || e.notifier.sent[0].UserIDs[0] != e.assistant.ID {
		t.Fatalf("thông báo từ chối = %+v", e.notifier.sent)
	}
	_, err = e.review.Approve(ctx, e.coTeacher.ID, false, created.ID, dto.ReviewTeacherLeaveRequestDTO{})
	wantLeaveErr(t, "duyệt đơn đã từ chối", err, 409, ErrTeacherLeaveNotPendingCode)
	// Đơn đã từ chối không chặn đơn mới cho cùng buổi.
	e.request(t, e.assistant, sess, nil)
}

func TestTeacherLeaveReview_DonDaRutKhongDuyetDuoc(t *testing.T) {
	e := newLeaveReviewEnv(t, nil)
	ctx := context.Background()
	created := e.request(t, e.assistant, e.session(t, ictDateOffset(2), "08:00", "09:00", nil), &e.substitute)
	if _, err := e.leave.Cancel(ctx, e.assistant.ID, created.ID); err != nil {
		t.Fatal(err)
	}
	_, err := e.review.Approve(ctx, e.coTeacher.ID, false, created.ID, dto.ReviewTeacherLeaveRequestDTO{})
	wantLeaveErr(t, "duyệt đơn đã rút", err, 409, ErrTeacherLeaveNotPendingCode)
	_, err = e.review.Reject(ctx, e.coTeacher.ID, false, created.ID, "x")
	wantLeaveErr(t, "từ chối đơn đã rút", err, 409, ErrTeacherLeaveNotPendingCode)
}

func TestTeacherLeaveReview_BuoiHuyKetThucHoacLopLuuTruThiChiTuChoiDuoc(t *testing.T) {
	e := newLeaveReviewEnv(t, nil)
	ctx := context.Background()

	cancelled := e.session(t, ictDateOffset(2), "08:00", "09:00", nil)
	r1 := e.request(t, e.assistant, cancelled, &e.substitute)
	e.f.db.Model(&model.ClassSession{}).Where("id = ?", cancelled.ID).Update("status", model.SessionCancelled)
	_, err := e.review.Approve(ctx, e.coTeacher.ID, false, r1.ID, dto.ReviewTeacherLeaveRequestDTO{})
	wantLeaveErr(t, "duyệt buổi đã huỷ", err, 409, ErrSessionCancelledCode)
	if sub := e.sessionSubstitute(t, cancelled.ID); sub != nil {
		t.Fatalf("buổi đã huỷ bị gán %v", sub)
	}
	if _, err := e.review.Reject(ctx, e.coTeacher.ID, false, r1.ID, "Buổi đã huỷ"); err != nil {
		t.Fatalf("từ chối đơn của buổi đã huỷ: %v", err)
	}

	ended := e.session(t, ictDateOffset(3), "08:00", "09:00", nil)
	r2 := e.request(t, e.assistant, ended, nil)
	e.f.db.Model(&model.ClassSession{}).Where("id = ?", ended.ID).Update("date", ictDateOffset(-1))
	_, err = e.review.Approve(ctx, e.coTeacher.ID, false, r2.ID, dto.ReviewTeacherLeaveRequestDTO{})
	wantLeaveErr(t, "duyệt buổi đã kết thúc", err, 409, ErrTeacherLeaveSessionEndedCode)
	if r := e.leaveRow(t, r2.ID); r.Status != model.TeacherLeavePending {
		t.Fatalf("đơn buổi đã kết thúc bị đổi sang %s", r.Status)
	}

	open := e.session(t, ictDateOffset(4), "08:00", "09:00", nil)
	r3 := e.request(t, e.assistant, open, nil)
	e.f.db.Model(&model.Class{}).Where("id = ?", e.class.ID).Update("status", "archived")
	_, err = e.review.Approve(ctx, e.coTeacher.ID, false, r3.ID, dto.ReviewTeacherLeaveRequestDTO{})
	wantLeaveErr(t, "duyệt khi lớp đã lưu trữ", err, 409, "ERR_CLASS_ARCHIVED")
	if _, err := e.review.Reject(ctx, e.coTeacher.ID, false, r3.ID, "Lớp đã đóng"); err != nil {
		t.Fatalf("từ chối khi lớp đã lưu trữ: %v", err)
	}
}

// Duyệt nhiều lần và giảng viên rút đơn cùng lúc: đúng một thao tác thắng, và trạng thái buổi khớp với bên thắng.
func TestTeacherLeaveReview_DuyetVaRutDongThoiChiMotBenThang(t *testing.T) {
	e := newLeaveReviewEnv(t, nil)
	sess := e.session(t, ictDateOffset(2), "08:00", "09:00", nil)
	created := e.request(t, e.assistant, sess, &e.substitute)

	var wg sync.WaitGroup
	type result struct {
		op  string
		err error
	}
	results := make(chan result, 5)
	for _, approver := range []model.User{e.coTeacher, e.creator, e.owner, e.coTeacher} {
		wg.Add(1)
		go func(u model.User) {
			defer wg.Done()
			_, err := e.review.Approve(context.Background(), u.ID, false, created.ID, dto.ReviewTeacherLeaveRequestDTO{})
			results <- result{"approve", err}
		}(approver)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, err := e.leave.Cancel(context.Background(), e.assistant.ID, created.ID)
		results <- result{"cancel", err}
	}()
	wg.Wait()
	close(results)

	winners := map[string]int{}
	for r := range results {
		if r.err == nil {
			winners[r.op]++
			continue
		}
		wantLeaveErr(t, r.op+" thua", r.err, 409, ErrTeacherLeaveNotPendingCode)
	}
	if winners["approve"]+winners["cancel"] != 1 {
		t.Fatalf("số thao tác thắng = %v, muốn đúng 1", winners)
	}
	row := e.leaveRow(t, created.ID)
	sub := e.sessionSubstitute(t, sess.ID)
	if winners["approve"] == 1 {
		if row.Status != model.TeacherLeaveApproved || sub == nil || *sub != e.substitute.ID {
			t.Fatalf("duyệt thắng nhưng đơn=%s, buổi giao cho %v", row.Status, sub)
		}
	} else if row.Status != model.TeacherLeaveCancelled || sub != nil {
		t.Fatalf("rút thắng nhưng đơn=%s, buổi giao cho %v", row.Status, sub)
	}
}

func TestTeacherLeaveReview_QuanTriToChucDuyetLopCuaToChuc(t *testing.T) {
	base := newTeacherScheduleEnv(t)
	org := model.Organization{Name: "QA leave org " + uuid.NewString()[:8]}
	mustCreate(t, base.f.db, &org)
	base.f.db.Model(&model.Class{}).Where("id = ?", base.class.ID).Update("organization_id", org.ID)
	manager := base.f.user("org-manager")
	// Danh sách không lọc lớp đi qua ActiveOrgIDsOfUser, nên quản trị phải giữ một vai active trong tổ chức.
	managerRole := model.Role{Name: "QA_LEAVE_MANAGER", OrganizationID: &org.ID}
	mustCreate(t, base.f.db, &managerRole)
	mustCreate(t, base.f.db, &model.UserOrganizationRole{UserID: manager.ID, RoleID: managerRole.ID, OrganizationID: org.ID, Status: model.UserOrgRoleStatusActive})
	otherOrg := model.Organization{Name: "QA leave org2 " + uuid.NewString()[:8]}
	mustCreate(t, base.f.db, &otherOrg)

	e := &leaveReviewEnv{teacherScheduleEnv: base, notifier: &leaveNotifierSpy{}}
	e.leave = newLeaveService(base)
	teachers := leaveTeacherSet{e.coTeacher.ID: true, e.assistant.ID: true, e.substitute.ID: true, e.newTeacher.ID: true}
	grantLeaveTeachers(t, e.f.db, e.coTeacher, e.assistant, e.substitute, e.newTeacher)
	mk := func(authz ClassAuthorizer) *TeacherLeaveReviewService {
		return NewTeacherLeaveReviewService(repository.NewTeacherLeaveRequestRepository(e.f.db), repository.NewClassRepository(e.f.db),
			repository.NewCourseRepository(e.f.db), teachers, authz, e.notifier)
	}
	e.review = mk(leaveOrgAuthz{manager: manager.ID, orgID: org.ID})
	ctx := context.Background()
	sess := e.session(t, ictDateOffset(2), "08:00", "09:00", nil)
	created := e.request(t, e.assistant, sess, nil)

	// Quản trị tổ chức khác: 404.
	_, err := mk(leaveOrgAuthz{manager: manager.ID, orgID: otherOrg.ID}).Get(ctx, manager.ID, false, created.ID)
	wantLeaveErr(t, "quản trị tổ chức khác xem đơn", err, 404, "ERR_NOT_FOUND")

	if l, err := e.review.listBy(ctx, manager.ID, false, nil, "pending", 1, 20); err != nil || l.Total != 1 || l.Items[0].ID != created.ID {
		t.Fatalf("danh sách của quản trị tổ chức: %+v err=%v", l, err)
	}
	// Người dạy thay không thuộc tổ chức: 400.
	_, err = e.review.Approve(ctx, manager.ID, false, created.ID, dto.ReviewTeacherLeaveRequestDTO{SubstituteTeacherID: strPtr(e.substitute.ID.String())})
	wantLeaveErr(t, "người dạy thay ngoài tổ chức", err, 400, ErrTeacherLeaveSubstituteCode)

	role := model.Role{Name: "QA_LEAVE_TEACHER", OrganizationID: &org.ID}
	mustCreate(t, e.f.db, &role)
	mustCreate(t, e.f.db, &model.UserOrganizationRole{UserID: e.substitute.ID, RoleID: role.ID, OrganizationID: org.ID, Status: model.UserOrgRoleStatusActive})
	out, err := e.review.Approve(ctx, manager.ID, false, created.ID, dto.ReviewTeacherLeaveRequestDTO{SubstituteTeacherID: strPtr(e.substitute.ID.String())})
	if err != nil || out.Status != "approved" {
		t.Fatalf("quản trị tổ chức duyệt: %+v err=%v", out, err)
	}
	if sub := e.sessionSubstitute(t, sess.ID); sub == nil || *sub != e.substitute.ID {
		t.Fatalf("buổi giao cho %v", sub)
	}
}

// Danh sách dùng đúng luật leaveDecider: lớp khoá phí sàn không hiện (GET/duyệt trên lớp đó bị từ chối), lớp đã lưu trữ vẫn hiện
// (xem và từ chối được).
func TestTeacherLeaveReview_DanhSachBoLopKhoaPhiSanGiuLopLuuTru(t *testing.T) {
	e := newLeaveReviewEnv(t, nil)
	locked := e.request(t, e.assistant, e.session(t, ictDateOffset(2), "08:00", "09:00", nil), nil)

	archivedClass := model.Class{Name: "QA leave archived", Status: "active", CreatedBy: &e.creator.ID}
	mustCreate(t, e.f.db, &archivedClass)
	mustCreate(t, e.f.db, &model.TeacherClass{TeacherID: e.assistant.ID, ClassID: archivedClass.ID, Role: "assistant"})
	archSess := model.ClassSession{ClassID: archivedClass.ID, SessionNumber: 1, Date: ictDateOffset(3), StartTime: "08:00", EndTime: "09:00", Status: model.SessionScheduled}
	mustCreate(t, e.f.db, &archSess)
	archived := e.request(t, e.assistant, archSess, nil)
	e.f.db.Model(&model.Class{}).Where("id = ?", archivedClass.ID).Update("status", "archived")

	ctx := WithPartnerGate(context.Background(), lockedClassGate{class: e.class.ID})
	list, err := e.review.listBy(ctx, e.creator.ID, false, nil, "pending", 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if list.Total != 1 || len(list.Items) != 1 || list.Items[0].ID != archived.ID {
		t.Fatalf("danh sách = %+v, muốn chỉ đơn của lớp lưu trữ (bỏ lớp khoá phí sàn)", list)
	}
	if _, err := e.review.Get(ctx, e.creator.ID, false, archived.ID); err != nil {
		t.Fatalf("xem đơn của lớp lưu trữ: %v", err)
	}
	if _, err := e.review.Get(ctx, e.creator.ID, false, locked.ID); err == nil {
		t.Fatal("xem được đơn của lớp khoá phí sàn")
	}
	// Admin không bị khoá phí sàn: thấy cả hai.
	if l, err := e.review.listBy(ctx, e.admin.ID, true, nil, "pending", 1, 20); err != nil || l.Total < 2 {
		t.Fatalf("danh sách admin: %+v err=%v", l, err)
	}
	// Không có lớp nào duyệt được: danh sách rỗng, không lỗi.
	if l, err := e.review.listBy(ctx, e.stranger.ID, false, nil, "", 1, 20); err != nil || l.Total != 0 || l.Items == nil {
		t.Fatalf("danh sách người ngoài: %+v err=%v", l, err)
	}
}

// Kiểm ngoài transaction đọc tập giáo viên giả (nói stranger là giảng viên), nhưng transaction kiểm lại trên DB dưới khoá và
// từ chối: chứng minh lần kiểm thứ hai có thật, và buổi/đơn không đổi.
func TestTeacherLeaveReview_TransactionKiemLaiNguoiDayThay(t *testing.T) {
	e := newLeaveReviewEnv(t, nil)
	ctx := context.Background()
	sess := e.session(t, ictDateOffset(2), "08:00", "09:00", nil)
	created := e.request(t, e.assistant, sess, nil)
	_, err := e.review.Approve(ctx, e.coTeacher.ID, false, created.ID, dto.ReviewTeacherLeaveRequestDTO{SubstituteTeacherID: strPtr(e.stranger.ID.String())})
	wantLeaveErr(t, "người dạy thay mất vai TEACHER trước khi ghi", err, 400, ErrTeacherLeaveSubstituteCode)
	if sub := e.sessionSubstitute(t, sess.ID); sub != nil {
		t.Fatalf("buổi bị gán %v", sub)
	}
	if r := e.leaveRow(t, created.ID); r.Status != model.TeacherLeavePending {
		t.Fatalf("đơn bị đổi sang %s", r.Status)
	}

	// Vai TEACHER bị thu hồi (status khác active) cũng bị từ chối.
	e.f.db.Model(&model.UserSystemRole{}).Where("user_id = ?", e.newTeacher.ID).Update("status", "revoked")
	_, err = e.review.Approve(ctx, e.coTeacher.ID, false, created.ID, dto.ReviewTeacherLeaveRequestDTO{SubstituteTeacherID: strPtr(e.newTeacher.ID.String())})
	wantLeaveErr(t, "người dạy thay bị thu hồi vai", err, 400, ErrTeacherLeaveSubstituteCode)
}

func TestTeacherLeaveReviewRepo_KhoaDocLaiTrongTransaction(t *testing.T) {
	e := newLeaveReviewEnv(t, nil)
	ctx := context.Background()
	repo := repository.NewTeacherLeaveRequestRepository(e.f.db)
	org := model.Organization{Name: "QA leave repo org " + uuid.NewString()[:8]}
	mustCreate(t, e.f.db, &org)
	err := repo.Transaction(ctx, func(tx *repository.TeacherLeaveRequestRepository) error {
		if status, found, err := tx.ClassStatusForShare(ctx, e.class.ID); err != nil || !found || status != "active" {
			t.Errorf("trạng thái lớp = %q found=%v err=%v", status, found, err)
		}
		if _, found, err := tx.ClassStatusForShare(ctx, uuid.New()); err != nil || found {
			t.Errorf("lớp không tồn tại found=%v err=%v", found, err)
		}
		if teacher, member, err := tx.SubstituteEligibleForShare(ctx, e.substitute.ID, nil); err != nil || !teacher || !member {
			t.Errorf("giảng viên, lớp cá nhân: teacher=%v member=%v err=%v", teacher, member, err)
		}
		if teacher, member, err := tx.SubstituteEligibleForShare(ctx, e.substitute.ID, &org.ID); err != nil || !teacher || member {
			t.Errorf("giảng viên ngoài tổ chức: teacher=%v member=%v err=%v", teacher, member, err)
		}
		if teacher, _, err := tx.SubstituteEligibleForShare(ctx, e.student.ID, nil); err != nil || teacher {
			t.Errorf("học viên: teacher=%v err=%v", teacher, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

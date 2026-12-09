package service

// Postgres thật): bảng công theo tháng.
//   - CỔNG NGHIỆM THU: số liệu công khớp số buổi đã dạy trên dữ liệu mẫu có người dạy thay (orgTimesheetExpect tính tay);
//   - sinh lại trước khi khoá là idempotent; số liệu đổi thì dòng về nháp; giảng viên xác nhận -> tổ chức duyệt -> khoá tháng;
//   - tháng đã khoá bất biến (sinh lại, xác nhận, duyệt đều 409), dữ liệu đổi sau khi khoá không làm đổi bảng công;
//   - quyền từng nhánh, cách ly tổ chức, tổ chức hết hạn phí sàn chỉ đọc.
//
// Tính buổi dạy thay cho giảng viên gốc thì ca T1/T2 ĐỎ; bỏ lọc tổ chức thì ca lớp cá nhân / tổ chức B ĐỎ; dùng cột status thay vì
// giờ kết thúc thì ca buổi quá giờ ĐỎ; tính tháng theo UTC thay vì giờ VN thì ca livestream 01/11 ĐỎ; bỏ khoá advisory/kiểm khoá
// tháng thì ca sau khoá ĐỎ.

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func tsByTeacher(m *dto.OrgTimesheetMonthResponse) map[uuid.UUID]dto.OrgTimesheetResponse {
	out := map[uuid.UUID]dto.OrgTimesheetResponse{}
	for _, it := range m.Items {
		out[it.TeacherID] = it
	}
	return out
}

func wantCounts(t *testing.T, label string, got dto.OrgTimesheetResponse, want tsCounts) {
	t.Helper()
	g := tsCounts{got.SessionsCount, got.SubstituteSessions, got.TaughtMinutes, got.AttendanceSessions, got.LiveSessions, got.LiveMinutes}
	if g != want {
		t.Errorf("%s: %+v, muốn %+v", label, g, want)
	}
}

func TestOrgTimesheet_SoLieuKhopBuoiDaDay(t *testing.T) {
	e := newOrgTimesheetEnv(t)
	d := e.seedTimesheet()
	svc := e.timesheetSvc(orgTsNow)
	ctx := context.Background()
	owner := e.actor(e.a["owner"])

	empty, err := svc.ListMonth(ctx, owner, e.orgA.ID, orgTsMonth)
	orgNoErr(t, "ListMonth trước khi sinh", err)
	if len(empty.Items) != 0 || empty.Locked {
		t.Fatalf("chưa sinh thì rỗng: %+v", empty)
	}

	m, err := svc.Generate(ctx, owner, e.orgA.ID, orgTsMonth)
	orgNoErr(t, "Generate", err)
	if len(m.Items) != 2 {
		t.Fatalf("chỉ T1 và T2 có buổi dạy ở tổ chức A, được %d dòng: %+v", len(m.Items), m.Items)
	}
	by := tsByTeacher(m)
	wantCounts(t, "T1", by[d.t1.ID], orgTimesheetExpect["t1"])
	wantCounts(t, "T2", by[d.t2.ID], orgTimesheetExpect["t2"])
	if by[d.t1.ID].Status != model.OrgTimesheetDraft || by[d.t1.ID].TeacherName == "" || m.Month != orgTsMonth {
		t.Errorf("dòng mới phải ở nháp và có tên: %+v", by[d.t1.ID])
	}

	// Danh sách buổi đối chiếu của T1 khớp số liệu: đúng 4 buổi, 1 buổi dạy thay, tổng 300 phút.
	sessions, err := svc.Sessions(ctx, owner, e.orgA.ID, d.t1.ID, orgTsMonth)
	orgNoErr(t, "Sessions T1", err)
	subs, minutes := 0, 0
	for _, s := range sessions {
		minutes += s.Minutes
		if s.IsSubstitute {
			subs++
		}
	}
	if len(sessions) != 4 || subs != 1 || minutes != 300 {
		t.Errorf("buổi của T1: n=%d sub=%d phút=%d, muốn 4/1/300", len(sessions), subs, minutes)
	}

	// Tổ chức B: T1 chỉ có 1 buổi (lớp của B), không lẫn buổi của A.
	ownerB := e.actor(e.ownerB)
	mb, err := svc.Generate(ctx, ownerB, e.orgB.ID, orgTsMonth)
	orgNoErr(t, "Generate B", err)
	if len(mb.Items) != 1 || mb.Items[0].SessionsCount != 1 || mb.Items[0].LiveSessions != 1 || mb.Items[0].LiveMinutes != 60 {
		t.Errorf("bảng công B: %+v", mb.Items)
	}
}

func TestOrgTimesheet_SinhLaiIdempotentVaDoiSoLieu(t *testing.T) {
	e := newOrgTimesheetEnv(t)
	d := e.seedTimesheet()
	svc := e.timesheetSvc(orgTsNow)
	ctx := context.Background()
	owner := e.actor(e.a["owner"])
	t1 := e.actor(d.t1)

	_, err := svc.Generate(ctx, owner, e.orgA.ID, orgTsMonth)
	orgNoErr(t, "Generate 1", err)
	var before []model.OrgTimesheet
	e.db.Order("teacher_id").Find(&before)
	second, err := svc.Generate(ctx, owner, e.orgA.ID, orgTsMonth)
	orgNoErr(t, "Generate 2", err)
	var after []model.OrgTimesheet
	e.db.Order("teacher_id").Find(&after)
	if len(before) != 2 || len(after) != 2 || len(second.Items) != 2 {
		t.Fatalf("sinh lại không được thêm dòng: %d -> %d", len(before), len(after))
	}
	for i := range before {
		if before[i].ID != after[i].ID || !before[i].UpdatedAt.Equal(after[i].UpdatedAt) {
			t.Errorf("sinh lại dữ liệu không đổi không được ghi lại dòng: %+v -> %+v", before[i], after[i])
		}
	}

	// Xác nhận rồi sinh lại (dữ liệu không đổi): giữ trạng thái xác nhận.
	conf, err := svc.Confirm(ctx, t1, e.orgA.ID, orgTsMonth)
	orgNoErr(t, "Confirm", err)
	if conf.Status != model.OrgTimesheetConfirmed || conf.ConfirmedAt == nil {
		t.Fatalf("sau xác nhận: %+v", conf)
	}
	again, err := svc.Confirm(ctx, t1, e.orgA.ID, orgTsMonth)
	orgNoErr(t, "Confirm lại", err)
	if !again.ConfirmedAt.Equal(*conf.ConfirmedAt) {
		t.Errorf("xác nhận lại dữ liệu không đổi phải giữ mốc xác nhận đầu tiên")
	}
	m, err := svc.Generate(ctx, owner, e.orgA.ID, orgTsMonth)
	orgNoErr(t, "Generate sau xác nhận", err)
	if tsByTeacher(m)[d.t1.ID].Status != model.OrgTimesheetConfirmed {
		t.Errorf("sinh lại không đổi số liệu phải giữ trạng thái confirmed: %+v", tsByTeacher(m)[d.t1.ID])
	}

	// Dữ liệu đổi (thêm một buổi): sinh lại cập nhật số liệu và đưa dòng về nháp.
	e.session(d.class1, "2026-11-20", "08:00", "09:00", model.SessionCompleted, nil)
	m, err = svc.Generate(ctx, owner, e.orgA.ID, orgTsMonth)
	orgNoErr(t, "Generate sau khi đổi dữ liệu", err)
	got := tsByTeacher(m)[d.t1.ID]
	want := orgTimesheetExpect["t1"]
	want.Sessions++
	want.Minutes += 60
	wantCounts(t, "T1 sau khi thêm buổi", got, want)
	if got.Status != model.OrgTimesheetDraft || got.ConfirmedAt != nil {
		t.Errorf("số liệu đổi phải về nháp: %+v", got)
	}
	wantCounts(t, "T2 không đổi", tsByTeacher(m)[d.t2.ID], orgTimesheetExpect["t2"])

	// Buổi bị huỷ hết: dòng về 0 (không xoá dòng).
	e.db.Model(&model.ClassSession{}).Where("class_id = ?", d.class2.ID).Update("status", model.SessionCancelled)
	e.db.Model(&model.ClassSession{}).Where("class_id = ? AND substitute_teacher_id = ?", d.class1.ID, d.t2.ID).Update("status", model.SessionCancelled)
	e.db.Model(&model.LivestreamSession{}).Where("host_id = ?", d.t2.ID).Update("status", model.LivestreamStatusCancelled)
	m, err = svc.Generate(ctx, owner, e.orgA.ID, orgTsMonth)
	orgNoErr(t, "Generate sau khi huỷ", err)
	wantCounts(t, "T2 hết buổi", tsByTeacher(m)[d.t2.ID], tsCounts{})
}

func TestOrgTimesheet_LuongXacNhanDuyetVaKhoaThang(t *testing.T) {
	e := newOrgTimesheetEnv(t)
	d := e.seedTimesheet()
	svc := e.timesheetSvc(orgTsNow)
	ctx := context.Background()
	owner := e.actor(e.a["owner"])
	t1, t2 := e.actor(d.t1), e.actor(d.t2)

	_, err := svc.Generate(ctx, owner, e.orgA.ID, orgTsMonth)
	orgNoErr(t, "Generate", err)
	_, err = svc.Approve(ctx, owner, e.orgA.ID, d.t1.ID, orgTsMonth)
	orgWantErr(t, "duyệt khi chưa xác nhận", err, ErrOrgTimesheetNotConfirmed)
	_, err = svc.Approve(ctx, owner, e.orgA.ID, uuid.New(), orgTsMonth)
	orgWantErr(t, "duyệt giảng viên không có bảng công", err, ErrOrgTimesheetNotFound)

	_, err = svc.Confirm(ctx, t1, e.orgA.ID, orgTsMonth)
	orgNoErr(t, "T1 xác nhận", err)
	approved, err := svc.Approve(ctx, owner, e.orgA.ID, d.t1.ID, orgTsMonth)
	orgNoErr(t, "Approve T1", err)
	if approved.Status != model.OrgTimesheetApproved || approved.ApprovedAt == nil {
		t.Fatalf("sau duyệt: %+v", approved)
	}
	if again, err := svc.Approve(ctx, owner, e.orgA.ID, d.t1.ID, orgTsMonth); err != nil || !again.ApprovedAt.Equal(*approved.ApprovedAt) {
		t.Errorf("duyệt lại phải idempotent: %v", err)
	}
	_, err = svc.Confirm(ctx, t1, e.orgA.ID, orgTsMonth)
	orgWantErr(t, "xác nhận lại dòng đã duyệt", err, ErrOrgTimesheetApproved)

	e.session(d.class1, "2026-11-24", "08:00", "09:00", model.SessionCompleted, nil)
	mineApproved, err := svc.My(ctx, t1, e.orgA.ID, orgTsMonth)
	orgNoErr(t, "My sau khi số liệu đã duyệt thay đổi", err)
	if mineApproved.Timesheet.Status != model.OrgTimesheetApproved || mineApproved.Timesheet.SessionsCount != approved.SessionsCount ||
		len(mineApproved.Sessions) != approved.SessionsCount+1 {
		t.Errorf("số công đã duyệt giữ nguyên, chi tiết phản ánh buổi mới: %+v", mineApproved)
	}

	// Số liệu đổi sau khi giảng viên xác nhận: duyệt bị chặn, dòng về nháp, không bao giờ duyệt số liệu cũ.
	_, err = svc.Confirm(ctx, t2, e.orgA.ID, orgTsMonth)
	orgNoErr(t, "T2 xác nhận", err)
	e.db.Model(&model.ClassSession{}).Where("class_id = ?", d.class2.ID).Update("status", model.SessionCancelled)
	_, err = svc.Approve(ctx, owner, e.orgA.ID, d.t2.ID, orgTsMonth)
	orgWantErr(t, "duyệt số liệu cũ", err, ErrOrgTimesheetChanged)
	cur, err := svc.ListMonth(ctx, owner, e.orgA.ID, orgTsMonth)
	orgNoErr(t, "ListMonth", err)
	got := tsByTeacher(cur)[d.t2.ID]
	if got.Status != model.OrgTimesheetDraft || got.SessionsCount != 1 {
		t.Fatalf("T2 phải về nháp với số liệu mới (1 buổi dạy thay): %+v", got)
	}

	// Khoá tháng: chưa kết thúc thì không khoá được; đã kết thúc thì duyệt nốt các dòng chưa duyệt.
	_, err = svc.LockMonth(ctx, owner, e.orgA.ID, "2026-12")
	orgWantErr(t, "khoá tháng hiện tại", err, ErrOrgTimesheetNotEnded)
	locked, err := svc.LockMonth(ctx, owner, e.orgA.ID, orgTsMonth)
	orgNoErr(t, "LockMonth", err)
	if !locked.Locked || locked.LockedAt == nil || len(locked.Items) != 2 {
		t.Fatalf("sau khoá: %+v", locked)
	}
	for _, it := range locked.Items {
		if it.Status != model.OrgTimesheetApproved {
			t.Errorf("khoá tháng phải duyệt nốt: %+v", it)
		}
	}
	snapshot := tsByTeacher(locked)
	if again, err := svc.LockMonth(ctx, owner, e.orgA.ID, orgTsMonth); err != nil || !again.LockedAt.Equal(*locked.LockedAt) {
		t.Errorf("khoá lại phải idempotent giữ mốc khoá đầu: %v", err)
	}

	// Bất biến sau khoá.
	_, err = svc.Generate(ctx, owner, e.orgA.ID, orgTsMonth)
	orgWantErr(t, "Generate sau khoá", err, ErrOrgTimesheetLocked)
	_, err = svc.Confirm(ctx, t1, e.orgA.ID, orgTsMonth)
	orgWantErr(t, "Confirm sau khoá", err, ErrOrgTimesheetLocked)
	_, err = svc.Approve(ctx, owner, e.orgA.ID, d.t1.ID, orgTsMonth)
	orgWantErr(t, "Approve sau khoá", err, ErrOrgTimesheetLocked)
	e.session(d.class1, "2026-11-25", "08:00", "09:00", model.SessionCompleted, nil)
	e.db.Model(&model.ClassSession{}).Where("class_id = ?", d.class1.ID).Update("status", model.SessionCancelled)
	after, err := svc.ListMonth(ctx, owner, e.orgA.ID, orgTsMonth)
	orgNoErr(t, "ListMonth sau khoá", err)
	for id, it := range tsByTeacher(after) {
		if it.SessionsCount != snapshot[id].SessionsCount || it.TaughtMinutes != snapshot[id].TaughtMinutes || it.Status != model.OrgTimesheetApproved {
			t.Errorf("tháng đã khoá không được đổi theo dữ liệu mới: %+v -> %+v", snapshot[id], it)
		}
	}
	mine, err := svc.My(ctx, t1, e.orgA.ID, orgTsMonth)
	orgNoErr(t, "My sau khoá", err)
	if !mine.Locked || mine.Timesheet.SessionsCount != snapshot[d.t1.ID].SessionsCount || mine.Timesheet.Status != model.OrgTimesheetApproved {
		t.Errorf("My sau khoá phải là số liệu đã chốt: %+v", mine.Timesheet)
	}
	// Tháng khác không bị ảnh hưởng bởi khoá tháng 11.
	if _, err := svc.Generate(ctx, owner, e.orgA.ID, "2026-10"); err != nil {
		t.Errorf("tháng 10 chưa khoá vẫn sinh được: %v", err)
	}
	// Tổ chức B cùng tháng không bị khoá lây.
	if _, err := svc.Generate(ctx, e.actor(e.ownerB), e.orgB.ID, orgTsMonth); err != nil {
		t.Errorf("khoá của A không lan sang B: %v", err)
	}
}

func TestOrgTimesheet_GiangVienXemVaXacNhanBangCuaMinh(t *testing.T) {
	e := newOrgTimesheetEnv(t)
	d := e.seedTimesheet()
	svc := e.timesheetSvc(orgTsNow)
	ctx := context.Background()
	t1 := e.actor(d.t1)

	mine, err := svc.My(ctx, t1, e.orgA.ID, orgTsMonth)
	orgNoErr(t, "My", err)
	if mine.Timesheet.Persisted || mine.Timesheet.ID != nil || mine.Timesheet.Status != model.OrgTimesheetDraft || mine.Locked {
		t.Errorf("chưa sinh thì là bản xem trước: %+v", mine.Timesheet)
	}
	wantCounts(t, "My xem trước", mine.Timesheet, orgTimesheetExpect["t1"])
	if len(mine.Sessions) != 4 {
		t.Errorf("giảng viên thấy 4 buổi của mình để đối chiếu: %d", len(mine.Sessions))
	}
	if n := e.db.Model(&model.OrgTimesheet{}).Where("organization_id = ?", e.orgA.ID).Find(&[]model.OrgTimesheet{}).RowsAffected; n != 0 {
		t.Errorf("xem không được ghi dữ liệu: %d dòng", n)
	}

	conf, err := svc.Confirm(ctx, t1, e.orgA.ID, orgTsMonth)
	orgNoErr(t, "Confirm không cần tổ chức sinh trước", err)
	wantCounts(t, "Confirm", *conf, orgTimesheetExpect["t1"])
	if conf.TeacherID != d.t1.ID {
		t.Errorf("dòng phải thuộc người xác nhận: %+v", conf)
	}
	// Dữ liệu đổi sau xác nhận: My hiện nháp với số mới (không nói dối trạng thái đã xác nhận).
	e.session(d.class1, "2026-11-21", "08:00", "09:00", model.SessionCompleted, nil)
	mine, err = svc.My(ctx, t1, e.orgA.ID, orgTsMonth)
	orgNoErr(t, "My sau khi đổi", err)
	if mine.Timesheet.Status != model.OrgTimesheetDraft || mine.Timesheet.SessionsCount != 5 || !mine.Timesheet.Persisted {
		t.Errorf("My sau khi dữ liệu đổi: %+v", mine.Timesheet)
	}

	// Người không có buổi nào: xem được bản rỗng của chính mình, không xác nhận được; không bao giờ thấy dữ liệu người khác.
	for name, u := range map[string]model.User{"student": e.a["student"], "outsider": e.outsider, "owner-b": e.ownerB} {
		mine, err := svc.My(ctx, e.actor(u), e.orgA.ID, orgTsMonth)
		orgNoErr(t, name+" My", err)
		wantCounts(t, name+" My", mine.Timesheet, tsCounts{})
		if len(mine.Sessions) != 0 {
			t.Errorf("%s thấy buổi của người khác: %d", name, len(mine.Sessions))
		}
		_, err = svc.Confirm(ctx, e.actor(u), e.orgA.ID, orgTsMonth)
		orgWantErr(t, name+" Confirm", err, ErrOrgTimesheetNotFound)
	}
	// T1 ở tổ chức B chỉ thấy phần của B.
	mineB, err := svc.My(ctx, t1, e.orgB.ID, orgTsMonth)
	orgNoErr(t, "T1 My ở B", err)
	if mineB.Timesheet.SessionsCount != 1 || mineB.Timesheet.LiveSessions != 1 {
		t.Errorf("T1 ở B: %+v", mineB.Timesheet)
	}

	// Tổ chức bị đình chỉ: không xem, không xác nhận.
	e.db.Model(&model.Organization{}).Where("id = ?", e.orgB.ID).Update("status", "suspended")
	_, err = svc.My(ctx, t1, e.orgB.ID, orgTsMonth)
	orgWantErr(t, "My ở tổ chức đình chỉ", err, ErrOrgForbidden)
	_, err = svc.Confirm(ctx, t1, e.orgB.ID, orgTsMonth)
	orgWantErr(t, "Confirm ở tổ chức đình chỉ", err, ErrOrgForbidden)
}

func TestOrgTimesheet_PhanQuyenTheoVai(t *testing.T) {
	e := newOrgTimesheetEnv(t)
	d := e.seedTimesheet()
	svc := e.timesheetSvc(orgTsNow)
	ctx := context.Background()
	_, err := svc.Generate(ctx, e.actor(e.a["owner"]), e.orgA.ID, orgTsMonth)
	orgNoErr(t, "seed", err)

	type want struct{ read, write bool }
	cases := map[string]want{
		"owner": {true, true}, "admin": {true, true}, "academic": {true, false}, "accountant": {true, false},
		"teacher": {false, false}, "student": {false, false},
	}
	for key, w := range cases {
		t.Run(key, func(t *testing.T) {
			actor := e.actor(e.a[key])
			_, err := svc.ListMonth(ctx, actor, e.orgA.ID, orgTsMonth)
			if (err == nil) != w.read {
				t.Errorf("ListMonth: err=%v, muốn được=%v", err, w.read)
			}
			_, err = svc.Sessions(ctx, actor, e.orgA.ID, d.t1.ID, orgTsMonth)
			if (err == nil) != w.read {
				t.Errorf("Sessions: err=%v, muốn được=%v", err, w.read)
			}
			if !w.write {
				_, err = svc.Generate(ctx, actor, e.orgA.ID, orgTsMonth)
				orgWantErr(t, "Generate", err, ErrOrgForbidden)
				_, err = svc.Approve(ctx, actor, e.orgA.ID, d.t1.ID, orgTsMonth)
				orgWantErr(t, "Approve", err, ErrOrgForbidden)
				_, err = svc.LockMonth(ctx, actor, e.orgA.ID, orgTsMonth)
				orgWantErr(t, "LockMonth", err, ErrOrgForbidden)
				return
			}
			if _, err := svc.Generate(ctx, actor, e.orgA.ID, orgTsMonth); err != nil {
				t.Errorf("Generate: %v", err)
			}
		})
	}
	for name, u := range map[string]model.User{"outsider": e.outsider, "owner-b": e.ownerB} {
		_, err := svc.ListMonth(ctx, e.actor(u), e.orgA.ID, orgTsMonth)
		orgWantErr(t, name+" ListMonth", err, ErrOrgForbidden)
		_, err = svc.Generate(ctx, e.actor(u), e.orgA.ID, orgTsMonth)
		orgWantErr(t, name+" Generate", err, ErrOrgForbidden)
		_, err = svc.LockMonth(ctx, e.actor(u), e.orgA.ID, orgTsMonth)
		orgWantErr(t, name+" LockMonth", err, ErrOrgForbidden)
	}
	admin := OrgActor{UserID: e.user("sys").ID, IsAdmin: true}
	if _, err := svc.Generate(ctx, admin, e.orgA.ID, orgTsMonth); err != nil {
		t.Errorf("admin hệ thống Generate: %v", err)
	}
}

func TestOrgTimesheet_ThangSaiVaToChucHetHanPhiSanChiDoc(t *testing.T) {
	e := newOrgTimesheetEnv(t)
	d := e.seedTimesheet()
	svc := e.timesheetSvc(orgTsNow)
	ctx := context.Background()
	owner, t1 := e.actor(e.a["owner"]), e.actor(d.t1)

	for _, bad := range []string{"", "2026-13", "2026-1", "26-11", "2026-11-01", "abc"} {
		_, err := svc.ListMonth(ctx, owner, e.orgA.ID, bad)
		orgWantErr(t, "tháng "+bad, err, ErrOrgTimesheetBadMonth)
	}
	_, err := svc.Generate(ctx, owner, e.orgA.ID, "2027-01")
	orgWantErr(t, "sinh tháng tương lai", err, ErrOrgTimesheetFutureMonth)
	_, err = svc.Confirm(ctx, t1, e.orgA.ID, "2027-01")
	orgWantErr(t, "xác nhận tháng tương lai", err, ErrOrgTimesheetFutureMonth)
	if _, err := svc.Generate(ctx, owner, e.orgA.ID, "2026-12"); err != nil {
		t.Errorf("tháng hiện tại sinh được: %v", err)
	}

	_, err = svc.Generate(ctx, owner, e.orgA.ID, orgTsMonth)
	orgNoErr(t, "seed", err)
	_, err = svc.Confirm(ctx, t1, e.orgA.ID, orgTsMonth)
	orgNoErr(t, "seed confirm", err)
	locked := orgLockedCtx(e.orgA)
	_, err = svc.Generate(locked, owner, e.orgA.ID, orgTsMonth)
	orgWantErr(t, "Generate khi khoá phí", err, ErrPartnerFeeExpiredManage)
	_, err = svc.Approve(locked, owner, e.orgA.ID, d.t1.ID, orgTsMonth)
	orgWantErr(t, "Approve khi khoá phí", err, ErrPartnerFeeExpiredManage)
	_, err = svc.LockMonth(locked, owner, e.orgA.ID, orgTsMonth)
	orgWantErr(t, "LockMonth khi khoá phí", err, ErrPartnerFeeExpiredManage)
	_, err = svc.Confirm(locked, t1, e.orgA.ID, orgTsMonth)
	orgWantErr(t, "Confirm khi khoá phí", err, ErrPartnerFeeExpiredManage)
	if month, err := svc.ListMonth(locked, owner, e.orgA.ID, orgTsMonth); err != nil || !month.FeeLocked {
		t.Errorf("ListMonth khi khoá phí vẫn đọc và báo chỉ đọc: %+v %v", month, err)
	}
	if mine, err := svc.My(locked, t1, e.orgA.ID, orgTsMonth); err != nil || !mine.FeeLocked {
		t.Errorf("My khi khoá phí vẫn đọc và báo chỉ đọc: %+v %v", mine, err)
	}
	// Tháng 11 chưa bị khoá bởi các lần bị từ chối ở trên.
	if m, _ := svc.ListMonth(ctx, owner, e.orgA.ID, orgTsMonth); m.Locked {
		t.Error("lệnh khoá bị từ chối không được khoá tháng")
	}
}

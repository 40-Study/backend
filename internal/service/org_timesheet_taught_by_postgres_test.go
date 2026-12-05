package service

// Test Postgres thật: công của buổi đã dạy gắn với NGƯỜI ĐÃ DẠY (class_sessions.taught_by), không theo giảng viên chính hiện tại.
//   - đổi giảng viên chính giữa tháng: buổi đã dạy vẫn tính cho người chính cũ, buổi sau đó tính cho người chính mới;
//   - ghi taught_by: người dạy thay > host phòng live > giảng viên chính lúc chốt; ghi một lần, không bị ghi đè khi đổi người chính;
//   - buổi cũ chưa ghi (NULL) và taught_by trỏ tài khoản không còn: quay về người dạy thay / giảng viên chính hiện tại;
//   - khoá tháng giữ nguyên dòng đã duyệt, chỉ duyệt nốt các dòng còn lại.
//
// Bỏ stampPastSessionsTaughtBy ở SwapPrimaryTeacher thì ca đổi giảng viên chính ĐỎ (người cũ về 0 buổi); bỏ điều kiện
// taught_by IS NULL thì ca "ghi một lần" ĐỎ; cho syncMonth sinh lại dòng đã duyệt khi khoá thì ca khoá tháng ĐỎ.

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func (e *orgTimesheetEnv) taughtBy(s model.ClassSession) *uuid.UUID {
	e.t.Helper()
	var got model.ClassSession
	if err := e.db.Select("taught_by").First(&got, "id = ?", s.ID).Error; err != nil {
		e.t.Fatal(err)
	}
	return got.TaughtBy
}

func wantTaughtBy(t *testing.T, label string, got *uuid.UUID, want *model.User) {
	t.Helper()
	switch {
	case want == nil && got != nil:
		t.Errorf("%s: taught_by = %v, muốn NULL", label, *got)
	case want != nil && (got == nil || *got != want.ID):
		t.Errorf("%s: taught_by = %v, muốn %v", label, got, want.ID)
	}
}

func (e *orgTimesheetEnv) addAssistant(c model.Class, u model.User) {
	e.t.Helper()
	mustCreate(e.t, e.db, &model.TeacherClass{TeacherID: u.ID, ClassID: c.ID, Role: "assistant"})
}

func TestOrgTimesheet_DoiGiangVienChinhGiuaThangKhongDoiCong(t *testing.T) {
	e := newOrgTimesheetEnv(t)
	ctx := context.Background()
	t1, t2 := e.member(e.orgA), e.member(e.orgA)
	c := e.classWith(&e.orgA, t1)
	e.addAssistant(c, t2)
	done := model.SessionCompleted
	e.session(c, "2026-11-03", "08:00", "09:30", done, nil)
	e.session(c, "2026-11-10", "08:00", "09:30", done, nil)
	e.session(c, "2026-11-17", "08:00", "09:30", done, nil)

	if err := e.classRepo.SwapPrimaryTeacher(ctx, c.ID, t2.ID); err != nil {
		t.Fatalf("đổi giảng viên chính: %v", err)
	}
	e.session(c, "2026-11-24", "08:00", "09:30", done, nil) // sau khi đổi: người chính mới dạy

	svc := e.timesheetSvc(orgTsNow)
	m, err := svc.Generate(ctx, e.actor(e.a["owner"]), e.orgA.ID, orgTsMonth)
	orgNoErr(t, "Generate", err)
	by := tsByTeacher(m)
	if got := by[t1.ID]; got.SessionsCount != 3 || got.TaughtMinutes != 270 || got.SubstituteSessions != 0 {
		t.Errorf("người chính cũ phải giữ 3 buổi đã dạy, không bị tính là dạy thay: %+v", got)
	}
	if got := by[t2.ID]; got.SessionsCount != 1 || got.TaughtMinutes != 90 {
		t.Errorf("người chính mới chỉ có buổi sau khi đổi: %+v", got)
	}
	items, err := svc.Sessions(ctx, e.actor(e.a["owner"]), e.orgA.ID, t1.ID, orgTsMonth)
	orgNoErr(t, "Sessions người chính cũ", err)
	if len(items) != 3 {
		t.Errorf("danh sách đối chiếu của người chính cũ: %d buổi, muốn 3", len(items))
	}
}

func TestOrgTimesheet_GhiNguoiDayKhiChotBuoi(t *testing.T) {
	e := newOrgTimesheetEnv(t)
	ctx := context.Background()
	primary, sub, host := e.member(e.orgA), e.member(e.orgA), e.member(e.orgA)
	c := e.classWith(&e.orgA, primary)
	done, sched, cancelled := model.SessionCompleted, model.SessionScheduled, model.SessionCancelled

	withLive := func(s model.ClassSession, h model.User) model.LivestreamSession {
		l := model.LivestreamSession{Title: "Live", HostID: h.ID, ClassID: c.ID, RoomName: "room-" + uuid.NewString(), Status: model.LivestreamStatusLive}
		mustCreate(t, e.db, &l)
		if err := e.db.Model(&model.ClassSession{}).Where("id = ?", s.ID).Update("livestream_session_id", l.ID).Error; err != nil {
			t.Fatal(err)
		}
		return l
	}
	hostOnly := e.session(c, "2026-11-03", "08:00", "09:00", sched, nil)
	liveHost := withLive(hostOnly, host)
	subAndHost := e.session(c, "2026-11-04", "08:00", "09:00", sched, &sub)
	withLive(subAndHost, host)
	cancelledSession := e.session(c, "2026-11-06", "08:00", "09:00", cancelled, nil)

	// Chốt buổi theo phiên live: người dạy thay > host. Buổi đã huỷ không bao giờ được ghi.
	if err := repository.StampSessionTaughtByLive(e.db, liveHost.ID); err != nil {
		t.Fatal(err)
	}
	var subLive uuid.UUID
	e.db.Model(&model.ClassSession{}).Where("id = ?", subAndHost.ID).Select("livestream_session_id").Scan(&subLive)
	if err := repository.StampSessionTaughtByLive(e.db, subLive); err != nil {
		t.Fatal(err)
	}
	wantTaughtBy(t, "buổi có host", e.taughtBy(hostOnly), &host)
	wantTaughtBy(t, "buổi có người dạy thay và host", e.taughtBy(subAndHost), &sub)
	if err := repository.StampSessionTaughtBy(e.db, cancelledSession.ID); err != nil {
		t.Fatal(err)
	}
	wantTaughtBy(t, "buổi đã huỷ", e.taughtBy(cancelledSession), nil)

	// Chốt tay (PUT trạng thái completed): không có người dạy thay / phòng thì ghi giảng viên chính LÚC ĐÓ.
	manual := e.session(c, "2026-11-07", "08:00", "09:00", sched, nil)
	topicOnly := e.session(c, "2026-11-08", "08:00", "09:00", done, nil)
	scheduleRepo := repository.NewScheduleRepository(e.db)
	manual.Status = done
	if err := scheduleRepo.UpdateSession(ctx, &manual, "status"); err != nil {
		t.Fatal(err)
	}
	topic := "Chủ đề mới"
	topicOnly.Topic = &topic
	if err := scheduleRepo.UpdateSession(ctx, &topicOnly, "topic"); err != nil {
		t.Fatal(err)
	}
	wantTaughtBy(t, "chốt tay", e.taughtBy(manual), &primary)
	wantTaughtBy(t, "chỉ sửa chủ đề không ghi người dạy", e.taughtBy(topicOnly), nil)

	// Ghi một lần: đổi giảng viên chính rồi chốt lại không đổi người đã ghi.
	e.addAssistant(c, sub)
	if err := e.classRepo.SwapPrimaryTeacher(ctx, c.ID, sub.ID); err != nil {
		t.Fatal(err)
	}
	if err := repository.StampSessionTaughtBy(e.db, manual.ID); err != nil {
		t.Fatal(err)
	}
	wantTaughtBy(t, "ghi lại sau khi đổi người chính", e.taughtBy(manual), &primary)
	// Buổi đã dạy chưa ghi thì lúc đổi người chính được ghi cho người chính cũ.
	wantTaughtBy(t, "buổi hoàn tất chưa ghi, đổi người chính", e.taughtBy(topicOnly), &primary)
}

func TestOrgTimesheet_BuoiCuChuaGhiVaTaughtByKhongConTaiKhoan(t *testing.T) {
	e := newOrgTimesheetEnv(t)
	ctx := context.Background()
	primary, other := e.member(e.orgA), e.member(e.orgA)
	c := e.classWith(&e.orgA, primary)
	old := e.session(c, "2026-11-03", "08:00", "09:00", model.SessionCompleted, nil)
	dangling := e.session(c, "2026-11-10", "08:00", "09:00", model.SessionCompleted, nil)
	explicit := e.session(c, "2026-11-17", "08:00", "09:00", model.SessionCompleted, nil)
	// taught_by trỏ id không còn tài khoản (cột không có khoá ngoại): bỏ qua, tính cho người chính hiện tại.
	if err := e.db.Model(&model.ClassSession{}).Where("id = ?", dangling.ID).Update("taught_by", uuid.New()).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.db.Model(&model.ClassSession{}).Where("id = ?", explicit.ID).Update("taught_by", other.ID).Error; err != nil {
		t.Fatal(err)
	}
	wantTaughtBy(t, "buổi cũ", e.taughtBy(old), nil)

	m, err := e.timesheetSvc(orgTsNow).Generate(ctx, e.actor(e.a["owner"]), e.orgA.ID, orgTsMonth)
	orgNoErr(t, "Generate", err)
	by := tsByTeacher(m)
	if by[primary.ID].SessionsCount != 2 || by[other.ID].SessionsCount != 1 {
		t.Errorf("buổi cũ + id không còn -> người chính (2), buổi ghi rõ -> người đó (1): %+v", m.Items)
	}
	if by[other.ID].SubstituteSessions != 0 {
		t.Errorf("người được ghi taught_by không phải người dạy thay: %+v", by[other.ID])
	}
}

func TestOrgTimesheet_KhoaThangGiuDongDaDuyet(t *testing.T) {
	e := newOrgTimesheetEnv(t)
	d := e.seedTimesheet()
	svc := e.timesheetSvc(orgTsNow)
	ctx := context.Background()
	owner := e.actor(e.a["owner"])

	_, err := svc.Generate(ctx, owner, e.orgA.ID, orgTsMonth)
	orgNoErr(t, "Generate", err)
	_, err = svc.Confirm(ctx, e.actor(d.t1), e.orgA.ID, orgTsMonth)
	orgNoErr(t, "T1 xác nhận", err)
	approved, err := svc.Approve(ctx, owner, e.orgA.ID, d.t1.ID, orgTsMonth)
	orgNoErr(t, "Approve T1", err)

	// Dữ liệu đổi sau khi duyệt: dòng đã duyệt của T1 giữ nguyên khi khoá; T2 (chưa duyệt) được sinh lại rồi duyệt nốt.
	e.session(d.class1, "2026-11-25", "08:00", "09:00", model.SessionCompleted, nil)
	e.session(d.class2, "2026-11-26", "08:00", "09:00", model.SessionCompleted, nil)
	locked, err := svc.LockMonth(ctx, owner, e.orgA.ID, orgTsMonth)
	orgNoErr(t, "LockMonth", err)
	by := tsByTeacher(locked)
	t1 := by[d.t1.ID]
	wantCounts(t, "T1 giữ số liệu đã duyệt", t1, orgTimesheetExpect["t1"])
	if t1.Status != model.OrgTimesheetApproved || t1.ApprovedAt == nil || !t1.ApprovedAt.Equal(*approved.ApprovedAt) || t1.ConfirmedAt == nil {
		t.Errorf("dòng đã duyệt không được về nháp hay bị duyệt đè: %+v", t1)
	}
	t2 := by[d.t2.ID]
	want := orgTimesheetExpect["t2"]
	want.Sessions, want.Minutes = want.Sessions+1, want.Minutes+60
	wantCounts(t, "T2 sinh lại trước khi khoá", t2, want)
	if t2.Status != model.OrgTimesheetApproved {
		t.Errorf("khoá tháng duyệt nốt dòng chưa duyệt: %+v", t2)
	}
}

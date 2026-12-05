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
	"time"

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
	e.session(c, "2026-11-19", "08:00", "09:30", model.SessionScheduled, nil) // quá giờ nhưng status còn scheduled: nhánh theo giờ

	if err := e.classRepo.SwapPrimaryTeacher(ctx, c.ID, t2.ID); err != nil {
		t.Fatalf("đổi giảng viên chính: %v", err)
	}
	e.session(c, "2026-11-24", "08:00", "09:30", done, nil) // sau khi đổi: người chính mới dạy

	svc := e.timesheetSvc(orgTsNow)
	m, err := svc.Generate(ctx, e.actor(e.a["owner"]), e.orgA.ID, orgTsMonth)
	orgNoErr(t, "Generate", err)
	by := tsByTeacher(m)
	if got := by[t1.ID]; got.SessionsCount != 4 || got.TaughtMinutes != 360 || got.SubstituteSessions != 0 {
		t.Errorf("người chính cũ phải giữ 4 buổi đã dạy (kể cả buổi quá giờ còn scheduled), không bị tính là dạy thay: %+v", got)
	}
	if got := by[t2.ID]; got.SessionsCount != 1 || got.TaughtMinutes != 90 {
		t.Errorf("người chính mới chỉ có buổi sau khi đổi: %+v", got)
	}
	items, err := svc.Sessions(ctx, e.actor(e.a["owner"]), e.orgA.ID, t1.ID, orgTsMonth)
	orgNoErr(t, "Sessions người chính cũ", err)
	if len(items) != 4 {
		t.Errorf("danh sách đối chiếu của người chính cũ: %d buổi, muốn 4", len(items))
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
	subLive := withLive(subAndHost, host)
	cancelledSession := e.session(c, "2026-11-06", "08:00", "09:00", cancelled, nil)

	// Chốt buổi theo phiên live: người dạy thay > host. Buổi đã huỷ không bao giờ được ghi.
	if err := repository.StampSessionTaughtByLive(e.db, liveHost.ID); err != nil {
		t.Fatal(err)
	}
	if err := repository.StampSessionTaughtByLive(e.db, subLive.ID); err != nil {
		t.Fatal(err)
	}
	wantTaughtBy(t, "buổi có host", e.taughtBy(hostOnly), &host)
	wantTaughtBy(t, "buổi có người dạy thay và host", e.taughtBy(subAndHost), &sub)
	if err := repository.StampEndedSessionTaughtBy(e.db, cancelledSession.ID); err != nil {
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
	if err := repository.StampEndedSessionTaughtBy(e.db, manual.ID); err != nil {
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

// Gỡ giảng viên chính duy nhất rồi gán người khác làm chính: buổi đã dạy chưa ghi (kể cả quá giờ mà status còn scheduled) vẫn
// tính cho người bị gỡ. Bỏ bước ghi trong RemoveTeacher thì ca này ĐỎ (người cũ về 0, người mới nhận hết).
func TestOrgTimesheet_GoGiangVienChinhDuyNhatKhongMatCong(t *testing.T) {
	e := newOrgTimesheetEnv(t)
	ctx := context.Background()
	a, b := e.member(e.orgA), e.member(e.orgA)
	c := e.classWith(&e.orgA, a)
	e.session(c, "2026-11-03", "08:00", "09:30", model.SessionScheduled, nil)
	e.session(c, "2026-11-10", "08:00", "09:30", model.SessionScheduled, nil)
	if err := e.classRepo.RemoveTeacher(ctx, c.ID, a.ID); err != nil {
		t.Fatalf("gỡ giảng viên chính: %v", err)
	}
	mustCreate(t, e.db, &model.TeacherClass{TeacherID: b.ID, ClassID: c.ID, Role: "primary"})
	e.session(c, "2026-11-24", "08:00", "09:30", model.SessionScheduled, nil)

	m, err := e.timesheetSvc(orgTsNow).Generate(ctx, e.actor(e.a["owner"]), e.orgA.ID, orgTsMonth)
	orgNoErr(t, "Generate", err)
	by := tsByTeacher(m)
	if by[a.ID].SessionsCount != 2 || by[b.ID].SessionsCount != 1 {
		t.Errorf("người bị gỡ giữ 2 buổi đã dạy, người chính mới chỉ có buổi sau: %+v", m.Items)
	}
	// Gỡ trợ giảng không ghi gì.
	c2 := e.classWith(&e.orgA, a)
	e.addAssistant(c2, b)
	s2 := e.session(c2, "2026-11-03", "08:00", "09:00", model.SessionScheduled, nil)
	if err := e.classRepo.RemoveTeacher(ctx, c2.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	wantTaughtBy(t, "gỡ trợ giảng không ghi người dạy", e.taughtBy(s2), nil)
}

// Chốt tay chỉ ghi khi buổi đã qua giờ kết thúc, đưa về scheduled thì xoá, và người dạy thay duyệt sau khi PUT in_progress vẫn
// nhận công (không bị người chính được ghi từ trước chặn).
func TestOrgTimesheet_ChotTayVaDayThayDuyetSau(t *testing.T) {
	e := newOrgTimesheetEnv(t)
	ctx := context.Background()
	primary, sub := e.member(e.orgA), e.member(e.orgA)
	c := e.classWith(&e.orgA, primary)
	scheduleRepo := repository.NewScheduleRepository(e.db)
	leaveRepo := repository.NewTeacherLeaveRequestRepository(e.db)
	setStatus := func(s *model.ClassSession, st model.ClassSessionStatus) {
		t.Helper()
		s.Status = st
		if err := scheduleRepo.UpdateSession(ctx, s, "status"); err != nil {
			t.Fatal(err)
		}
	}

	future := e.session(c, "2099-01-05", "08:00", "09:00", model.SessionScheduled, nil)
	setStatus(&future, model.SessionInProgress)
	wantTaughtBy(t, "PUT in_progress buổi tương lai", e.taughtBy(future), nil)
	setStatus(&future, model.SessionCompleted)
	wantTaughtBy(t, "chốt completed buổi chưa qua giờ", e.taughtBy(future), nil)
	// Có người đã được ghi rồi mới đưa về scheduled: phải xoá.
	if err := e.db.Model(&model.ClassSession{}).Where("id = ?", future.ID).Update("taught_by", primary.ID).Error; err != nil {
		t.Fatal(err)
	}
	setStatus(&future, model.SessionScheduled)
	wantTaughtBy(t, "đưa về scheduled", e.taughtBy(future), nil)

	// Người dạy thay duyệt sau PUT in_progress: được tính khi buổi qua giờ và chốt.
	sess := e.session(c, "2026-11-12", "08:00", "09:00", model.SessionScheduled, nil)
	// Ghi sẵn người chính rồi duyệt dạy thay khi buổi chưa qua giờ: SetSessionSubstitute phải xoá ghi cũ.
	if err := e.db.Model(&model.ClassSession{}).Where("id = ?", future.ID).Update("taught_by", primary.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := leaveRepo.SetSessionSubstitute(ctx, future.ID, &sub.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	wantTaughtBy(t, "duyệt dạy thay khi buổi chưa qua giờ xoá ghi cũ", e.taughtBy(future), nil)
	// Buổi đã qua giờ thì giữ người đã được ghi.
	if err := e.db.Model(&model.ClassSession{}).Where("id = ?", sess.ID).Update("taught_by", primary.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := leaveRepo.SetSessionSubstitute(ctx, sess.ID, &sub.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	wantTaughtBy(t, "buổi đã qua giờ giữ người đã dạy", e.taughtBy(sess), &primary)

	// Đường đi đầy đủ: PUT in_progress, rồi duyệt dạy thay, rồi buổi qua giờ và chốt -> người dạy thay nhận công.
	later := e.session(c, "2026-11-14", "08:00", "09:00", model.SessionScheduled, nil)
	setStatus(&later, model.SessionInProgress)
	if err := leaveRepo.SetSessionSubstitute(ctx, later.ID, &sub.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	setStatus(&later, model.SessionCompleted)
	wantTaughtBy(t, "người dạy thay duyệt sau PUT in_progress", e.taughtBy(later), &sub)
}

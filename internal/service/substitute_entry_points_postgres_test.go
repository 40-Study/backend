package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// Người dạy thay xem được lớp (chỉ đọc) khi một buổi chưa huỷ của họ đang trong cửa sổ truy cập; huỷ buổi, ngoài cửa sổ hay
// người khác thì 404 như người ngoài.
func TestSubstitute_CanOpenClassReadOnlyWhileSessionActive(t *testing.T) {
	e := newTeacherScheduleEnv(t)
	ctx := context.Background()
	classes := e.s4ClassEnv.svc

	if _, err := classes.GetClassByID(ctx, e.class.ID, e.substitute.ID, false); !errors.Is(err, ErrClassNotFound) {
		t.Fatalf("chưa được chỉ định dạy thay: err=%v, muốn ErrClassNotFound", err)
	}
	// Buổi cách xa hai phía (trước hết hạn bổ sung, sau mốc mở cửa sổ) không cấp gì.
	e.session(t, ictDateOffset(-6), "08:00", "09:00", &e.substitute)
	e.session(t, ictDateOffset(6), "08:00", "09:00", &e.substitute)
	if _, err := classes.GetClassByID(ctx, e.class.ID, e.substitute.ID, false); !errors.Is(err, ErrClassNotFound) {
		t.Fatalf("buổi ngoài cửa sổ: err=%v, muốn ErrClassNotFound", err)
	}
	sess := e.session(t, ictDateOffset(0), "00:00", "23:59", &e.substitute) // cả ngày hôm nay: luôn trong cửa sổ
	got, err := classes.GetClassByID(ctx, e.class.ID, e.substitute.ID, false)
	if err != nil {
		t.Fatalf("người dạy thay mở lớp: %v", err)
	}
	if got.CanManage || got.CanAssignTeachers {
		t.Errorf("người dạy thay chỉ được đọc: can_manage=%v can_assign_teachers=%v", got.CanManage, got.CanAssignTeachers)
	}
	if _, err := classes.GetClassByID(ctx, e.class.ID, e.stranger.ID, false); !errors.Is(err, ErrClassNotFound) {
		t.Errorf("giảng viên lạ: err=%v, muốn ErrClassNotFound", err)
	}
	// Không được thêm vào teacher_classes.
	if e.isTeacherOf(t, e.substitute) {
		t.Errorf("người dạy thay không được thành giảng viên của lớp")
	}
	if err := e.f.db.Model(&model.ClassSession{}).Where("id = ?", sess.ID).Update("status", model.SessionCancelled).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := classes.GetClassByID(ctx, e.class.ID, e.substitute.ID, false); !errors.Is(err, ErrClassNotFound) {
		t.Errorf("buổi đã huỷ: err=%v, muốn ErrClassNotFound", err)
	}
	// Buổi huỷ cũng đóng luôn đọc buổi và điểm danh của người dạy thay.
	if _, err := e.svc.GetSessionByID(ctx, sess.ID, e.substitute.ID, false); !errors.Is(err, ErrNotClassMember) && !errors.Is(err, ErrClassNotFound) {
		t.Errorf("đọc buổi đã huỷ: err=%v, muốn bị từ chối như người ngoài", err)
	}
	if _, err := e.svc.GetSessionAttendances(ctx, sess.ID, e.substitute.ID, false); !errors.Is(err, ErrAttendanceReadForbidden) {
		t.Errorf("đọc điểm danh buổi đã huỷ: err=%v, muốn ErrAttendanceReadForbidden", err)
	}
	// Lớp đã xoá mềm: người dạy thay nhận 404 có mã, không phải lỗi chung.
	live := e.session(t, ictDateOffset(0), "00:00", "23:59", &e.substitute)
	if err := e.f.db.Delete(&e.class).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := classes.GetClassByID(ctx, e.class.ID, e.substitute.ID, false); !errors.Is(err, ErrClassNotFound) {
		t.Errorf("lớp đã xoá (buổi %s còn): err=%v, muốn ErrClassNotFound", live.ID, err)
	}
}

// viewer.can_mark_attendance khớp thao tác ghi: lớp đã lưu trữ chỉ đọc nên không còn quyền ghi.
func TestTeacherSchedule_ViewerCannotMarkInArchivedClass(t *testing.T) {
	e := newTeacherScheduleEnv(t)
	ctx := context.Background()
	sess := e.session(t, ictDateOffset(-1), "08:00", "09:00", nil)
	got, err := e.svc.GetSessionByID(ctx, sess.ID, e.coTeacher.ID, false)
	if err != nil || got.Viewer == nil || !got.Viewer.CanMarkAttendance {
		t.Fatalf("lớp đang mở: viewer=%+v err=%v, muốn ghi được", got, err)
	}
	if err := e.f.db.Model(&model.Class{}).Where("id = ?", e.class.ID).Update("status", "archived").Error; err != nil {
		t.Fatal(err)
	}
	got, err = e.svc.GetSessionByID(ctx, sess.ID, e.coTeacher.ID, false)
	if err != nil || got.Viewer == nil || !got.Viewer.CanReadAttendance || got.Viewer.CanMarkAttendance {
		t.Errorf("lớp lưu trữ: viewer=%+v err=%v, muốn đọc được nhưng không ghi được", got, err)
	}
	in := dto.MarkAttendanceDTO{StudentID: e.student.ID.String(), Status: "present"}
	if _, err := e.svc.MarkAttendance(ctx, sess.ID, in, e.coTeacher.ID, false); !errors.Is(err, ErrClassArchived) {
		t.Errorf("ghi vào lớp lưu trữ: err=%v, muốn ErrClassArchived", err)
	}
}

// Người dạy thay vào phòng livestream của đúng buổi được chỉ định với vai giảng viên và điều hành phòng đó (host của riêng
// buổi này); buổi khác của lớp, buổi ngoài cửa sổ hay đã huỷ thì không.
func TestSubstitute_JoinsAndRunsLivestreamOfOwnSession(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	sub := f.extraUser("sub")
	live, other := f.session(model.LivestreamStatusLive, 0, 100, false), f.session(model.LivestreamStatusLive, 0, 100, false)
	cs := f.substituteSession(t, sub, ictDateOffset(0), "00:00", "23:59", &live)

	if _, err := f.svc.Join(ctx, other.ID, sub.ID, false, dto.JoinLivestreamDTO{}); !errors.Is(err, ErrNotSessionMember) {
		t.Errorf("buổi live khác của lớp: err=%v, muốn ErrNotSessionMember", err)
	}
	p, err := f.svc.Join(ctx, live.ID, sub.ID, false, dto.JoinLivestreamDTO{})
	if err != nil {
		t.Fatalf("người dạy thay vào phòng: %v", err)
	}
	if p.Role != string(model.ParticipantRoleTeacher) {
		t.Errorf("vai = %q, muốn teacher", p.Role)
	}
	if n := len(f.lk.tokens); n != 1 || !f.lk.tokens[0].IsHost {
		t.Errorf("token của người dạy thay: %+v, muốn đúng 1 token IsHost (host của buổi mình)", f.lk.tokens)
	}
	if err := f.svc.EnsureSessionMember(ctx, live.ID, sub.ID); err != nil {
		t.Errorf("EnsureSessionMember phiên của buổi mình: %v", err)
	}
	if err := f.svc.EnsureSessionManage(ctx, live.ID, sub.ID); err != nil {
		t.Errorf("EnsureSessionManage phiên của buổi mình: %v", err)
	}
	// Phiên khác của cùng lớp: không vào, không điều hành, không kiểm duyệt.
	if err := f.svc.EnsureSessionMember(ctx, other.ID, sub.ID); !errors.Is(err, ErrNotSessionMember) {
		t.Errorf("EnsureSessionMember phiên khác: err=%v, muốn ErrNotSessionMember", err)
	}
	if err := f.svc.EnsureSessionManage(ctx, other.ID, sub.ID); err == nil {
		t.Errorf("người dạy thay không được điều hành phiên khác của lớp")
	}
	if _, err := f.svc.End(ctx, sub.ID, false, other.ID); err == nil {
		t.Errorf("người dạy thay kết thúc được phiên khác của lớp")
	}
	// Không vượt quá quyền host: không sửa/xoá bản ghi phiên.
	title := "Đổi tên bởi người dạy thay"
	if _, err := f.svc.Update(ctx, sub.ID, false, live.ID, dto.UpdateLivestreamDTO{Title: &title}); err == nil {
		t.Errorf("người dạy thay không được sửa phiên")
	}
	if err := f.svc.Delete(ctx, sub.ID, false, live.ID); err == nil {
		t.Errorf("người dạy thay không được xoá phiên")
	}
	// Giảng viên lớp thật vẫn là host phòng.
	if _, err := f.svc.Join(ctx, live.ID, f.teacher, false, dto.JoinLivestreamDTO{}); err != nil || !f.lk.tokens[len(f.lk.tokens)-1].IsHost {
		t.Errorf("giảng viên lớp mất quyền quản trị phòng: err=%v tokens=%+v", err, f.lk.tokens)
	}
	// Điều hành: kết thúc phiên đang live của buổi mình.
	if _, err := f.svc.End(ctx, sub.ID, false, live.ID); err != nil {
		t.Errorf("người dạy thay kết thúc phiên của buổi mình: %v", err)
	}
	// Buổi huỷ: mất mọi quyền.
	if err := f.db.Model(&model.ClassSession{}).Where("id = ?", cs.ID).Update("status", model.SessionCancelled).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.resolveJoinRole(ctx, sub.ID, &live); !errors.Is(err, ErrNotSessionMember) {
		t.Errorf("buổi đã huỷ: err=%v, muốn ErrNotSessionMember", err)
	}
	if err := f.svc.EnsureSessionManage(ctx, live.ID, sub.ID); err == nil {
		t.Errorf("buổi đã huỷ: người dạy thay vẫn điều hành được phiên")
	}
}

// Người dạy thay bắt đầu được phiên của buổi mình trong khung vào sớm của host (30 phút trước giờ hẹn); sớm hơn thì 409,
// phiên khác của lớp hay buổi ngoài cửa sổ thì bị từ chối như người ngoài.
func TestSubstitute_StartsOwnLivestreamWithinStartWindow(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	sub := f.extraUser("sub")
	soon := f.session(model.LivestreamStatusScheduled, 10*time.Minute, 100, false)
	later := f.session(model.LivestreamStatusScheduled, 3*time.Hour, 100, false)
	outside := f.session(model.LivestreamStatusScheduled, 10*time.Minute, 100, false)
	unassigned := f.session(model.LivestreamStatusScheduled, 10*time.Minute, 100, false)
	f.substituteSession(t, sub, ictDateOffset(0), "00:00", "23:59", &soon)
	f.substituteSession(t, sub, ictDateOffset(0), "00:00", "23:59", &later)
	f.substituteSession(t, sub, ictDateOffset(-6), "08:00", "09:00", &outside)

	if _, err := f.svc.Start(ctx, sub.ID, false, later.ID); !errors.Is(err, ErrLivestreamStateConflict) {
		t.Errorf("bắt đầu sớm hơn khung vào sớm: err=%v, muốn ErrLivestreamStateConflict", err)
	}
	for name, id := range map[string]uuid.UUID{"buổi ngoài cửa sổ": outside.ID, "phiên không gán": unassigned.ID} {
		if _, err := f.svc.Start(ctx, sub.ID, false, id); err == nil {
			t.Errorf("%s: người dạy thay bắt đầu được phiên", name)
		}
	}
	// Phiên không có giờ hẹn: lấy giờ bắt đầu của buổi học thay cho giờ hẹn, không để cửa sổ 24 giờ của buổi thành quyền bắt đầu sớm.
	unscheduledSoon := f.session(model.LivestreamStatusScheduled, 0, 100, false)
	unscheduledLater := f.session(model.LivestreamStatusScheduled, 0, 100, false)
	if err := f.db.Model(&model.LivestreamSession{}).Where("id IN ?", []uuid.UUID{unscheduledSoon.ID, unscheduledLater.ID}).Update("scheduled_at", nil).Error; err != nil {
		t.Fatal(err)
	}
	f.substituteSession(t, sub, ictDateOffset(0), "00:00", "23:59", &unscheduledSoon)
	// Buổi bắt đầu sau 3 giờ: cửa sổ truy cập 24 giờ đã mở nhưng chưa tới khung vào sớm 15 phút. Tính từ giờ hiện tại
	// (không cố định "00:00 ngày mai") để test không đổi kết quả khi chạy gần nửa đêm giờ VN.
	laterDay, laterStart, laterEnd := ictSlotFromNow(3 * time.Hour)
	f.substituteSession(t, sub, laterDay, laterStart, laterEnd, &unscheduledLater)
	if _, err := f.svc.Start(ctx, sub.ID, false, unscheduledLater.ID); !errors.Is(err, ErrLivestreamStateConflict) {
		t.Errorf("phiên không giờ hẹn, buổi ngày mai: err=%v, muốn ErrLivestreamStateConflict", err)
	}
	if _, err := f.svc.Start(ctx, sub.ID, false, unscheduledSoon.ID); err != nil {
		t.Errorf("phiên không giờ hẹn, buổi hôm nay đã bắt đầu: %v", err)
	}
	started, err := f.svc.Start(ctx, sub.ID, false, soon.ID)
	if err != nil {
		t.Fatalf("người dạy thay bắt đầu phiên của buổi mình: %v", err)
	}
	if started.Status != model.LivestreamStatusLive || started.HostID != f.host {
		t.Errorf("sau khi bắt đầu: status=%s host=%s, muốn live và host không đổi", started.Status, started.HostID)
	}
	if _, err := f.svc.Start(ctx, f.extraUser("stranger").ID, false, unassigned.ID); err == nil {
		t.Errorf("người ngoài bắt đầu được phiên")
	}
}

// Cửa sổ truy cập của người dạy thay: 24 giờ trước giờ bắt đầu tới 48 giờ sau giờ kết thúc (giờ Việt Nam), buổi huỷ không cấp gì.
func TestSubstituteWindowOpen_Boundaries(t *testing.T) {
	day := time.Date(2031, 3, 3, 0, 0, 0, 0, time.UTC)
	sess := &model.ClassSession{Date: day, StartTime: "19:00", EndTime: "21:00", Status: model.SessionScheduled}
	at := func(d, h, m int) time.Time { return time.Date(2031, 3, d, h, m, 0, 0, sessionDayZone) }
	cases := []struct {
		name string
		now  time.Time
		want bool
	}{
		{"trước mốc mở cửa sổ một phút", at(2, 18, 59), false},
		{"đúng mốc mở cửa sổ (24 giờ trước giờ bắt đầu)", at(2, 19, 0), true},
		{"đang diễn ra", at(3, 20, 0), true},
		{"sau khi kết thúc", at(4, 20, 0), true},
		{"một phút trước hết hạn bổ sung (48 giờ sau giờ kết thúc)", at(5, 20, 59), true},
		{"đúng lúc hết hạn bổ sung", at(5, 21, 0), false},
		{"nhiều ngày sau", at(10, 12, 0), false},
		{"UTC quy về ICT: 12:30 UTC = 19:30 ICT", time.Date(2031, 3, 3, 12, 30, 0, 0, time.UTC), true},
	}
	for _, c := range cases {
		if got := substituteWindowOpen(sess, c.now); got != c.want {
			t.Errorf("%s: open=%v, muốn %v", c.name, got, c.want)
		}
	}
	cancelled := *sess
	cancelled.Status = model.SessionCancelled
	if substituteWindowOpen(&cancelled, at(3, 20, 0)) {
		t.Errorf("buổi đã huỷ không được cấp cửa sổ")
	}
	bad := &model.ClassSession{Date: day, StartTime: "xx", EndTime: "yy", Status: model.SessionScheduled}
	if substituteWindowOpen(bad, at(3, 12, 0)) {
		t.Errorf("giờ hỏng không được cấp cửa sổ (đóng khi lỗi)")
	}
}

func (f *liveRoomFixture) extraUser(tag string) model.User {
	f.t.Helper()
	s := uuid.NewString()
	u := model.User{Email: tag + "-" + s + "@40study.test", PasswordHash: "x", UserName: tag + "-" + s[:8]}
	mustCreate(f.t, f.db, &u)
	return u
}

// substituteSession: buổi học của lớp trong fixture do sub dạy thay, gắn với phiên live ls.
func (f *liveRoomFixture) substituteSession(t *testing.T, sub model.User, day time.Time, start, end string, ls *model.LivestreamSession) model.ClassSession {
	t.Helper()
	var n int64
	f.db.Model(&model.ClassSession{}).Where("class_id = ?", f.classID).Count(&n)
	cs := model.ClassSession{ClassID: f.classID, SessionNumber: int(n) + 1, Date: day, StartTime: model.TimeOfDay(start), EndTime: model.TimeOfDay(end),
		Status: model.SessionScheduled, SubstituteTeacherID: &sub.ID, LivestreamSessionID: &ls.ID}
	mustCreate(t, f.db, &cs)
	return cs
}

// ictSlotFromNow trả ngày (UTC 00:00 như ictDateOffset) và giờ bắt đầu/kết thúc "HH:MM" theo giờ VN của một buổi bắt
// đầu sau `in` kể từ bây giờ, dài tối đa 30 phút và không vượt quá 23:59 của ngày đó.
func ictSlotFromNow(in time.Duration) (time.Time, string, string) {
	start := time.Now().In(sessionDayZone).Add(in)
	end := start.Add(30 * time.Minute)
	if end.Day() != start.Day() {
		end = time.Date(start.Year(), start.Month(), start.Day(), 23, 59, 0, 0, sessionDayZone)
	}
	day := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC)
	return day, start.Format("15:04"), end.Format("15:04")
}

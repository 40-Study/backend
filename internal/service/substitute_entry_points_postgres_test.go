package service

import (
	"context"
	"errors"
	"testing"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// Người dạy thay xem được lớp (chỉ đọc) khi còn một buổi chưa huỷ; huỷ buổi hoặc người khác thì 404 như người ngoài.
func TestSubstitute_CanOpenClassReadOnlyWhileSessionActive(t *testing.T) {
	e := newTeacherScheduleEnv(t)
	ctx := context.Background()
	classes := e.s4ClassEnv.svc

	if _, err := classes.GetClassByID(ctx, e.class.ID, e.substitute.ID, false); !errors.Is(err, ErrClassNotFound) {
		t.Fatalf("chưa được chỉ định dạy thay: err=%v, muốn ErrClassNotFound", err)
	}
	sess := e.session(t, ictDateOffset(2), "08:00", "09:00", &e.substitute)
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
	live := e.session(t, ictDateOffset(3), "08:00", "09:00", &e.substitute)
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

// Người dạy thay vào phòng livestream của đúng buổi được chỉ định với vai giảng viên; buổi khác của lớp thì không.
func TestSubstitute_JoinsLivestreamOfOwnSessionAsTeacher(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	sub := model.User{Email: "sub-" + f.host.String() + "@40study.test", PasswordHash: "x", UserName: "sub-" + f.host.String()[:8]}
	mustCreate(t, f.db, &sub)
	live, other := f.session(model.LivestreamStatusLive, 0, 100, false), f.session(model.LivestreamStatusLive, 0, 100, false)
	cs := model.ClassSession{ClassID: f.classID, SessionNumber: 1, Date: ictDateOffset(0), StartTime: "00:00", EndTime: "23:59",
		Status: model.SessionScheduled, SubstituteTeacherID: &sub.ID, LivestreamSessionID: &live.ID}
	mustCreate(t, f.db, &cs)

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
	// Vai teacher để publish, nhưng KHÔNG có quyền quản trị phòng LiveKit (kick/mute/xoá phòng qua token).
	if n := len(f.lk.tokens); n != 1 || f.lk.tokens[0].IsHost {
		t.Errorf("token của người dạy thay: %+v, muốn đúng 1 token không IsHost", f.lk.tokens)
	}
	// Cùng định nghĩa thành viên cho chat/bảng trắng; phiên live khác của lớp thì không.
	if err := f.svc.EnsureSessionMember(ctx, live.ID, sub.ID); err != nil {
		t.Errorf("EnsureSessionMember phiên của buổi mình: %v", err)
	}
	if err := f.svc.EnsureSessionMember(ctx, other.ID, sub.ID); !errors.Is(err, ErrNotSessionMember) {
		t.Errorf("EnsureSessionMember phiên khác: err=%v, muốn ErrNotSessionMember", err)
	}
	if err := f.svc.EnsureSessionManage(ctx, live.ID, sub.ID); err == nil {
		t.Errorf("người dạy thay không được quản trị phiên")
	}
	// Giảng viên lớp thật vẫn là host phòng.
	if _, err := f.svc.Join(ctx, live.ID, f.teacher, false, dto.JoinLivestreamDTO{}); err != nil || !f.lk.tokens[len(f.lk.tokens)-1].IsHost {
		t.Errorf("giảng viên lớp mất quyền quản trị phòng: err=%v tokens=%+v", err, f.lk.tokens)
	}
	if err := f.db.Model(&model.ClassSession{}).Where("id = ?", cs.ID).Update("status", model.SessionCancelled).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.resolveJoinRole(ctx, sub.ID, &live); !errors.Is(err, ErrNotSessionMember) {
		t.Errorf("buổi đã huỷ: err=%v, muốn ErrNotSessionMember", err)
	}
}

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
	if err := f.db.Model(&model.ClassSession{}).Where("id = ?", cs.ID).Update("status", model.SessionCancelled).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.resolveJoinRole(ctx, sub.ID, &live); !errors.Is(err, ErrNotSessionMember) {
		t.Errorf("buổi đã huỷ: err=%v, muốn ErrNotSessionMember", err)
	}
}

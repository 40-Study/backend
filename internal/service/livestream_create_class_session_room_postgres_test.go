package service

// Tạo nhanh buổi live cho lớp có buổi học sắp diễn ra (Postgres thật): có class_session_id, hoặc không có mà trùng giờ
// buổi học, thì buổi live là phòng của buổi học — một phiên, một phòng, một thông báo "phòng đã mở". Trước thay đổi này,
// live tạo SAU khi job buổi học đã gắn phòng cho buổi (từ T-15) là phiên thứ hai: phần nhận phiên tạo tay trùng giờ trong
// attachLivestream chỉ chạy khi buổi CHƯA có phòng.

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func classLiveCount(t *testing.T, f *liveRoomFixture) int64 {
	t.Helper()
	var n int64
	if err := f.db.Model(&model.LivestreamSession{}).Where("class_id = ?", f.classID).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

func TestCreateLivestream_ClassSessionID_UsesClassSessionRoom_Postgres(t *testing.T) {
	f, rooms := newClassSessionLiveRoomFixture(t)
	f.svc.SetClassSessionRooms(rooms)
	ctx := context.Background()
	cs := classSessionAt(f, 1, "10:10", "11:00", nil)

	live, err := f.svc.Create(ctx, f.teacher, dto.CreateLivestreamDTO{Title: "Live nhanh", ClassID: f.classID.String(),
		ClassSessionID: cs.ID.String(), ScheduledAt: vn(10, 30).Format("2006-01-02T15:04:05Z07:00")})
	if err != nil {
		t.Fatal(err)
	}
	got := reloadClassSession(t, f, cs.ID)
	if got.LivestreamSessionID == nil || *got.LivestreamSessionID != live.ID {
		t.Fatalf("buổi học phải gắn phiên vừa tạo, có %v", got.LivestreamSessionID)
	}
	if !live.ScheduledAt.Equal(vn(10, 10)) || !live.ScheduledEndAt.Equal(vn(11, 0)) {
		t.Fatalf("giờ phiên theo buổi học 10:10-11:00, có %s-%s", live.ScheduledAt, live.ScheduledEndAt)
	}

	// Job buổi học chạy ở T-15: mở đúng phòng đó, không tạo phiên thứ hai, mỗi học viên một thông báo.
	if err := rooms.Sweep(ctx, vn(9, 55)); err != nil {
		t.Fatal(err)
	}
	if err := rooms.Sweep(ctx, vn(9, 56)); err != nil {
		t.Fatal(err)
	}
	if n := classLiveCount(t, f); n != 1 {
		t.Fatalf("một buổi một phòng, có %d phiên", n)
	}
	if s := f.liveRow(live.ID); s.Status != model.LivestreamStatusLive {
		t.Fatalf("job buổi học mở phòng của phiên đã gắn, có %s", s.Status)
	}
	if n := len(roomOpenedNotices(t, f)[f.student]); n != 1 {
		t.Fatalf("học viên nhận đúng một thông báo phòng đã mở, có %d", n)
	}

	// Tạo lại khi buổi đã có phòng: trả phòng đó, không thêm phiên.
	again, err := f.svc.Create(ctx, f.teacher, dto.CreateLivestreamDTO{Title: "Live nhanh lần 2", ClassID: f.classID.String(),
		ClassSessionID: cs.ID.String()})
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != live.ID || classLiveCount(t, f) != 1 {
		t.Fatalf("buổi đã có phòng: trả phòng cũ %s, có %s (%d phiên)", live.ID, again.ID, classLiveCount(t, f))
	}
}

// Không có class_session_id, giờ live trùng buổi học. Buổi học đã có phòng (job chạy trước) -> dùng phòng đó; chưa có ->
// phiên mới gắn vào buổi. Live không trùng buổi nào vẫn là buổi lẻ.
func TestCreateLivestream_OverlapAdoptsClassSession_Postgres(t *testing.T) {
	f, rooms := newClassSessionLiveRoomFixture(t)
	f.svc.SetClassSessionRooms(rooms)
	ctx := context.Background()
	opened := classSessionAt(f, 1, "10:10", "11:00", nil)
	later := classSessionAt(f, 2, "14:00", "15:00", nil)

	if err := rooms.Sweep(ctx, vn(9, 55)); err != nil { // buổi 1 đã có phòng (live) trước khi giảng viên tạo nhanh
		t.Fatal(err)
	}
	roomOf := *reloadClassSession(t, f, opened.ID).LivestreamSessionID
	live, err := f.svc.Create(ctx, f.teacher, dto.CreateLivestreamDTO{Title: "Live trùng buổi 1", ClassID: f.classID.String(),
		ScheduledAt: vn(10, 20).Format("2006-01-02T15:04:05Z07:00"), ScheduledEndAt: vn(11, 20).Format("2006-01-02T15:04:05Z07:00")})
	if err != nil {
		t.Fatal(err)
	}
	if live.ID != roomOf {
		t.Fatalf("trùng giờ buổi đã có phòng: dùng phòng %s, có phiên mới %s", roomOf, live.ID)
	}

	live2, err := f.svc.Create(ctx, f.teacher, dto.CreateLivestreamDTO{Title: "Live trùng buổi 2", ClassID: f.classID.String(),
		ScheduledAt: vn(13, 50).Format("2006-01-02T15:04:05Z07:00")})
	if err != nil {
		t.Fatal(err)
	}
	if got := reloadClassSession(t, f, later.ID).LivestreamSessionID; got == nil || *got != live2.ID {
		t.Fatalf("trùng giờ buổi chưa có phòng: gắn phiên mới vào buổi, có %v", got)
	}

	bare, err := f.svc.Create(ctx, f.teacher, dto.CreateLivestreamDTO{Title: "Live tối", ClassID: f.classID.String(),
		ScheduledAt: vn(19, 0).Format("2006-01-02T15:04:05Z07:00")})
	if err != nil {
		t.Fatal(err)
	}
	if attached, err := rooms.IsAttached(ctx, bare.ID); err != nil || attached {
		t.Fatalf("không trùng buổi nào: buổi lẻ (attached=%v, err=%v)", attached, err)
	}
	if n := classLiveCount(t, f); n != 3 {
		t.Fatalf("3 phiên (buổi 1, buổi 2, buổi lẻ), có %d", n)
	}
}

func TestCreateLivestream_ClassSessionIDValidation_Postgres(t *testing.T) {
	f, rooms := newClassSessionLiveRoomFixture(t)
	f.svc.SetClassSessionRooms(rooms)
	ctx := context.Background()
	otherClass := model.Class{Name: "Lớp khác"}
	mustCreate(t, f.db, &otherClass)
	foreign := model.ClassSession{ClassID: otherClass.ID, SessionNumber: 1, Date: vn(0, 0), StartTime: "10:10", EndTime: "11:00",
		Status: model.SessionScheduled}
	mustCreate(t, f.db, &foreign)

	_, err := f.svc.Create(ctx, f.teacher, dto.CreateLivestreamDTO{Title: "Live sai lớp", ClassID: f.classID.String(), ClassSessionID: foreign.ID.String()})
	if !errors.Is(err, ErrLivestreamInvalidInput) {
		t.Fatalf("buổi của lớp khác: muốn ErrLivestreamInvalidInput, có %v", err)
	}
	_, err = f.svc.Create(ctx, f.teacher, dto.CreateLivestreamDTO{Title: "Live buổi lạ", ClassID: f.classID.String(), ClassSessionID: uuid.NewString()})
	if !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("buổi không tồn tại: muốn ErrSessionNotFound, có %v", err)
	}
	// Không quản lý được lớp thì bị chặn trước khi xét buổi học.
	_, err = f.svc.Create(ctx, f.student, dto.CreateLivestreamDTO{Title: "Live học viên", ClassID: f.classID.String(), ClassSessionID: foreign.ID.String()})
	if err == nil || errors.Is(err, ErrLivestreamInvalidInput) {
		t.Fatalf("học viên tạo live cho lớp: phải bị chặn quyền, có %v", err)
	}
	cancelled := classSessionAt(f, 2, "14:00", "15:00", nil)
	if err := f.db.Model(&model.ClassSession{}).Where("id = ?", cancelled.ID).Update("status", model.SessionCancelled).Error; err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.Create(ctx, f.teacher, dto.CreateLivestreamDTO{Title: "Live buổi huỷ", ClassID: f.classID.String(), ClassSessionID: cancelled.ID.String()})
	if !errors.Is(err, ErrLivestreamStateConflict) {
		t.Fatalf("buổi đã huỷ: muốn ErrLivestreamStateConflict, có %v", err)
	}
	if n := classLiveCount(t, f); n != 0 {
		t.Fatalf("lỗi thì không tạo phiên nào, có %d", n)
	}
}

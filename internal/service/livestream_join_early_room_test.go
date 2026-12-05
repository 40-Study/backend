package service

// Bug "Dạy ngay báo phòng chưa mở nhưng lát sau vẫn vào được": phiên còn "scheduled" (job/Dạy ngay chưa mở được phòng vì
// LiveKit lỗi) vẫn được cấp token trong khung T-15 phút, rồi LiveKit tự tạo phòng với cấu hình mặc định (empty_timeout 300
// giây thay vì 3600 của backend). Sửa: Join cho phiên chưa live tạo phòng chuẩn trước khi cấp token; LiveKit lỗi thì trả lỗi
// đã phân loại, không cấp token.

import (
	"context"
	"errors"
	"syscall"
	"testing"
	"time"

	livekit "github.com/livekit/protocol/livekit"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

type fakeLivekitEarlyRoom struct {
	fakeLivekitHostFields
	created   []dto.CreateRoomDTO
	createErr error
	tokens    int
}

func (f *fakeLivekitEarlyRoom) CreateRoom(_ context.Context, req dto.CreateRoomDTO) (*livekit.Room, error) {
	f.created = append(f.created, req)
	if f.createErr != nil {
		return nil, f.createErr
	}
	return &livekit.Room{Name: req.RoomName}, nil
}

func (f *fakeLivekitEarlyRoom) CreateJoinToken(ctx context.Context, roomName string, req dto.JoinTokenDTO) (string, error) {
	f.tokens++
	return f.fakeLivekitHostFields.CreateJoinToken(ctx, roomName, req)
}

func scheduledInWindow(f hostFieldsFixture) {
	at := time.Now().Add(5 * time.Minute)
	f.session.Status = model.LivestreamStatusScheduled
	f.session.ScheduledAt = &at
	f.session.MaxViewers = 0
}

func TestJoin_PhienChuaLive_TaoPhongChuanTruocKhiCapToken(t *testing.T) {
	lk := &fakeLivekitEarlyRoom{}
	f := newHostFieldsFixture(t, nil, &lk.fakeLivekitHostFields)
	f.svc.livekitSvc = lk
	scheduledInWindow(f)

	res, err := f.svc.Join(context.Background(), f.session.ID, f.studentID, false, dto.JoinLivestreamDTO{})
	if err != nil {
		t.Fatalf("vào sớm trong khung phải được: %v", err)
	}
	if res.Token == "" || lk.tokens != 1 {
		t.Fatalf("phải cấp token sau khi có phòng: %+v", res)
	}
	if len(lk.created) != 1 || lk.created[0].RoomName != f.session.RoomName || lk.created[0].EmptyTimeout != livestreamRoomEmptyTimeout {
		t.Fatalf("phải tạo phòng chuẩn (empty_timeout %d) trước khi cấp token, có %+v", livestreamRoomEmptyTimeout, lk.created)
	}
	if f.session.Status != model.LivestreamStatusScheduled {
		t.Fatal("Join không tự đổi trạng thái phiên")
	}
}

func TestJoin_PhienChuaLive_LiveKitLoi_KhongCapToken(t *testing.T) {
	lk := &fakeLivekitEarlyRoom{createErr: syscall.ECONNREFUSED}
	f := newHostFieldsFixture(t, nil, &lk.fakeLivekitHostFields)
	f.svc.livekitSvc = lk
	scheduledInWindow(f)

	_, err := f.svc.Join(context.Background(), f.session.ID, f.hostID, false, dto.JoinLivestreamDTO{})
	if !errors.Is(err, ErrLivekitUnavailable) {
		t.Fatalf("LiveKit không gọi được: muốn ErrLivekitUnavailable (503), có %v", err)
	}
	if lk.tokens != 0 {
		t.Fatal("không cấp token vào một phòng chưa có")
	}
}

func TestJoin_PhienLive_KhongTaoPhongLai(t *testing.T) {
	lk := &fakeLivekitEarlyRoom{}
	f := newHostFieldsFixture(t, nil, &lk.fakeLivekitHostFields)
	f.svc.livekitSvc = lk

	if _, err := f.svc.Join(context.Background(), f.session.ID, f.studentID, false, dto.JoinLivestreamDTO{}); err != nil {
		t.Fatal(err)
	}
	if len(lk.created) != 0 {
		t.Fatalf("phiên đã live thì phòng đã có, không gọi CreateRoom: %+v", lk.created)
	}
}

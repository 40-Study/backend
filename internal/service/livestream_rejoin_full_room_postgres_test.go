package service

// Phòng live đầy chỉ chặn người MỚI: người đang có mặt (rớt mạng, tải lại trang) vào lại được, host luôn vào được
// phòng của mình. Trước đây kiểm sức chứa chạy trước khi xem người gọi đã ở trong phòng chưa nên học viên rớt mạng
// trong phòng đầy bị SESSION_FULL. Postgres thật.

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func TestLivestreamJoin_PhongDayVanChoNguoiDangCoMatVaHostVaoLai_Postgres(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	join := func(sid, who uuid.UUID) error {
		res, err := f.svc.Join(ctx, sid, who, false, dto.JoinLivestreamDTO{})
		if err == nil && (res == nil || res.Token == "") {
			t.Fatalf("vào được thì phải có token")
		}
		return err
	}

	// Phòng 2 chỗ: host + học viên lấp đầy.
	s := f.session(model.LivestreamStatusLive, -time.Minute, 2, false)
	if err := join(s.ID, f.host); err != nil {
		t.Fatalf("host vào: %v", err)
	}
	if err := join(s.ID, f.student); err != nil {
		t.Fatalf("học viên vào chỗ cuối: %v", err)
	}
	// Người đang có mặt vào lại phòng đầy: được.
	if err := join(s.ID, f.student); err != nil {
		t.Fatalf("học viên đang có mặt vào lại phòng đầy phải được: %v", err)
	}
	if err := join(s.ID, f.host); err != nil {
		t.Fatalf("host vào lại phòng đầy phải được: %v", err)
	}
	// Người mới: vẫn SESSION_FULL.
	err := join(s.ID, f.teacher)
	wantJoinConflict(t, err, JoinCodeSessionFull)

	// Host chưa vào mà phòng đã đầy (1 chỗ, học viên chiếm): host vẫn vào được phòng của mình.
	s2 := f.session(model.LivestreamStatusLive, -time.Minute, 1, false)
	if err := join(s2.ID, f.student); err != nil {
		t.Fatalf("học viên vào phòng 1 chỗ: %v", err)
	}
	if err := join(s2.ID, f.host); err != nil {
		t.Fatalf("host phải vào được phòng của mình dù đầy: %v", err)
	}

	// Đã rời phòng (is_active=false) thì là người mới: phòng đầy chặn.
	s3 := f.session(model.LivestreamStatusLive, -time.Minute, 1, false)
	if err := join(s3.ID, f.student); err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&model.Participant{}).Where("session_id = ? AND user_id = ?", s3.ID, f.student).Update("is_active", false).Error; err != nil {
		t.Fatal(err)
	}
	if err := join(s3.ID, f.teacher); err != nil {
		t.Fatalf("chỗ trống sau khi học viên rời phải vào được: %v", err)
	}
	wantJoinConflict(t, join(s3.ID, f.student), JoinCodeSessionFull)
}

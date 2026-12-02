package service

// Test Postgres thật: lọc GET /livestream theo class_id (vẫn giữ luật quyền và phân trang), và join kiểm thành viên
// TRƯỚC trạng thái phiên để người ngoài luôn nhận 403.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func TestLivestreamListFiltersByClassWithPaging(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	classA := f.classID
	classB := model.Class{Name: "Lớp B " + uuid.NewString()[:8]}
	mustCreate(t, f.db, &classB)
	mustCreate(t, f.db, &model.StudentClass{StudentID: f.student, ClassID: classB.ID, Status: "active"})
	classC := model.Class{Name: "Lớp C " + uuid.NewString()[:8]} // học viên không học lớp này
	mustCreate(t, f.db, &classC)
	inA := map[uuid.UUID]bool{}
	for i := 0; i < 3; i++ {
		inA[f.session(model.LivestreamStatusEnded, -time.Duration(i+1)*time.Hour, 100, false).ID] = true
	}
	at := time.Now().Add(-time.Hour)
	for _, cls := range []uuid.UUID{classB.ID, classC.ID} {
		mustCreate(t, f.db, &model.LivestreamSession{Title: "Buổi lớp khác", HostID: f.host, ClassID: cls,
			RoomName: uuid.NewString(), Status: model.LivestreamStatusEnded, ScheduledAt: &at})
	}

	seen := map[uuid.UUID]bool{}
	for page := 1; page <= 2; page++ {
		out, err := f.svc.GetAll(ctx, f.student, false, page, 2, "ended", nil, nil, &classA)
		if err != nil {
			t.Fatal(err)
		}
		if out.Total != 3 {
			t.Fatalf("trang %d: total=%d, muốn 3 (chỉ lớp A)", page, out.Total)
		}
		for _, s := range out.Data {
			if !inA[s.ID] || seen[s.ID] {
				t.Fatalf("trang %d có buổi ngoài lớp A hoặc lặp: %s", page, s.ID)
			}
			seen[s.ID] = true
		}
	}
	if len(seen) != 3 {
		t.Fatalf("2 trang cỡ 2 phải ra đủ 3 buổi lớp A, nhận %d", len(seen))
	}

	// Lọc vẫn nằm TRONG luật quyền: lớp người gọi không học thì rỗng, không lộ buổi.
	out, err := f.svc.GetAll(ctx, f.student, false, 1, 20, "", nil, nil, &classC.ID)
	if err != nil || out.Total != 0 {
		t.Fatalf("lớp không học phải rỗng: %+v, %v", out, err)
	}
	// Không truyền class_id: như cũ (mọi lớp người gọi thuộc về).
	if all, err := f.svc.GetAll(ctx, f.student, false, 1, 20, "ended", nil, nil, nil); err != nil || all.Total != 4 {
		t.Fatalf("không lọc: muốn 4 buổi (A + B), nhận %+v, %v", all, err)
	}
}

func TestJoinChecksMembershipBeforeSessionState(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	outsider := f.user("Phụ huynh ngoài lớp")
	for _, status := range []model.LivestreamSessionStatus{model.LivestreamStatusEnded, model.LivestreamStatusCancelled, model.LivestreamStatusScheduled} {
		s := f.session(status, 5*time.Hour, 100, false)
		if _, err := f.svc.Join(ctx, s.ID, outsider, false, dto.JoinLivestreamDTO{}); !errors.Is(err, ErrNotSessionMember) {
			t.Fatalf("người ngoài vào buổi %s: muốn 403 NOT_SESSION_MEMBER, nhận %v", status, err)
		}
	}
	// Thành viên vẫn nhận lỗi trạng thái như cũ.
	ended := f.session(model.LivestreamStatusEnded, -2*time.Hour, 100, false)
	_, err := f.svc.Join(ctx, ended.ID, f.student, false, dto.JoinLivestreamDTO{})
	var known *apperr.KnownError
	if !errors.As(err, &known) || known.Code != JoinCodeSessionEnded {
		t.Fatalf("học viên vào buổi đã kết thúc: muốn %s, nhận %v", JoinCodeSessionEnded, err)
	}
}

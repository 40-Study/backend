package service

// Bug "host vào phòng live bị hiện giao diện học sinh": web chỉ biết ai là host qua GET /livestream/:id — gọi đó
// chậm/lỗi (LiveKit treo) là host bị coi như học sinh. Sửa: (1) Join trả kèm host_id/is_host để client xác định host
// ngay; (2) GetByID giới hạn thời gian các lời gọi LiveKit để chi tiết phiên luôn trả về nhanh.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	livekit "github.com/livekit/protocol/livekit"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// fakeParticipantRepoHostFields: thêm Create/UpdateRole cho hai nhánh của Join (người mới / đã từng vào).
type fakeParticipantRepoHostFields struct {
	fakeParticipantRepoJoin
}

func (f *fakeParticipantRepoHostFields) Create(ctx context.Context, p *model.Participant) error {
	p.ID = uuid.New()
	return nil
}

func (f *fakeParticipantRepoHostFields) UpdateRole(ctx context.Context, id uuid.UUID, role model.ParticipantRole) (bool, error) {
	return true, nil
}

// fakeLivekitHostFields: CreateJoinToken trả token giả; GetRoom/ListParticipants có thể chặn (mô phỏng LiveKit treo)
// cho tới khi ctx hết hạn, hoặc trả lỗi.
type fakeLivekitHostFields struct {
	LivekitServiceInterface
	joinReq    dto.JoinTokenDTO
	block      bool // cả hai lời gọi treo tới khi ctx hết hạn
	blockParts bool // chỉ ListParticipants treo
	failErr    error
	room       *livekit.Room
	parts      []*livekit.ParticipantInfo
	// ctxErrs nhận ctx.Err() mà lời gọi bị treo thấy khi được giải phóng (buffer đủ cho 2 lời gọi).
	ctxErrs chan error
}

func (f *fakeLivekitHostFields) waitCtx(ctx context.Context) error {
	<-ctx.Done()
	if f.ctxErrs != nil {
		f.ctxErrs <- ctx.Err()
	}
	return ctx.Err()
}

func (f *fakeLivekitHostFields) CreateJoinToken(ctx context.Context, roomName string, req dto.JoinTokenDTO) (string, error) {
	f.joinReq = req
	return "token-" + req.Identity, nil
}

func (f *fakeLivekitHostFields) GetRoom(ctx context.Context, roomName string) (*livekit.Room, error) {
	if f.block {
		return nil, f.waitCtx(ctx)
	}
	if f.failErr != nil {
		return nil, f.failErr
	}
	return f.room, nil
}

func (f *fakeLivekitHostFields) ListParticipants(ctx context.Context, roomName string) ([]*livekit.ParticipantInfo, error) {
	if f.block || f.blockParts {
		return nil, f.waitCtx(ctx)
	}
	if f.failErr != nil {
		return nil, f.failErr
	}
	return f.parts, nil
}

// fakeAnalyticsRepoHostFields: Join (người mới) tăng total viewers.
type fakeAnalyticsRepoHostFields struct {
	fakeAnalyticsRepoHostTest
}

func (f *fakeAnalyticsRepoHostFields) IncrementTotalViewers(ctx context.Context, sessionID uuid.UUID) error {
	return nil
}

type hostFieldsFixture struct {
	svc       *LivestreamService
	session   *model.LivestreamSession
	hostID    uuid.UUID
	studentID uuid.UUID
}

func newHostFieldsFixture(t *testing.T, existing *model.Participant, lk *fakeLivekitHostFields) hostFieldsFixture {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	hostID := uuid.New()
	classID := uuid.New()
	session := &model.LivestreamSession{
		BaseModel: model.BaseModel{ID: uuid.New()},
		HostID:    hostID,
		ClassID:   classID,
		RoomName:  "room-host-fields",
		Status:    model.LivestreamStatusLive,
	}
	classRepo := &fakeClassRepoJoin{class: &model.Class{BaseModel: model.BaseModel{ID: classID}}, isStudent: true}
	participantRepo := &fakeParticipantRepoHostFields{fakeParticipantRepoJoin{existing: existing}}
	svc := NewLivestreamService(&fakeLivestreamRepoJoin{session: session}, participantRepo, &fakeAnalyticsRepoHostFields{},
		classRepo, &fakeCourseRepoJoin{}, nil, rdb, lk, nil, &config.Config{LivekitURL: "wss://lk.test"})
	return hostFieldsFixture{svc: svc, session: session, hostID: hostID, studentID: uuid.New()}
}

func TestJoin_HostMoi_TraHostIDVaIsHost(t *testing.T) {
	f := newHostFieldsFixture(t, nil, &fakeLivekitHostFields{})

	res, err := f.svc.Join(context.Background(), f.session.ID, f.hostID, false, dto.JoinLivestreamDTO{})
	if err != nil {
		t.Fatalf("khong mong doi loi: %v", err)
	}
	if res.HostID != f.hostID {
		t.Errorf("HostID = %s, mong doi %s", res.HostID, f.hostID)
	}
	if !res.IsHost {
		t.Error("IsHost = false, mong doi true cho chu phong")
	}
	if res.Role != string(model.ParticipantRoleTeacher) {
		t.Errorf("Role = %s, mong doi teacher (giu truong cu)", res.Role)
	}
	if res.Token == "" || res.RoomName != f.session.RoomName || res.ServerURL != "wss://lk.test" {
		t.Errorf("thieu truong cu: token=%q room=%q url=%q", res.Token, res.RoomName, res.ServerURL)
	}
}

func TestJoin_HostVaoLai_TraHostIDVaIsHost(t *testing.T) {
	// Đã từng vào (nhánh existing) — vd host tải lại trang.
	existing := &model.Participant{BaseModel: model.BaseModel{ID: uuid.New()}, Role: model.ParticipantRoleStudent, IsActive: true}
	f := newHostFieldsFixture(t, existing, &fakeLivekitHostFields{})
	existing.SessionID = f.session.ID
	existing.UserID = f.hostID

	res, err := f.svc.Join(context.Background(), f.session.ID, f.hostID, false, dto.JoinLivestreamDTO{})
	if err != nil {
		t.Fatalf("khong mong doi loi: %v", err)
	}
	if res.HostID != f.hostID || !res.IsHost {
		t.Errorf("HostID=%s IsHost=%v, mong doi %s/true", res.HostID, res.IsHost, f.hostID)
	}
	if res.ID != existing.ID {
		t.Errorf("ID = %s, mong doi giu participant cu %s", res.ID, existing.ID)
	}
}

func TestJoin_HocSinh_IsHostFalse_HostIDVanLaChuPhong(t *testing.T) {
	for _, tc := range []struct {
		name     string
		existing bool
	}{{"moi", false}, {"vao lai", true}} {
		t.Run(tc.name, func(t *testing.T) {
			var existing *model.Participant
			if tc.existing {
				existing = &model.Participant{BaseModel: model.BaseModel{ID: uuid.New()}, Role: model.ParticipantRoleStudent, IsActive: true}
			}
			f := newHostFieldsFixture(t, existing, &fakeLivekitHostFields{})

			res, err := f.svc.Join(context.Background(), f.session.ID, f.studentID, false, dto.JoinLivestreamDTO{})
			if err != nil {
				t.Fatalf("khong mong doi loi: %v", err)
			}
			if res.IsHost {
				t.Error("IsHost = true cho hoc sinh")
			}
			if res.HostID != f.hostID {
				t.Errorf("HostID = %s, mong doi chu phong %s", res.HostID, f.hostID)
			}
		})
	}
}

// Admin giám sát nhận role teacher nhưng KHÔNG phải host của phiên.
func TestJoin_AdminGiamSat_IsHostFalse(t *testing.T) {
	f := newHostFieldsFixture(t, nil, &fakeLivekitHostFields{})
	f.svc.classRepo = &fakeClassRepoJoin{class: &model.Class{BaseModel: model.BaseModel{ID: f.session.ClassID}}}

	res, err := f.svc.Join(context.Background(), f.session.ID, uuid.New(), true, dto.JoinLivestreamDTO{})
	if err != nil {
		t.Fatalf("khong mong doi loi: %v", err)
	}
	if res.IsHost || res.HostID != f.hostID {
		t.Errorf("IsHost=%v HostID=%s, mong doi false/%s", res.IsHost, res.HostID, f.hostID)
	}
}

func TestGetByID_LivekitTreo_VanTraChiTietNhanh(t *testing.T) {
	old := livekitDetailTimeout
	livekitDetailTimeout = 50 * time.Millisecond
	t.Cleanup(func() { livekitDetailTimeout = old })

	f := newHostFieldsFixture(t, nil, &fakeLivekitHostFields{block: true})

	start := time.Now()
	detail, err := f.svc.GetByID(context.Background(), f.hostID, false, f.session.ID)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("khong mong doi loi: %v", err)
	}
	if detail == nil || detail.HostID != f.hostID {
		t.Fatalf("chi tiet = %+v, mong doi host_id %s", detail, f.hostID)
	}
	// Hai lời gọi chạy song song dưới cùng một hạn: tổng thời gian ~ một lần timeout, không phải hai.
	if elapsed > 500*time.Millisecond {
		t.Errorf("GetByID mat %v, mong doi bi chan boi timeout LiveKit (~50ms)", elapsed)
	}
	if detail.ActiveParticipants != 0 || len(detail.Participants) != 0 {
		t.Errorf("khong mong doi so lieu LiveKit khi treo: %+v", detail)
	}
}

func TestGetByID_LivekitLoi_VanTraChiTiet(t *testing.T) {
	f := newHostFieldsFixture(t, nil, &fakeLivekitHostFields{failErr: errors.New("livekit down")})

	detail, err := f.svc.GetByID(context.Background(), f.hostID, false, f.session.ID)
	if err != nil {
		t.Fatalf("khong mong doi loi: %v", err)
	}
	if detail.HostID != f.hostID {
		t.Errorf("HostID = %s, mong doi %s", detail.HostID, f.hostID)
	}
}

func TestGetByID_LivekitBinhThuong_DienSoLieuRealtime(t *testing.T) {
	lk := &fakeLivekitHostFields{
		room:  &livekit.Room{NumParticipants: 3, NumPublishers: 1, ActiveRecording: true},
		parts: []*livekit.ParticipantInfo{{Identity: "u1", Name: "A"}, {Identity: "u2", Name: "B"}},
	}
	f := newHostFieldsFixture(t, nil, lk)

	detail, err := f.svc.GetByID(context.Background(), f.hostID, false, f.session.ID)
	if err != nil {
		t.Fatalf("khong mong doi loi: %v", err)
	}
	if detail.ActiveParticipants != 3 || detail.NumPublishers != 1 || !detail.ActiveRecording {
		t.Errorf("so lieu phong sai: %+v", detail)
	}
	if len(detail.Participants) != 2 {
		t.Errorf("so participant = %d, mong doi 2", len(detail.Participants))
	}
}

// Nhánh existing (đã từng vào): admin giám sát và học sinh đều không phải host, host_id vẫn là chủ phòng.
func TestJoin_VaoLai_AdminVaHocSinh_IsHostFalse(t *testing.T) {
	for _, tc := range []struct {
		name    string
		isAdmin bool
		member  bool
	}{{"admin giam sat", true, false}, {"hoc sinh", false, true}} {
		t.Run(tc.name, func(t *testing.T) {
			existing := &model.Participant{BaseModel: model.BaseModel{ID: uuid.New()}, Role: model.ParticipantRoleStudent, IsActive: true}
			f := newHostFieldsFixture(t, existing, &fakeLivekitHostFields{})
			f.svc.classRepo = &fakeClassRepoJoin{class: &model.Class{BaseModel: model.BaseModel{ID: f.session.ClassID}}, isStudent: tc.member}

			res, err := f.svc.Join(context.Background(), f.session.ID, f.studentID, tc.isAdmin, dto.JoinLivestreamDTO{})
			if err != nil {
				t.Fatalf("khong mong doi loi: %v", err)
			}
			if res.ID != existing.ID {
				t.Fatalf("ID = %s, mong doi nhanh existing %s", res.ID, existing.ID)
			}
			if res.IsHost || res.HostID != f.hostID {
				t.Errorf("IsHost=%v HostID=%s, mong doi false/%s", res.IsHost, res.HostID, f.hostID)
			}
		})
	}
}

// GetRoom trả về nhưng ListParticipants treo: vẫn có số liệu phòng, danh sách người tham gia rỗng, trả đúng hạn.
func TestGetByID_ListParticipantsTreo_VanCoSoLieuPhong(t *testing.T) {
	old := livekitDetailTimeout
	livekitDetailTimeout = 50 * time.Millisecond
	t.Cleanup(func() { livekitDetailTimeout = old })

	lk := &fakeLivekitHostFields{
		blockParts: true,
		room:       &livekit.Room{NumParticipants: 4, NumPublishers: 2},
	}
	f := newHostFieldsFixture(t, nil, lk)

	start := time.Now()
	detail, err := f.svc.GetByID(context.Background(), f.hostID, false, f.session.ID)
	if err != nil {
		t.Fatalf("khong mong doi loi: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Errorf("GetByID mat %v, mong doi bi chan boi timeout (~50ms)", elapsed)
	}
	if detail.ActiveParticipants != 4 || detail.NumPublishers != 2 {
		t.Errorf("so lieu phong = %d/%d, mong doi 4/2", detail.ActiveParticipants, detail.NumPublishers)
	}
	if len(detail.Participants) != 0 {
		t.Errorf("participants = %d, mong doi rong khi ListParticipants treo", len(detail.Participants))
	}
}

// Client huỷ request (ctx của caller bị cancel): lời gọi LiveKit nhận đúng context.Canceled và GetByID trả ngay, không
// chờ hết livekitDetailTimeout.
func TestGetByID_CallerHuyCtx_LanTruyenXuongLivekit(t *testing.T) {
	old := livekitDetailTimeout
	livekitDetailTimeout = 5 * time.Second
	t.Cleanup(func() { livekitDetailTimeout = old })

	lk := &fakeLivekitHostFields{block: true, ctxErrs: make(chan error, 2)}
	f := newHostFieldsFixture(t, nil, lk)

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(30*time.Millisecond, cancel)

	start := time.Now()
	if _, err := f.svc.GetByID(ctx, f.hostID, false, f.session.ID); err != nil {
		t.Fatalf("khong mong doi loi: %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("GetByID mat %v sau khi caller huy, mong doi tra ngay", elapsed)
	}
	for i := 0; i < 2; i++ {
		select {
		case got := <-lk.ctxErrs:
			if !errors.Is(got, context.Canceled) {
				t.Errorf("ctx.Err() cua loi goi LiveKit = %v, mong doi context.Canceled", got)
			}
		case <-time.After(time.Second):
			t.Fatal("loi goi LiveKit khong duoc giai phong khi caller huy ctx")
		}
	}
}

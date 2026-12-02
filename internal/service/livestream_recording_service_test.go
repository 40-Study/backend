package service

// Lane BE-LIVE-GAME (C3): ghi hình live với fake Egress (seam EgressClient) + fake store trong bộ nhớ. Luật DB thật
// (partial unique index) có test Postgres riêng: livestream_recording_postgres_test.go.

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

type fakeRecAccess struct {
	session   *model.LivestreamSession
	manageErr error
	viewErr   error
}

func (f *fakeRecAccess) ManageableSession(context.Context, uuid.UUID, bool, uuid.UUID) (*model.LivestreamSession, error) {
	return f.session, f.manageErr
}
func (f *fakeRecAccess) ViewableSession(context.Context, uuid.UUID, bool, uuid.UUID) (*model.LivestreamSession, error) {
	return f.session, f.viewErr
}

// fakeRecStore mô phỏng đúng ràng buộc idx_live_rec_one_open: một phiên chỉ một bản ghi đang mở.
type fakeRecStore struct {
	rows      map[uuid.UUID]*model.LivestreamRecording
	createErr error
}

func newFakeRecStore() *fakeRecStore { return &fakeRecStore{rows: map[uuid.UUID]*model.LivestreamRecording{}} }

func (f *fakeRecStore) Create(_ context.Context, rec *model.LivestreamRecording) error {
	if f.createErr != nil {
		return f.createErr
	}
	for _, r := range f.rows {
		if r.LivestreamSessionID == rec.LivestreamSessionID && r.Status.IsOpen() {
			return gorm.ErrDuplicatedKey
		}
	}
	cp := *rec
	f.rows[rec.ID] = &cp
	return nil
}
func (f *fakeRecStore) FindOpen(_ context.Context, sessionID uuid.UUID) (*model.LivestreamRecording, error) {
	for _, r := range f.rows {
		if r.LivestreamSessionID == sessionID && r.Status.IsOpen() {
			cp := *r
			return &cp, nil
		}
	}
	return nil, nil
}
func (f *fakeRecStore) ListBySession(_ context.Context, sessionID uuid.UUID) ([]model.LivestreamRecording, error) {
	var out []model.LivestreamRecording
	for _, r := range f.rows {
		if r.LivestreamSessionID == sessionID {
			out = append(out, *r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.Before(out[j].StartedAt) })
	return out, nil
}
func (f *fakeRecStore) UpdateIfOpen(_ context.Context, id uuid.UUID, u map[string]interface{}) error {
	r := f.rows[id]
	if r == nil || !r.Status.IsOpen() {
		return nil
	}
	for k, v := range u {
		switch k {
		case "status":
			r.Status = v.(model.LivestreamRecordingStatus)
		case "egress_id":
			s := v.(string)
			r.EgressID = &s
		case "ended_at":
			switch t := v.(type) {
			case time.Time:
				r.EndedAt = &t
			case *time.Time:
				r.EndedAt = t
			}
		case "duration_seconds":
			r.DurationSeconds = v.(*int)
		}
	}
	return nil
}

type fakeEgress struct {
	startErr, stopErr, getErr error
	state                     map[string]*EgressSnapshot
	startedKeys               []string
}

func newFakeEgress() *fakeEgress { return &fakeEgress{state: map[string]*EgressSnapshot{}} }

func (f *fakeEgress) StartRoomCompositeMP4(_ context.Context, _ string, key string) (*EgressSnapshot, error) {
	if f.startErr != nil {
		return nil, f.startErr
	}
	f.startedKeys = append(f.startedKeys, key)
	id := "EG_" + uuid.NewString()[:8]
	f.state[id] = &EgressSnapshot{EgressID: id, Active: true}
	return f.state[id], nil
}
func (f *fakeEgress) Stop(_ context.Context, id string) (*EgressSnapshot, error) {
	if f.stopErr != nil {
		return nil, f.stopErr
	}
	f.state[id] = &EgressSnapshot{EgressID: id} // ENDING: chưa xong
	return f.state[id], nil
}
func (f *fakeEgress) Get(_ context.Context, id string) (*EgressSnapshot, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	if s, ok := f.state[id]; ok {
		return s, nil
	}
	return nil, errors.New("not found")
}
func (f *fakeEgress) finish(id string, failed bool, dur int, ended time.Time) {
	f.state[id] = &EgressSnapshot{EgressID: id, Done: true, Failed: failed, Duration: &dur, EndedAt: &ended}
}

type fakePresigner struct{ calls int }

func (f *fakePresigner) GetPresignedDownloadURL(_ context.Context, bucket, key string, exp time.Duration) (string, error) {
	f.calls++
	if exp != time.Hour {
		return "", errors.New("hạn URL phải 1 giờ")
	}
	return "https://cdn.test/" + bucket + "/" + key + "?sig", nil
}

func newRecFixture(status model.LivestreamSessionStatus) (*LivestreamRecordingService, *fakeRecAccess, *fakeRecStore, *fakeEgress) {
	access := &fakeRecAccess{session: &model.LivestreamSession{RoomName: "room-1", Status: status}}
	access.session.ID = uuid.New()
	store, eg := newFakeRecStore(), newFakeEgress()
	return NewLivestreamRecordingService(access, store, eg, &fakePresigner{}, "videos"), access, store, eg
}

func TestRecording_EgressNotConfigured_503(t *testing.T) {
	access := &fakeRecAccess{session: &model.LivestreamSession{Status: model.LivestreamStatusLive}}
	svc := NewLivestreamRecordingService(access, newFakeRecStore(), nil, nil, "videos")
	if _, err := svc.Start(context.Background(), uuid.New(), false, uuid.New()); !errors.Is(err, ErrRecordingUnavailable) {
		t.Fatalf("start: %v, muốn ErrRecordingUnavailable", err)
	}
	if _, err := svc.Stop(context.Background(), uuid.New(), false, uuid.New()); !errors.Is(err, ErrRecordingUnavailable) {
		t.Fatalf("stop: %v, muốn ErrRecordingUnavailable", err)
	}
	// Danh sách vẫn xem được dù Egress tắt (bản ghi cũ vẫn có trên MinIO).
	if _, err := svc.List(context.Background(), uuid.New(), false, uuid.New()); err != nil {
		t.Fatalf("list: %v", err)
	}
}

func TestRecording_Start_RequiresManagerAndLiveSession(t *testing.T) {
	svc, access, _, eg := newRecFixture(model.LivestreamStatusScheduled)
	ctx := context.Background()
	if _, err := svc.Start(ctx, uuid.New(), false, access.session.ID); !errors.Is(err, ErrLivestreamStateConflict) {
		t.Fatalf("phiên chưa live: %v, muốn ErrLivestreamStateConflict", err)
	}
	access.session.Status = model.LivestreamStatusLive
	access.manageErr = ErrNotClassTeacher
	if _, err := svc.Start(ctx, uuid.New(), false, access.session.ID); !errors.Is(err, ErrNotClassTeacher) {
		t.Fatalf("không phải host/GV: %v", err)
	}
	if len(eg.startedKeys) != 0 {
		t.Fatal("không được gọi Egress khi bị từ chối")
	}
}

func TestRecording_StartTwice_409_ThenStopListPlayback(t *testing.T) {
	svc, access, store, eg := newRecFixture(model.LivestreamStatusLive)
	ctx, sid := context.Background(), access.session.ID
	res, err := svc.Start(ctx, uuid.New(), false, sid)
	if err != nil || res.Status != "active" {
		t.Fatalf("start: %+v %v", res, err)
	}
	if want := "recordings/" + sid.String() + "/" + res.RecordingID.String() + ".mp4"; eg.startedKeys[0] != want {
		t.Fatalf("file key = %s, muốn %s", eg.startedKeys[0], want)
	}
	if !svc.IsActive(ctx, sid) {
		t.Fatal("IsActive phải true khi đang ghi")
	}
	if _, err := svc.Start(ctx, uuid.New(), false, sid); !errors.Is(err, ErrRecordingActive) {
		t.Fatalf("start lần 2: %v, muốn ErrRecordingActive", err)
	}

	stop, err := svc.Stop(ctx, uuid.New(), false, sid)
	if err != nil || stop.Status != "stopping" || stop.RecordingID != res.RecordingID {
		t.Fatalf("stop: %+v %v", stop, err)
	}
	items, _ := svc.List(ctx, uuid.New(), false, sid)
	if len(items) != 1 || items[0].Status != "active" || items[0].PlaybackURL != nil || items[0].EndedAt != nil {
		t.Fatalf("đang chốt file phải hiện active, chưa có URL: %+v", items)
	}

	rec := store.rows[res.RecordingID]
	ended := rec.StartedAt.Add(90 * time.Second)
	eg.finish(*rec.EgressID, false, 88, ended)
	items, _ = svc.List(ctx, uuid.New(), false, sid)
	it := items[0]
	if it.Status != "completed" || it.PlaybackURL == nil || it.DurationSeconds == nil || *it.DurationSeconds != 88 || it.EndedAt == nil || !it.EndedAt.Equal(ended) {
		t.Fatalf("sau khi egress xong: %+v", it)
	}
	if svc.IsActive(ctx, sid) {
		t.Fatal("IsActive phải false sau khi xong")
	}
	// Đã xong thì ghi lại được.
	if _, err := svc.Start(ctx, uuid.New(), false, sid); err != nil {
		t.Fatalf("ghi lần mới sau khi xong: %v", err)
	}
}

func TestRecording_StaleOpenRecordingIsResyncedBeforeConflict(t *testing.T) {
	svc, access, store, eg := newRecFixture(model.LivestreamStatusLive)
	ctx, sid := context.Background(), access.session.ID
	first, _ := svc.Start(ctx, uuid.New(), false, sid)
	// Egress tự chết (phòng đóng) mà DB chưa biết: start mới không được kẹt 409 mãi.
	eg.finish(*store.rows[first.RecordingID].EgressID, true, 0, time.Now())
	if _, err := svc.Start(ctx, uuid.New(), false, sid); err != nil {
		t.Fatalf("start sau egress chết: %v", err)
	}
	if store.rows[first.RecordingID].Status != model.RecordingStatusFailed {
		t.Fatalf("bản ghi cũ = %s, muốn failed", store.rows[first.RecordingID].Status)
	}
}

func TestRecording_ConcurrentReservationAndEgressFailure(t *testing.T) {
	svc, access, store, eg := newRecFixture(model.LivestreamStatusLive)
	ctx, sid := context.Background(), access.session.ID
	store.createErr = gorm.ErrDuplicatedKey // request song song vừa giữ chỗ trước
	if _, err := svc.Start(ctx, uuid.New(), false, sid); !errors.Is(err, ErrRecordingActive) {
		t.Fatalf("thua race giữ chỗ: %v, muốn ErrRecordingActive", err)
	}
	store.createErr = nil
	eg.startErr = errors.New("twirp: connection refused 10.0.0.5:7880")
	_, err := svc.Start(ctx, uuid.New(), false, sid)
	if !errors.Is(err, ErrRecordingUnavailable) {
		t.Fatalf("egress lỗi: %v, muốn ErrRecordingUnavailable", err)
	}
	for _, r := range store.rows {
		if r.Status != model.RecordingStatusFailed {
			t.Fatalf("dòng giữ chỗ phải chốt failed để không khoá phiên, đang %s", r.Status)
		}
	}
}

func TestRecording_StopWithoutOpen_AndStopAfterEgressEnded(t *testing.T) {
	svc, access, store, eg := newRecFixture(model.LivestreamStatusLive)
	ctx, sid := context.Background(), access.session.ID
	if _, err := svc.Stop(ctx, uuid.New(), false, sid); !errors.Is(err, ErrNoOpenRecording) {
		t.Fatalf("stop khi không ghi: %v", err)
	}
	res, _ := svc.Start(ctx, uuid.New(), false, sid)
	id := *store.rows[res.RecordingID].EgressID
	eg.finish(id, false, 30, time.Now())
	eg.stopErr = errors.New("egress already ended")
	stop, err := svc.Stop(ctx, uuid.New(), false, sid)
	if err != nil || stop.Status != "completed" {
		t.Fatalf("stop khi egress đã tự xong phải trả completed: %+v %v", stop, err)
	}
}

func TestRecording_PermissionCheckedBeforeEgressConfig(t *testing.T) {
	access := &fakeRecAccess{session: &model.LivestreamSession{Status: model.LivestreamStatusLive}, manageErr: ErrNotSessionMember}
	svc := NewLivestreamRecordingService(access, newFakeRecStore(), nil, nil, "videos")
	ctx := context.Background()
	if _, err := svc.Start(ctx, uuid.New(), false, uuid.New()); !errors.Is(err, ErrNotSessionMember) {
		t.Fatalf("người lạ + egress tắt khi start: %v, muốn lỗi quyền chứ không phải 503", err)
	}
	if _, err := svc.Stop(ctx, uuid.New(), false, uuid.New()); !errors.Is(err, ErrNotSessionMember) {
		t.Fatalf("người lạ + egress tắt khi stop: %v, muốn lỗi quyền chứ không phải 503", err)
	}
}

func TestRecording_StaleReservationWithoutEgressID(t *testing.T) {
	svc, access, store, _ := newRecFixture(model.LivestreamStatusLive)
	ctx, sid := context.Background(), access.session.ID
	now := time.Now()
	svc.now = func() time.Time { return now }
	reserve := func(age time.Duration) uuid.UUID {
		r := &model.LivestreamRecording{LivestreamSessionID: sid, Status: model.RecordingStatusStarting, StartedAt: now.Add(-age)}
		r.ID = uuid.New()
		store.rows[r.ID] = r
		return r.ID
	}
	// Mới giữ chỗ 30 giây (Start khác đang gọi Egress): vẫn là đang ghi.
	fresh := reserve(30 * time.Second)
	if _, err := svc.Start(ctx, uuid.New(), false, sid); !errors.Is(err, ErrRecordingActive) {
		t.Fatalf("giữ chỗ còn mới: %v, muốn ErrRecordingActive", err)
	}
	// Quá 2 phút chưa có egress_id: tiến trình đã chết, phải mở khoá phiên.
	store.rows[fresh].StartedAt = now.Add(-3 * time.Minute)
	if _, err := svc.Start(ctx, uuid.New(), false, sid); err != nil {
		t.Fatalf("giữ chỗ chết quá hạn vẫn khoá start: %v", err)
	}
	if store.rows[fresh].Status != model.RecordingStatusFailed || store.rows[fresh].EndedAt == nil {
		t.Fatalf("giữ chỗ chết phải chốt failed: %+v", store.rows[fresh])
	}
	// Danh sách cũng hiện failed cho dòng giữ chỗ chết (không treo "active").
	reserve(10 * time.Minute)
	items, _ := svc.List(ctx, uuid.New(), false, sid)
	failed := 0
	for _, it := range items {
		if it.Status == "failed" {
			failed++
		}
	}
	if failed != 2 {
		t.Fatalf("số dòng failed trong danh sách = %d, muốn 2: %+v", failed, items)
	}
}

func TestRecording_ListRequiresViewer(t *testing.T) {
	svc, access, _, _ := newRecFixture(model.LivestreamStatusLive)
	access.viewErr = ErrNotSessionMember
	if _, err := svc.List(context.Background(), uuid.New(), false, access.session.ID); !errors.Is(err, ErrNotSessionMember) {
		t.Fatalf("người lạ xem danh sách: %v", err)
	}
}

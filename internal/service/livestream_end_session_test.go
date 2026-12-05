package service

// Kết thúc buổi học live (bug "GV kết thúc nhưng HS không bị đẩy ra"): End báo session_ended cho cả phòng rồi mới xoá phòng,
// kiểm lỗi xoá phòng (DB vẫn chốt ended, đánh dấu room_close_failed), chốt được phiên scheduled đã tới khung giờ vào phòng,
// và tách 409 thành ERR_LIVE_ALREADY_ENDED / ERR_LIVE_NOT_STARTED. Không cần DB.

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

type endSessionRepo struct {
	r3LivestreamRepo
	endCalls int
}

func (r *endSessionRepo) EndSession(_ context.Context, _ uuid.UUID) error {
	r.endCalls++
	r.session.Status = model.LivestreamStatusEnded
	return nil
}

// endLivekit ghi lại thứ tự gọi LiveKit; deleteErr mô phỏng xoá phòng lỗi.
type endLivekit struct {
	LivekitServiceInterface
	calls     []string
	sent      []dto.SendDataDTO
	deleteErr error
	sendErr   error
}

func (l *endLivekit) SendData(_ context.Context, room string, req dto.SendDataDTO) error {
	l.calls = append(l.calls, "send:"+room)
	l.sent = append(l.sent, req)
	return l.sendErr
}

func (l *endLivekit) DeleteRoom(_ context.Context, room string) error {
	l.calls = append(l.calls, "delete:"+room)
	return l.deleteErr
}

func newEndFixture(status model.LivestreamSessionStatus, scheduledAt *time.Time) (*LivestreamService, *endSessionRepo, *endLivekit, uuid.UUID) {
	host := uuid.New()
	repo := &endSessionRepo{r3LivestreamRepo: r3LivestreamRepo{session: &model.LivestreamSession{
		BaseModel: model.BaseModel{ID: uuid.New()}, HostID: host, ClassID: uuid.New(), RoomName: "room-1", Status: status, ScheduledAt: scheduledAt,
	}}}
	lk := &endLivekit{}
	svc := NewLivestreamService(repo, nil, &fakeAnalyticsRepoHostTest{}, &fakeClassRepoAllowAll{}, nil, nil, nil, lk, nil, nil)
	return svc, repo, lk, host
}

func TestLivestreamEnd_SendsSessionEndedBeforeDeletingRoom(t *testing.T) {
	svc, repo, lk, host := newEndFixture(model.LivestreamStatusLive, nil)
	ended, err := svc.End(context.Background(), host, false, repo.session.ID)
	if err != nil || ended.Status != model.LivestreamStatusEnded || ended.RoomCloseFailed {
		t.Fatalf("kết thúc phiên live: %+v, %v", ended, err)
	}
	if len(lk.calls) != 2 || lk.calls[0] != "send:room-1" || lk.calls[1] != "delete:room-1" {
		t.Fatalf("phải gửi session_ended rồi mới xoá phòng: %v", lk.calls)
	}
	var msg map[string]string
	if lk.sent[0].Topic != LiveTopicSessionEnded || len(lk.sent[0].Identities) != 0 ||
		json.Unmarshal([]byte(lk.sent[0].Data), &msg) != nil || msg["type"] != "session_ended" || msg["session_id"] != repo.session.ID.String() {
		t.Fatalf("gói session_ended sai: %+v", lk.sent[0])
	}
}

func TestLivestreamEnd_DeleteRoomFails_StillEndedButFlagged(t *testing.T) {
	svc, repo, lk, host := newEndFixture(model.LivestreamStatusLive, nil)
	lk.deleteErr = errors.New("dial tcp livekit: connection refused")
	ended, err := svc.End(context.Background(), host, false, repo.session.ID)
	if err != nil || repo.endCalls != 1 || ended.Status != model.LivestreamStatusEnded || !ended.RoomCloseFailed {
		t.Fatalf("xoá phòng lỗi: DB vẫn chốt ended và đánh dấu room_close_failed: %+v, %v", ended, err)
	}
}

func TestLivestreamEnd_RoomNotFoundIsNotAFailure(t *testing.T) {
	now := time.Now()
	svc, repo, lk, host := newEndFixture(model.LivestreamStatusScheduled, &now)
	lk.sendErr = errors.New("twirp error not_found: requested room does not exist")
	lk.deleteErr = errors.New("twirp error not_found: requested room does not exist")
	ended, err := svc.End(context.Background(), host, false, repo.session.ID)
	if err != nil || ended.Status != model.LivestreamStatusEnded || ended.RoomCloseFailed {
		t.Fatalf("phiên scheduled đã tới giờ (phòng chưa mở) phải kết thúc được, không cảnh báo: %+v, %v", ended, err)
	}
}

func TestLivestreamEnd_ConflictCodes(t *testing.T) {
	tooEarly := time.Now().Add(time.Hour)
	cases := []struct {
		name   string
		status model.LivestreamSessionStatus
		at     *time.Time
		want   error
		code   string
	}{
		{"đã kết thúc", model.LivestreamStatusEnded, nil, ErrLivestreamAlreadyEnded, LiveCodeAlreadyEnded},
		{"đã huỷ", model.LivestreamStatusCancelled, nil, ErrLivestreamAlreadyEnded, LiveCodeAlreadyEnded},
		{"chưa tới giờ", model.LivestreamStatusScheduled, &tooEarly, ErrLivestreamNotStarted, LiveCodeNotStarted},
		{"scheduled không lịch", model.LivestreamStatusScheduled, nil, ErrLivestreamNotStarted, LiveCodeNotStarted},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, repo, lk, host := newEndFixture(tc.status, tc.at)
			_, err := svc.End(context.Background(), host, false, repo.session.ID)
			if !errors.Is(err, tc.want) || !errors.Is(err, ErrLivestreamStateConflict) || LivestreamConflictCode(err) != tc.code {
				t.Fatalf("err=%v code=%q, muốn %v / %s", err, LivestreamConflictCode(err), tc.want, tc.code)
			}
			if repo.endCalls != 0 || len(lk.calls) != 0 {
				t.Fatalf("409 không được đổi DB hay gọi LiveKit: end=%d lk=%v", repo.endCalls, lk.calls)
			}
		})
	}
}

func TestLivestreamEndAsSystem_ScheduledSessionStillDeletesRoom(t *testing.T) {
	svc, repo, lk, _ := newEndFixture(model.LivestreamStatusScheduled, nil)
	if err := svc.EndAsSystem(context.Background(), repo.session.ID); err != nil {
		t.Fatal(err)
	}
	if repo.endCalls != 1 || len(lk.calls) != 2 || lk.calls[1] != "delete:room-1" {
		t.Fatalf("phiên scheduled cũng phải báo session_ended và xoá phòng nếu còn: end=%d lk=%v", repo.endCalls, lk.calls)
	}
}

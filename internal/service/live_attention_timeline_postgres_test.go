package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

func seedAttentionBin(t *testing.T, f *liveRoomFixture, user uuid.UUID, scopeType string, scope uuid.UUID, startSec int, state string) {
	t.Helper()
	mustCreate(t, f.db, &model.SessionAttentionBin{UserID: user, ScopeType: scopeType, ScopeID: scope, BinStartSec: startSec, State: state, FocusScore: 50, CameraMode: "off", CalibrationQuality: "none"})
}

func TestLiveAttentionTimeline_AggregatesCountsPerBinForManagersOnly(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	svc := NewLiveAttentionTimelineService(f.db, f.svc)
	live := f.session(model.LivestreamStatusLive, -time.Minute, 100, false)
	other := f.session(model.LivestreamStatusLive, -time.Minute, 100, false)
	s2, s3 := f.user("Học viên 2"), f.user("Học viên 3")

	// Ô 0: 3 học viên (1 tập trung, 1 lơ là, 1 mất tập trung); ô 30: 2 học viên cùng tập trung; ô 90 (ô 60 thiếu): 1 học viên.
	seedAttentionBin(t, f, f.student, model.StudyScopeLive, live.ID, 0, model.AttentionStateFocused)
	seedAttentionBin(t, f, s2, model.StudyScopeLive, live.ID, 0, model.AttentionStateDrifting)
	seedAttentionBin(t, f, s3, model.StudyScopeLive, live.ID, 0, model.AttentionStateDistracted)
	seedAttentionBin(t, f, f.student, model.StudyScopeLive, live.ID, 30, model.AttentionStateFocused)
	seedAttentionBin(t, f, s2, model.StudyScopeLive, live.ID, 30, model.AttentionStateFocused)
	seedAttentionBin(t, f, s3, model.StudyScopeLive, live.ID, 90, model.AttentionStateDrifting)
	// Không được lẫn: buổi live khác và bài học VOD dù trùng id/ô.
	seedAttentionBin(t, f, f.student, model.StudyScopeLive, other.ID, 0, model.AttentionStateDistracted)
	seedAttentionBin(t, f, f.student, model.StudyScopeVOD, live.ID, 0, model.AttentionStateDistracted)

	for name, manager := range map[string]uuid.UUID{"host": f.host, "giáo viên lớp": f.teacher} {
		got, err := svc.Get(ctx, manager, live.ID)
		if err != nil {
			t.Fatalf("%s đọc biểu đồ: %v", name, err)
		}
		want := []LiveAttentionTimelineBin{
			{BinStartSec: 0, Learners: 3, Focused: 1, Drifting: 1, Distracted: 1},
			{BinStartSec: 30, Learners: 2, Focused: 2},
			{BinStartSec: 90, Learners: 1, Drifting: 1},
		}
		if got.BinSeconds != 30 || len(got.Bins) != len(want) {
			t.Fatalf("%s: bin_seconds=%d bins=%+v, muốn %+v", name, got.BinSeconds, got.Bins, want)
		}
		for i := range want {
			if got.Bins[i] != want[i] {
				t.Fatalf("%s ô %d = %+v, muốn %+v", name, i, got.Bins[i], want[i])
			}
		}
	}

	otherClass := model.Class{Name: "Lớp khác " + uuid.NewString()[:6]}
	mustCreate(t, f.db, &otherClass)
	otherTeacher := f.user("Thầy lớp khác")
	mustCreate(t, f.db, &model.TeacherClass{TeacherID: otherTeacher, ClassID: otherClass.ID})
	for name, uid := range map[string]uuid.UUID{"học viên": f.student, "giáo viên lớp khác": otherTeacher, "người ngoài": f.user("Người ngoài")} {
		if _, err := svc.Get(ctx, uid, live.ID); !denied(err) {
			t.Fatalf("%s đọc biểu đồ: err = %v, muốn bị từ chối", name, err)
		}
	}
	if _, err := svc.Get(ctx, f.host, uuid.New()); err == nil {
		t.Fatal("phiên không tồn tại phải báo lỗi")
	}
}

func TestLiveAttentionTimeline_EmptySessionIsEmptyListAndNeverExposesLearners(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	svc := NewLiveAttentionTimelineService(f.db, f.svc)
	live := f.session(model.LivestreamStatusLive, -time.Minute, 100, false)

	empty, err := svc.Get(ctx, f.host, live.ID)
	if err != nil {
		t.Fatalf("phiên chưa có ô nào: %v", err)
	}
	raw, _ := json.Marshal(empty)
	if string(raw) != `{"bin_seconds":30,"bins":[]}` {
		t.Fatalf("phiên rỗng phải ra danh sách rỗng, được %s", raw)
	}

	seedAttentionBin(t, f, f.student, model.StudyScopeLive, live.ID, 0, model.AttentionStateFocused)
	got, err := svc.Get(ctx, f.host, live.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(got)
	if string(raw) != `{"bin_seconds":30,"bins":[{"bin_start_sec":0,"learners":1,"focused":1,"drifting":0,"distracted":0}]}` {
		t.Fatalf("chỉ được có số đếm theo ô, không có id hay điểm từng người: %s", raw)
	}
}

func TestLiveAttentionTimeline_StillReadableAfterSessionEnded(t *testing.T) {
	f := newLiveRoomFixture(t)
	svc := NewLiveAttentionTimelineService(f.db, f.svc)
	ended := f.session(model.LivestreamStatusEnded, -time.Hour, 100, false)
	seedAttentionBin(t, f, f.student, model.StudyScopeLive, ended.ID, 0, model.AttentionStateFocused)
	got, err := svc.Get(context.Background(), f.host, ended.ID)
	if err != nil || len(got.Bins) != 1 {
		t.Fatalf("host đọc lại biểu đồ sau buổi: bins=%v err=%v", got, err)
	}
}

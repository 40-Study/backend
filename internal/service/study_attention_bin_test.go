package service

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
)

type fakeBinRecorder struct {
	calls []StudyAttentionBin
	users []string
	err   error
}

func (f *fakeBinRecorder) RecordAttentionBin(_ context.Context, userID string, _ StudyScope, bin StudyAttentionBin) error {
	f.calls = append(f.calls, bin)
	f.users = append(f.users, userID)
	return f.err
}

func fp(v float64) *float64 { return &v }

func extendedObservation() StudyObservation {
	n := 3
	return StudyObservation{
		ID: uuid.NewString(), Position: 95,
		StudyObservationBin: StudyObservationBin{Seconds: 30, OnTab: 27},
		studyAttentionExt: studyAttentionExt{
			BinStartSec: fp(90), GazeAlignedSeconds: fp(20), TakingNotesSeconds: fp(4), LookAwaySeconds: fp(3), FaceAbsentSeconds: fp(1), DrowsySeconds: fp(0),
			InteractionCount: &n, FocusScore: fp(81.5), State: "focused", CameraMode: "on", CalibrationQuality: "initial",
		},
	}
}

func TestStudyObserve_LegacyPayloadDoesNotTouchRecorder(t *testing.T) {
	svc, _ := studyTestService(t)
	rec := &fakeBinRecorder{}
	svc.WithAttentionRecorder(rec)
	key, user := "study:live:"+uuid.NewString(), uuid.NewString()
	obs := StudyObservation{ID: uuid.NewString(), Position: 30, StudyObservationBin: StudyObservationBin{Seconds: 60, OnTab: 30, Pauses: 2, Rewinds: 1}}
	if err := svc.Observe(context.Background(), key, user, obs); err != nil {
		t.Fatal(err)
	}
	if len(rec.calls) != 0 {
		t.Fatalf("recorder called for a legacy payload: %+v", rec.calls)
	}
	if r, _ := svc.Report(context.Background(), key, user, false); r[0].ObservedSeconds != 60 {
		t.Fatalf("legacy timeline broken: %+v", r[0])
	}
}

func TestStudyObserve_ExtendedFieldsCallRecorderAndKeepLegacyTimeline(t *testing.T) {
	svc, _ := studyTestService(t)
	rec := &fakeBinRecorder{}
	svc.WithAttentionRecorder(rec)
	key, user := "study:live:"+uuid.NewString(), uuid.NewString()
	obs := extendedObservation()
	if err := svc.Observe(context.Background(), key, user, obs); err != nil {
		t.Fatal(err)
	}
	if len(rec.calls) != 1 || rec.users[0] != user {
		t.Fatalf("recorder calls: %+v", rec.calls)
	}
	want := StudyAttentionBin{BinStartSec: 90, OnTabSeconds: 27, GazeAlignedSeconds: 20, TakingNotesSeconds: 4, LookAwaySeconds: 3, FaceAbsentSeconds: 1, InteractionCount: 3, FocusScore: 81.5, State: "focused", CameraMode: "on", CalibrationQuality: "initial", Shared: true}
	if rec.calls[0] != want {
		t.Fatalf("bin = %+v want %+v", rec.calls[0], want)
	}
	if r, _ := svc.Report(context.Background(), key, user, false); r[0].ObservedSeconds != 30 {
		t.Fatalf("legacy timeline not written alongside: %+v", r[0])
	}
	// Gửi lại cùng lô: recorder vẫn được gọi (nó idempotent theo bin_start_sec), timeline cũ không cộng đôi.
	if err := svc.Observe(context.Background(), key, user, obs); err != nil {
		t.Fatal(err)
	}
	if r, _ := svc.Report(context.Background(), key, user, false); r[0].ObservedSeconds != 30 {
		t.Fatalf("replay double counted legacy timeline: %+v", r[0])
	}
}

// shared: client cũ không gửi = true (mặc định ở trên); học sinh tắt chia sẻ gửi false và bin phải mang false.
func TestStudyObserve_SharedFalseIsRecorded(t *testing.T) {
	svc, _ := studyTestService(t)
	rec := &fakeBinRecorder{}
	svc.WithAttentionRecorder(rec)
	obs := extendedObservation()
	off := false
	obs.Shared = &off
	if err := svc.Observe(context.Background(), "study:live:"+uuid.NewString(), uuid.NewString(), obs); err != nil {
		t.Fatal(err)
	}
	if len(rec.calls) != 1 || rec.calls[0].Shared {
		t.Fatalf("bin phải ghi shared=false: %+v", rec.calls)
	}
}

func TestStudyObserve_ExtendedFieldsWithoutRecorderAreIgnored(t *testing.T) {
	svc, _ := studyTestService(t)
	key, user := "study:live:"+uuid.NewString(), uuid.NewString()
	if err := svc.Observe(context.Background(), key, user, extendedObservation()); err != nil {
		t.Fatalf("no recorder must behave like the old backend: %v", err)
	}
}

func TestStudyObserve_RejectsInvalidExtendedFields(t *testing.T) {
	svc, _ := studyTestService(t)
	rec := &fakeBinRecorder{}
	svc.WithAttentionRecorder(rec)
	key, user := "study:live:"+uuid.NewString(), uuid.NewString()
	mutate := map[string]func(o *StudyObservation){
		"missing bin_start_sec": func(o *StudyObservation) { o.BinStartSec = nil },
		"focus over 100":        func(o *StudyObservation) { o.FocusScore = fp(101) },
		"negative seconds":      func(o *StudyObservation) { o.LookAwaySeconds = fp(-1) },
		"bad state":             func(o *StudyObservation) { o.State = "sleepy" },
		"bad camera":            func(o *StudyObservation) { o.CameraMode = "maybe" },
		"bad calibration":       func(o *StudyObservation) { o.CalibrationQuality = "perfect" },
		"negative interactions": func(o *StudyObservation) { n := -1; o.InteractionCount = &n },
	}
	for name, m := range mutate {
		o := extendedObservation()
		m(&o)
		if err := svc.Observe(context.Background(), key, user, o); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	if len(rec.calls) != 0 {
		t.Fatalf("invalid bins reached recorder: %+v", rec.calls)
	}
}

func TestStudyObserve_RecorderFailureIsRetryable(t *testing.T) {
	svc, _ := studyTestService(t)
	rec := &fakeBinRecorder{err: errors.New("db down")}
	svc.WithAttentionRecorder(rec)
	key, user := "study:live:"+uuid.NewString(), uuid.NewString()
	obs := extendedObservation()
	if err := svc.Observe(context.Background(), key, user, obs); err == nil {
		t.Fatal("recorder error swallowed")
	}
	// Recorder hỏng không được kéo theo timeline cũ: lô vẫn được ghi nhận.
	if r, _ := svc.Report(context.Background(), key, user, false); len(r) != 1 || r[0].ObservedSeconds != 30 {
		t.Fatalf("legacy timeline lost while the recorder was down: %+v", r)
	}
	rec.err = nil
	if err := svc.Observe(context.Background(), key, user, obs); err != nil || len(rec.calls) != 2 {
		t.Fatalf("retry of the same batch must reach the recorder again: err=%v calls=%d", err, len(rec.calls))
	}
	if r, _ := svc.Report(context.Background(), key, user, false); r[0].ObservedSeconds != 30 {
		t.Fatalf("retry counted the batch twice in the legacy timeline: %+v", r[0])
	}
}

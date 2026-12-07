package service

import "testing"

// Drowsy seconds belong to the camera-on denominator: 10 s aligned + 20 s drowsy is 33.3% gaze aligned, not 100%.
func TestComputeKPIs_DrowsySecondsCountAsCameraTime(t *testing.T) {
	aligned := 10.0
	bins := []AnalyticsBin{{CameraMode: "on", GazeAlignedSeconds: &aligned, DrowsySeconds: 20, OnTabSeconds: 30}}
	k := computeKPIs(bins, nil)
	if k.GazeAlignedPct == nil || *k.GazeAlignedPct != 33.3 {
		t.Fatalf("gaze aligned pct = %v, want 33.3", k.GazeAlignedPct)
	}
	if got := cameraSeconds(bins[0]); got != 30 {
		t.Fatalf("cameraSeconds = %v, want 30", got)
	}
}

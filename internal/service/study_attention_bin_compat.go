package service

// Copy of lane C1's StudyAttentionBin and AttentionBinRecorder (study_attention_bin.go), kept only so this branch
// builds before C1 is merged. Delete this file when merging on top of C1; the shapes are identical.

import "context"

// StudyAttentionBin: one attention bin of one learner in one lesson/room. Same (user, scope, BinStartSec) is idempotent.
type StudyAttentionBin struct {
	BinStartSec        float64 `json:"bin_start_sec"`
	OnTabSeconds       float64 `json:"on_tab_seconds"`
	GazeAlignedSeconds float64 `json:"gaze_aligned_seconds"`
	TakingNotesSeconds float64 `json:"taking_notes_seconds"`
	LookAwaySeconds    float64 `json:"look_away_seconds"`
	FaceAbsentSeconds  float64 `json:"face_absent_seconds"`
	DrowsySeconds      float64 `json:"drowsy_seconds"`
	InteractionCount   int     `json:"interaction_count"`
	FocusScore         float64 `json:"focus_score"`         // 0..100
	State              string  `json:"state"`               // focused | drifting | distracted
	CameraMode         string  `json:"camera_mode"`         // on | off
	CalibrationQuality string  `json:"calibration_quality"` // none | initial | quiz_calibrated
}

// AttentionBinRecorder persists extended attention bins. Must be idempotent per (userID, scope, bin.BinStartSec).
type AttentionBinRecorder interface {
	RecordAttentionBin(ctx context.Context, userID string, scope StudyScope, bin StudyAttentionBin) error
}

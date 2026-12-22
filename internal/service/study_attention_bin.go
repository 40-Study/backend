package service

// Bin chú ý mở rộng của Observe. Trường tuỳ chọn: client cũ không gửi vẫn chạy như trước. Việc lưu bin do
// AttentionBinRecorder đảm nhiệm (bảng/phân tích nằm ở service khác); service này chỉ kiểm giá trị rồi gọi recorder.

import (
	"context"
	"math"
)

// StudyAttentionBin: một bin chú ý của một học sinh trong một bài/phòng. Bin cùng (user, scope, BinStartSec) là idempotent.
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
	// Shared: học sinh còn bật chia sẻ trạng thái (phòng live). Không gửi = true.
	Shared bool `json:"shared"`
}

// AttentionBinRecorder lưu bin chú ý mở rộng. Phải idempotent theo (userID, scope, bin.BinStartSec).
type AttentionBinRecorder interface {
	RecordAttentionBin(ctx context.Context, userID string, scope StudyScope, bin StudyAttentionBin) error
}

// WithAttentionRecorder gắn recorder; nil = bỏ qua các trường mở rộng (hành vi cũ).
func (s *StudyAssistService) WithAttentionRecorder(r AttentionBinRecorder) *StudyAssistService {
	s.attention = r
	return s
}

const studyAttentionMaxBinSeconds = 600

// studyAttentionExt: các trường bin mở rộng của POST /observe. Con trỏ để phân biệt "không gửi" với 0.
type studyAttentionExt struct {
	BinStartSec        *float64 `json:"bin_start_sec"`
	GazeAlignedSeconds *float64 `json:"gaze_aligned_seconds"`
	TakingNotesSeconds *float64 `json:"taking_notes_seconds"`
	LookAwaySeconds    *float64 `json:"look_away_seconds"`
	FaceAbsentSeconds  *float64 `json:"face_absent_seconds"`
	DrowsySeconds      *float64 `json:"drowsy_seconds"`
	InteractionCount   *int     `json:"interaction_count"`
	FocusScore         *float64 `json:"focus_score"`
	State              string   `json:"state"`
	CameraMode         string   `json:"camera_mode"`
	CalibrationQuality string   `json:"calibration_quality"`
	Shared             *bool    `json:"shared"`
}

func (e studyAttentionExt) present() bool {
	return e.BinStartSec != nil || e.GazeAlignedSeconds != nil || e.TakingNotesSeconds != nil || e.LookAwaySeconds != nil ||
		e.FaceAbsentSeconds != nil || e.DrowsySeconds != nil || e.InteractionCount != nil || e.FocusScore != nil ||
		e.State != "" || e.CameraMode != "" || e.CalibrationQuality != ""
}

func finiteInRange(v *float64, max float64) bool {
	return v == nil || (!math.IsNaN(*v) && !math.IsInf(*v, 0) && *v >= 0 && *v <= max)
}

func oneOf(v string, allowed ...string) bool {
	if v == "" {
		return true
	}
	for _, a := range allowed {
		if v == a {
			return true
		}
	}
	return false
}

// bin kiểm giá trị rồi dựng StudyAttentionBin; onTab lấy từ trường on_tab_seconds sẵn có của Observe.
func (e studyAttentionExt) bin(onTab float64) (StudyAttentionBin, error) {
	if e.BinStartSec == nil {
		return StudyAttentionBin{}, aiInvalid("Thiếu bin_start_sec của bin chú ý.")
	}
	if !finiteInRange(e.BinStartSec, 86400) || !finiteInRange(e.GazeAlignedSeconds, studyAttentionMaxBinSeconds) ||
		!finiteInRange(e.TakingNotesSeconds, studyAttentionMaxBinSeconds) || !finiteInRange(e.LookAwaySeconds, studyAttentionMaxBinSeconds) ||
		!finiteInRange(e.FaceAbsentSeconds, studyAttentionMaxBinSeconds) || !finiteInRange(e.DrowsySeconds, studyAttentionMaxBinSeconds) ||
		!finiteInRange(e.FocusScore, 100) || (e.InteractionCount != nil && (*e.InteractionCount < 0 || *e.InteractionCount > 10000)) ||
		!oneOf(e.State, "focused", "drifting", "distracted") || !oneOf(e.CameraMode, "on", "off") ||
		!oneOf(e.CalibrationQuality, "none", "initial", "quiz_calibrated") {
		return StudyAttentionBin{}, aiInvalid("Bin chú ý không hợp lệ.")
	}
	f := func(v *float64) float64 {
		if v == nil {
			return 0
		}
		return *v
	}
	bin := StudyAttentionBin{
		BinStartSec: *e.BinStartSec, OnTabSeconds: onTab,
		GazeAlignedSeconds: f(e.GazeAlignedSeconds), TakingNotesSeconds: f(e.TakingNotesSeconds), LookAwaySeconds: f(e.LookAwaySeconds),
		FaceAbsentSeconds: f(e.FaceAbsentSeconds), DrowsySeconds: f(e.DrowsySeconds), FocusScore: f(e.FocusScore),
		State: e.State, CameraMode: e.CameraMode, CalibrationQuality: e.CalibrationQuality, Shared: e.Shared == nil || *e.Shared,
	}
	if e.InteractionCount != nil {
		bin.InteractionCount = *e.InteractionCount
	}
	return bin, nil
}

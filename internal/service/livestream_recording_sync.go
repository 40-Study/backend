package service

import (
	"context"
	"log"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// refresh hỏi Egress trạng thái thật của một bản ghi đang mở và lưu lại; trả trạng thái sau đồng bộ. Egress không trả
// lời thì giữ nguyên (không đoán là đã xong).
func (s *LivestreamRecordingService) refresh(ctx context.Context, rec *model.LivestreamRecording) model.LivestreamRecordingStatus {
	if s.egress == nil || rec.EgressID == nil {
		return rec.Status
	}
	snap, err := s.egress.Get(ctx, *rec.EgressID)
	if err != nil {
		log.Printf("[RECORDING] đọc trạng thái egress %s thất bại: %v", *rec.EgressID, err)
		return rec.Status
	}
	return s.apply(ctx, rec, snap, false)
}

// apply chuyển snapshot Egress thành trạng thái bản ghi và lưu (chỉ khi còn mở, xem UpdateIfOpen). stopping=true khi
// gọi từ Stop: egress chưa xong thì bản ghi sang "stopping" (đang chốt file) thay vì giữ "active".
func (s *LivestreamRecordingService) apply(ctx context.Context, rec *model.LivestreamRecording, snap *EgressSnapshot, stopping bool) model.LivestreamRecordingStatus {
	updates := map[string]interface{}{}
	switch {
	case snap.Done:
		rec.Status = model.RecordingStatusCompleted
		if snap.Failed {
			rec.Status = model.RecordingStatusFailed
			log.Printf("[RECORDING] egress %s lỗi: %s", snap.EgressID, snap.ErrorText)
		}
		ended := s.now().UTC()
		if snap.EndedAt != nil {
			ended = *snap.EndedAt
		}
		rec.EndedAt = &ended
		rec.DurationSeconds = snap.Duration
		if rec.DurationSeconds == nil {
			// File không báo thời lượng (vd egress lỗi): ước theo đồng hồ, đủ cho danh sách xem lại.
			d := int(ended.Sub(rec.StartedAt).Seconds())
			if d < 0 {
				d = 0
			}
			rec.DurationSeconds = &d
		}
		updates["ended_at"], updates["duration_seconds"] = rec.EndedAt, rec.DurationSeconds
	case stopping:
		rec.Status = model.RecordingStatusStopping
	case snap.Active && rec.Status == model.RecordingStatusStarting:
		rec.Status = model.RecordingStatusActive
	default:
		return rec.Status
	}
	updates["status"] = rec.Status
	s.update(ctx, rec.ID, updates)
	return rec.Status
}

func (s *LivestreamRecordingService) update(ctx context.Context, id uuid.UUID, updates map[string]interface{}) {
	if err := s.store.UpdateIfOpen(ctx, id, updates); err != nil {
		log.Printf("[RECORDING] lưu trạng thái bản ghi %s thất bại: %v", id, err)
	}
}

// toItem: contract chỉ có active|completed|failed — starting/stopping hiển thị là active (chưa có file để xem).
func (s *LivestreamRecordingService) toItem(ctx context.Context, rec *model.LivestreamRecording) dto.RecordingItemResponse {
	item := dto.RecordingItemResponse{
		ID:              rec.ID,
		Status:          string(rec.Status),
		StartedAt:       rec.StartedAt.UTC(),
		EndedAt:         rec.EndedAt,
		DurationSeconds: rec.DurationSeconds,
	}
	if rec.Status.IsOpen() {
		item.Status = string(model.RecordingStatusActive)
		item.EndedAt, item.DurationSeconds = nil, nil
	}
	if rec.Status == model.RecordingStatusCompleted && rec.FileKey != "" && s.presigner != nil {
		url, err := s.presigner.GetPresignedDownloadURL(ctx, s.bucket, rec.FileKey, recordingPlaybackTTL)
		if err != nil {
			log.Printf("[RECORDING] ký URL xem lại %s thất bại: %v", rec.ID, err)
		} else {
			item.PlaybackURL = &url
		}
	}
	return item
}

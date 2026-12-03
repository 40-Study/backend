package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/model"
)

// IsAttached: phiên live đang gắn một buổi học (còn hiệu lực) — vòng đời của nó thuộc job phòng buổi học.
func (s *ClassSessionLiveRoomService) IsAttached(ctx context.Context, liveID uuid.UUID) (bool, error) {
	var n int64
	err := s.db.WithContext(ctx).Model(&model.ClassSession{}).Where("livestream_session_id = ?", liveID).Count(&n).Error
	return n > 0, err
}

// AttachOnCreate: giảng viên tạo nhanh buổi live cho lớp (POST /livestream). Có class_session_id, hoặc không có mà giờ
// live trùng một buổi học sắp/đang diễn ra của lớp, thì buổi live là PHÒNG CỦA BUỔI HỌC ĐÓ: buổi đã có phòng -> trả phòng
// đó (không tạo phòng thứ hai, không thêm thông báo); chưa có -> tạo phiên mới theo giờ của buổi và gắn vào buổi, job phòng
// buổi học mở phòng ở T-15 như mọi buổi. Khoá hàng của buổi (như attachLivestream của job) nên tạo tay và job không bao
// giờ tạo hai phiên cho một buổi. handled=false: không có buổi nào để gắn, phiên tạo như buổi lẻ.
func (s *ClassSessionLiveRoomService) AttachOnCreate(ctx context.Context, classID uuid.UUID, classSessionID *uuid.UUID, fresh *model.LivestreamSession) (*model.LivestreamSession, bool, error) {
	now := time.Now()
	var out *model.LivestreamSession
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		cs, err := lockClassSessionForLive(tx, classID, classSessionID, fresh, now)
		if err != nil || cs == nil {
			return err
		}
		if cs.LivestreamSessionID != nil {
			var existing model.LivestreamSession
			err := tx.Where("id = ?", *cs.LivestreamSessionID).Take(&existing).Error
			if err == nil {
				out = &existing
				return nil
			}
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}
		start, err := cs.StartTime.On(cs.Date, sessionDayZone)
		if err != nil {
			return err
		}
		end, err := cs.EndTime.On(cs.Date, sessionDayZone)
		if err != nil {
			return err
		}
		fresh.ScheduledAt, fresh.ScheduledEndAt = &start, &end
		if err := tx.Create(fresh).Error; err != nil {
			return err
		}
		if err := tx.Create(&model.LivestreamAnalytics{SessionID: fresh.ID}).Error; err != nil {
			return err
		}
		out = fresh
		return tx.Model(&model.ClassSession{}).Where("id = ?", cs.ID).Update("livestream_session_id", fresh.ID).Error
	})
	return out, out != nil, err
}

// lockClassSessionForLive khoá (FOR UPDATE) buổi học sẽ nhận phiên live: buổi chỉ định (phải thuộc lớp, chưa huỷ/xong,
// chưa quá giờ kết thúc + 15 phút), hoặc buổi sắp/đang diễn ra của lớp trùng giờ live gần nhất. nil = không có buổi nào.
func lockClassSessionForLive(tx *gorm.DB, classID uuid.UUID, classSessionID *uuid.UUID, fresh *model.LivestreamSession, now time.Time) (*model.ClassSession, error) {
	open := []model.ClassSessionStatus{model.SessionScheduled, model.SessionInProgress}
	if classSessionID == nil {
		if fresh.ScheduledAt == nil {
			return nil, nil
		}
		start := *fresh.ScheduledAt
		end := start.Add(model.LivestreamDefaultDuration)
		if fresh.ScheduledEndAt != nil {
			end = *fresh.ScheduledEndAt
		}
		var ids []uuid.UUID
		if err := tx.Raw(`SELECT cs.id FROM class_sessions cs
  WHERE cs.class_id = ? AND cs.deleted_at IS NULL AND cs.status IN ?
   AND `+vnClassSessionAt("start_time")+` < ? AND `+vnClassSessionAt("end_time")+` > ?
   AND `+vnClassSessionAt("end_time")+` + interval '15 minutes' > ?
  ORDER BY abs(extract(epoch FROM `+vnClassSessionAt("start_time")+` - ?::timestamptz)), cs.id LIMIT 1`,
			classID, open, end, start, now, start).Scan(&ids).Error; err != nil {
			return nil, err
		}
		if len(ids) == 0 {
			return nil, nil
		}
		classSessionID = &ids[0]
	}
	var cs model.ClassSession
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", *classSessionID).Take(&cs).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrSessionNotFound
		}
		return nil, err
	}
	if cs.ClassID != classID {
		return nil, fmt.Errorf("%w: class_session_id không thuộc lớp class_id", ErrLivestreamInvalidInput)
	}
	if cs.Status != model.SessionScheduled && cs.Status != model.SessionInProgress {
		return nil, fmt.Errorf("%w: buổi học đã huỷ hoặc đã kết thúc", ErrLivestreamStateConflict)
	}
	end, err := cs.EndTime.On(cs.Date, sessionDayZone)
	if err != nil {
		return nil, err
	}
	if !now.Before(end.Add(classSessionRoomCloseAfter)) {
		return nil, fmt.Errorf("%w: buổi học đã quá giờ kết thúc", ErrLivestreamStateConflict)
	}
	return &cs, nil
}

package service

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// LiveAttentionTimelineBin: một ô 30 giây của buổi live, chỉ gồm số đếm theo trạng thái. Không có id học viên, không có số
// liệu từng khung hình hay từng người: giáo viên chỉ thấy "bao nhiêu bạn tập trung" ở mỗi ô.
type LiveAttentionTimelineBin struct {
	BinStartSec int `json:"bin_start_sec"`
	Learners    int `json:"learners"`
	Focused     int `json:"focused"`
	Drifting    int `json:"drifting"`
	Distracted  int `json:"distracted"`
}

type LiveAttentionTimeline struct {
	BinSeconds int                        `json:"bin_seconds"`
	Bins       []LiveAttentionTimelineBin `json:"bins"`
}

// liveAttentionTimelineAccess: quyền quản trị phiên, dùng chung nguồn với chat và câu hỏi nhanh (LivestreamService).
type liveAttentionTimelineAccess interface {
	EnsureSessionManage(ctx context.Context, sessionID, userID uuid.UUID) error
}

// LiveAttentionTimelineService đọc các ô chú ý đã lưu của một buổi live và gộp theo ô 30 giây cho "Nhịp lớp".
type LiveAttentionTimelineService struct {
	db       *gorm.DB
	sessions liveAttentionTimelineAccess
}

func NewLiveAttentionTimelineService(db *gorm.DB, sessions liveAttentionTimelineAccess) *LiveAttentionTimelineService {
	return &LiveAttentionTimelineService{db: db, sessions: sessions}
}

// Get trả số học viên theo trạng thái ở từng ô 30 giây của phiên, theo thứ tự thời gian. Chỉ người quản trị phiên (host,
// giáo viên lớp, người dạy thay) được đọc; lỗi uỷ quyền đi theo đường chung của livestream.
func (s *LiveAttentionTimelineService) Get(ctx context.Context, userID, sessionID uuid.UUID) (*LiveAttentionTimeline, error) {
	if err := s.sessions.EnsureSessionManage(ctx, sessionID, userID); err != nil {
		return nil, err
	}
	bins := []LiveAttentionTimelineBin{}
	err := s.db.WithContext(ctx).Model(&model.SessionAttentionBin{}).
		Select("bin_start_sec, "+
			"COUNT(DISTINCT user_id) AS learners, "+
			"COUNT(*) FILTER (WHERE state = 'focused') AS focused, "+
			"COUNT(*) FILTER (WHERE state = 'drifting') AS drifting, "+
			"COUNT(*) FILTER (WHERE state = 'distracted') AS distracted").
		Where("scope_type = ? AND scope_id = ?", model.StudyScopeLive, sessionID).
		Group("bin_start_sec").Order("bin_start_sec").Scan(&bins).Error
	if err != nil {
		return nil, fmt.Errorf("live attention timeline: %w", err)
	}
	return &LiveAttentionTimeline{BinSeconds: int(attentionBinSeconds), Bins: bins}, nil
}

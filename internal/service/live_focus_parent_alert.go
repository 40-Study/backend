package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/model"
)

// Cảnh báo phụ huynh GIỮA buổi live: cứ mỗi khối 15 phút tính từ started_at của phiên, chấm mức tập trung của từng học
// sinh trên các bin 30 giây đã lưu (session_attention_bins, scope live). Khối thấp thì gửi child_distracted ngắn gọn tới
// phụ huynh được xem tiến độ. Loại thông báo dùng lại child_distracted (web/mobile đã mở tab phân tích của con từ child_id,
// phụ huynh tắt đẩy được bằng push_child_focus_alerts).
const (
	liveFocusBlock = 15 * time.Minute
	// liveFocusSettle: chờ sau mốc khối để bin cuối của khối (client gửi khi qua mốc) kịp tới.
	liveFocusSettle = time.Minute
	// liveFocusEvalWindow: chỉ chấm một khối trong vài phút sau mốc. Job chạy mỗi phút; quá cửa sổ này (backend vừa khởi
	// động lại sau nhiều phút) thì bỏ khối đó, không báo muộn chuyện đã qua.
	liveFocusEvalWindow = 5 * time.Minute
	// liveFocusMinBins: cần ít nhất 10 phút dữ liệu trong khối (20 bin 30 giây). Thiếu (vào muộn, mất mạng, học trên app
	// mobile chưa đo chú ý) thì không kết luận.
	liveFocusMinBins = 20
	// Ngưỡng "kém tập trung" của một khối: điểm trung bình < 50, hoặc >= 40% số bin ở trạng thái distracted.
	liveFocusLowScore             = 50.0
	liveFocusDistractedShare      = 0.40
	liveFocusMaxNoticesPerSession = 3 // tối đa 3 thông báo cho một học sinh trong một buổi
	liveAttentionBinSeconds       = 30.0
)

// liveFocusBlockStat: số liệu một học sinh trong một khối.
type liveFocusBlockStat struct {
	StudentID      uuid.UUID
	Bins           int
	AvgFocus       float64
	DistractedBins int
	OnTabSeconds   float64
	// AllShared: mọi bin trong khối đều được gửi khi học sinh bật chia sẻ. Một bin tắt chia sẻ là bỏ qua cả khối.
	AllShared bool
}

// liveFocusAlert: nội dung một cảnh báo đã quyết định gửi.
type liveFocusAlert struct {
	SessionID    uuid.UUID
	SessionTitle string
	BlockIndex   int
	Score        int
	AwayMinutes  int
}

// decideLiveFocusAlert (hàm thuần): khối này có cần báo phụ huynh không.
func decideLiveFocusAlert(st liveFocusBlockStat) (score int, awayMinutes int, ok bool) {
	if st.Bins < liveFocusMinBins || !st.AllShared {
		return 0, 0, false
	}
	low := st.AvgFocus < liveFocusLowScore || float64(st.DistractedBins) >= liveFocusDistractedShare*float64(st.Bins)
	if !low {
		return 0, 0, false
	}
	away := float64(st.Bins)*liveAttentionBinSeconds - st.OnTabSeconds
	if away < 0 {
		away = 0
	}
	return int(math.Round(st.AvgFocus)), int(math.Round(away / 60)), true
}

// liveFocusDueBlock (hàm thuần): khối vừa kết thúc cần chấm ở thời điểm now, hoặc 0 nếu không có. Khối k phủ
// [ (k-1)*15 phút, k*15 phút ) tính từ startedAt và được chấm trong [mốc + settle, mốc + evalWindow).
func liveFocusDueBlock(startedAt, now time.Time) int {
	elapsed := now.Sub(startedAt)
	if elapsed < liveFocusBlock+liveFocusSettle {
		return 0
	}
	k := int(elapsed / liveFocusBlock)
	sinceEdge := elapsed - time.Duration(k)*liveFocusBlock
	if sinceEdge < liveFocusSettle || sinceEdge >= liveFocusEvalWindow {
		return 0
	}
	return k
}

// liveFocusAlertNotifier: phần ParentActivityNotifier dùng để báo; trả số phụ huynh đã nhận.
type liveFocusAlertNotifier interface {
	NotifyLiveFocusAlert(ctx context.Context, childID uuid.UUID, a liveFocusAlert) int
}

// LiveFocusParentAlertService chạy theo job mỗi phút (Sweep).
type LiveFocusParentAlertService struct {
	db       *gorm.DB
	notifier liveFocusAlertNotifier
	now      func() time.Time
}

func NewLiveFocusParentAlertService(db *gorm.DB, notifier liveFocusAlertNotifier) *LiveFocusParentAlertService {
	return &LiveFocusParentAlertService{db: db, notifier: notifier, now: time.Now}
}

// Sweep chấm khối vừa kết thúc của mọi buổi đang live; trả số thông báo đã gửi.
func (s *LiveFocusParentAlertService) Sweep(ctx context.Context) (int, error) {
	if s == nil || s.db == nil || s.notifier == nil {
		return 0, nil
	}
	now := s.now().UTC()
	var sessions []model.LivestreamSession
	if err := s.db.WithContext(ctx).
		Where("status = ? AND started_at IS NOT NULL AND started_at <= ?", model.LivestreamStatusLive, now.Add(-(liveFocusBlock + liveFocusSettle))).
		Find(&sessions).Error; err != nil {
		return 0, fmt.Errorf("list live sessions: %w", err)
	}
	sent := 0
	for i := range sessions {
		n, err := s.sweepSession(ctx, &sessions[i], now)
		if err != nil {
			log.Printf("[LiveFocus] session %s: %v", sessions[i].ID, err)
			continue
		}
		sent += n
	}
	return sent, nil
}

func (s *LiveFocusParentAlertService) sweepSession(ctx context.Context, session *model.LivestreamSession, now time.Time) (int, error) {
	block := liveFocusDueBlock(session.StartedAt.UTC(), now)
	if block == 0 {
		return 0, nil
	}
	stats, err := s.blockStats(ctx, session.ID, block)
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, st := range stats {
		score, away, ok := decideLiveFocusAlert(st)
		if !ok {
			continue
		}
		claimed, err := s.claim(ctx, session.ID, st.StudentID, block, score)
		if err != nil {
			return sent, err
		}
		if !claimed {
			continue
		}
		parents := s.notifier.NotifyLiveFocusAlert(ctx, st.StudentID, liveFocusAlert{
			SessionID: session.ID, SessionTitle: session.Title, BlockIndex: block, Score: score, AwayMinutes: away,
		})
		if err := s.db.WithContext(ctx).Model(&model.LiveFocusParentNotice{}).
			Where("livestream_session_id = ? AND student_id = ? AND block_index = ?", session.ID, st.StudentID, block).
			Update("parent_count", parents).Error; err != nil {
			log.Printf("[LiveFocus] mark parent count %s/%s: %v", session.ID, st.StudentID, err)
		}
		sent++
	}
	return sent, nil
}

// blockStats gom bin của khối theo học sinh (chỉ người tham gia vai student, không tính host/giáo viên).
func (s *LiveFocusParentAlertService) blockStats(ctx context.Context, sessionID uuid.UUID, block int) ([]liveFocusBlockStat, error) {
	from := (block - 1) * int(liveFocusBlock/time.Second)
	to := block * int(liveFocusBlock/time.Second)
	var rows []liveFocusBlockStat
	err := s.db.WithContext(ctx).Raw(`SELECT b.user_id AS student_id, COUNT(*) AS bins, AVG(b.focus_score) AS avg_focus,
  COUNT(*) FILTER (WHERE b.state = 'distracted') AS distracted_bins, COALESCE(SUM(b.on_tab_seconds), 0) AS on_tab_seconds,
  NOT BOOL_OR(b.sharing_off) AS all_shared
 FROM session_attention_bins b
 WHERE b.scope_type = ? AND b.scope_id = ? AND b.bin_start_sec >= ? AND b.bin_start_sec < ?
   AND EXISTS (SELECT 1 FROM participants p WHERE p.session_id = b.scope_id AND p.user_id = b.user_id
               AND p.role = ? AND p.deleted_at IS NULL)
 GROUP BY b.user_id`, model.StudyScopeLive, sessionID, from, to, model.ParticipantRoleStudent).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("aggregate attention bins: %w", err)
	}
	return rows, nil
}

// claim giành quyền báo cho (phiên, học sinh, khối), còn dưới giới hạn mỗi buổi. Khối đã báo (job chạy lại phút sau,
// instance khác) trả false nhờ khoá chính.
func (s *LiveFocusParentAlertService) claim(ctx context.Context, sessionID, studentID uuid.UUID, block, score int) (bool, error) {
	var count int64
	if err := s.db.WithContext(ctx).Model(&model.LiveFocusParentNotice{}).
		Where("livestream_session_id = ? AND student_id = ?", sessionID, studentID).Count(&count).Error; err != nil {
		return false, fmt.Errorf("count notices: %w", err)
	}
	if count >= liveFocusMaxNoticesPerSession {
		return false, nil
	}
	res := s.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&model.LiveFocusParentNotice{
		LivestreamSessionID: sessionID, StudentID: studentID, BlockIndex: block, FocusScore: score,
	})
	if res.Error != nil && !errors.Is(res.Error, gorm.ErrDuplicatedKey) {
		return false, fmt.Errorf("claim notice: %w", res.Error)
	}
	return res.Error == nil && res.RowsAffected == 1, nil
}

// liveFocusAlertText: tiêu đề + nội dung ngắn, có số liệu để phụ huynh hiểu chứ không chỉ một nhãn.
func liveFocusAlertText(childName string, a liveFocusAlert) (title, content string) {
	title = fmt.Sprintf("%s đang kém tập trung trong buổi học trực tuyến", childName)
	content = fmt.Sprintf("15 phút gần nhất: điểm tập trung %d/100", a.Score)
	if a.AwayMinutes > 0 {
		content += fmt.Sprintf(", rời màn hình lớp khoảng %d phút", a.AwayMinutes)
	}
	content += "."
	if a.SessionTitle != "" {
		content = fmt.Sprintf("Buổi \"%s\". %s", a.SessionTitle, content)
	}
	return title, content
}

// NotifyLiveFocusAlert gửi child_distracted (nguồn live) tới phụ huynh đang liên kết có quyền xem tiến độ. Trả số phụ
// huynh nhận.
func (n *ParentActivityNotifier) NotifyLiveFocusAlert(ctx context.Context, childID uuid.UUID, a liveFocusAlert) int {
	if n == nil {
		return 0
	}
	return n.send(ctx, childID, func(r model.ParentStudentRelation) bool { return r.CanViewProgress }, func(name string) (string, string, string, childNoticeData) {
		title, content := liveFocusAlertText(name, a)
		sessionID, score, away := a.SessionID, a.Score, a.AwayMinutes
		return model.NotificationTypeChildDistracted, title, content, childNoticeData{
			SessionID:    &sessionID,
			SourceType:   model.SessionEvalSourceLive,
			SessionTitle: a.SessionTitle,
			FocusScore:   &score,
			FocusLabel:   model.AttentionStateDistracted,
			AwayMinutes:  &away,
		}
	})
}

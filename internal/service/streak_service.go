package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// StreakService (lane BE-LIVE-GAME, C3): cập nhật chuỗi ngày học (user_streaks) khi học viên có hoạt động học, và
// đóng băng chuỗi (freeze) mua bằng xu. Trước PR này chưa service nào ghi user_streaks (chỉ seed), nên đây là logic
// streak duy nhất; ngày tính theo giờ Việt Nam (vnZone) vì "hôm nay" của học viên là ngày VN, không phải ngày UTC.
type StreakService struct {
	db         *gorm.DB
	freezeCost int64
	now        func() time.Time

	// milestoneNotice (lane BE-TRACK): báo phụ huynh khi chạm mốc chuỗi — streak_milestone_notice.go.
	milestoneNotice achievementNoticeSender
}

func NewStreakService(db *gorm.DB, freezePriceCoins int64) *StreakService {
	if freezePriceCoins <= 0 {
		freezePriceCoins = defaultStreakFreezePrice
	}
	return &StreakService{db: db, freezeCost: freezePriceCoins, now: time.Now}
}

// defaultStreakFreezePrice: lưới an toàn khi cấu hình đặt giá <= 0 (miễn phí sẽ biến freeze thành vô hạn).
const defaultStreakFreezePrice = 50

const streakDateLayout = "2006-01-02"

// vnDay: ngày dương lịch VN của thời điểm at, dạng chuỗi YYYY-MM-DD (so sánh/ghi cột date không phụ thuộc múi giờ của
// kết nối DB).
func vnDay(at time.Time) string { return at.In(vnZone).Format(streakDateLayout) }

// daysBetween: số ngày từ a tới b (YYYY-MM-DD), có thể âm.
func daysBetween(a, b string) int {
	ta, _ := time.Parse(streakDateLayout, a)
	tb, _ := time.Parse(streakDateLayout, b)
	return int(tb.Sub(ta).Hours() / 24)
}

// lastDay: ngày học gần nhất đã lưu ("" nếu chưa có). Cột date được driver trả về là nửa đêm UTC của đúng ngày đó.
func lastDay(st *model.UserStreak) string {
	if st.LastCheckinDate == nil {
		return ""
	}
	return st.LastCheckinDate.UTC().Format(streakDateLayout)
}

// nextStreak là luật chuỗi ngày (hàm thuần để test ranh giới):
//   - cùng ngày hoặc ngày cũ hơn (sự kiện đến muộn): không đổi;
//   - ngày kế tiếp: +1;
//   - lỡ ĐÚNG 1 ngày (cách 2 ngày) và còn freeze: tiêu 1 freeze, chuỗi giữ nguyên rồi +1 cho hôm nay;
//   - còn lại (lỡ >= 2 ngày, hoặc lỡ 1 ngày mà hết freeze): bắt đầu lại từ 1.
func nextStreak(current, freezes int, last, today string) (newCurrent, newFreezes int, changed bool) {
	if last == "" {
		return 1, freezes, true
	}
	switch gap := daysBetween(last, today); {
	case gap <= 0:
		return current, freezes, false
	case gap == 1:
		return current + 1, freezes, true
	case gap == 2 && freezes > 0:
		return current + 1, freezes - 1, true
	default:
		return 1, freezes, true
	}
}

// effectiveCurrent: chuỗi hiển thị khi chưa có hoạt động mới. Cột current_streak chỉ được ghi khi có hoạt động, nên
// người nghỉ 5 ngày vẫn còn số cũ trong DB; ở đây tính chuỗi đã đứt chưa (đọc, không ghi).
func effectiveCurrent(st *model.UserStreak, today string) int {
	last := lastDay(st)
	if last == "" {
		return 0
	}
	gap := daysBetween(last, today)
	if gap <= 1 || (gap == 2 && st.FreezeCount > 0) {
		return st.CurrentStreak
	}
	return 0
}

// lockStreakTx tạo (nếu chưa có) rồi khoá FOR UPDATE dòng user_streaks của user, để hai hoạt động/hai lần mua song
// song không đọc cùng số cũ rồi ghi đè nhau.
func lockStreakTx(tx *gorm.DB, userID uuid.UUID) (*model.UserStreak, error) {
	if err := tx.Omit(clause.Associations).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "user_id"}}, DoNothing: true}).
		Create(&model.UserStreak{UserID: userID}).Error; err != nil {
		return nil, err
	}
	var st model.UserStreak
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("user_id = ?", userID).Take(&st).Error; err != nil {
		return nil, err
	}
	return &st, nil
}

// RecordActivity ghi nhận một hoạt động học lúc at (vd hoàn thành bài). Idempotent trong cùng ngày VN.
func (s *StreakService) RecordActivity(ctx context.Context, userID uuid.UUID, at time.Time) error {
	today := vnDay(at)
	reached := 0 // chuỗi mới sau khi ghi; 0 = không đổi
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		st, err := lockStreakTx(tx, userID)
		if err != nil {
			return err
		}
		current, freezes, changed := nextStreak(st.CurrentStreak, st.FreezeCount, lastDay(st), today)
		if !changed {
			return nil
		}
		longest := st.LongestStreak
		if current > longest {
			longest = current
		}
		reached = current
		return tx.Model(&model.UserStreak{}).Where("id = ?", st.ID).Updates(map[string]interface{}{
			"current_streak":    current,
			"longest_streak":    longest,
			"freeze_count":      freezes,
			"last_checkin_date": gorm.Expr("?::date", today),
			"total_checkins":    gorm.Expr("total_checkins + 1"),
			"updated_at":        s.now(),
		}).Error
	})
	if err == nil && reached > 0 {
		s.notifyStreakMilestone(ctx, userID, reached)
	}
	return err
}

// OnLessonCompleted: hook cho EnrollmentService. Lỗi streak không được làm hỏng việc lưu tiến độ bài học -> chỉ log.
func (s *StreakService) OnLessonCompleted(ctx context.Context, userID uuid.UUID, at time.Time) {
	if err := s.RecordActivity(ctx, userID, at); err != nil {
		log.Printf("[STREAK] cập nhật chuỗi ngày học user=%s thất bại: %v", userID, err)
	}
}

func (s *StreakService) GetMine(ctx context.Context, userID uuid.UUID) (*dto.StreakMeResponse, error) {
	var st model.UserStreak
	err := s.db.WithContext(ctx).Where("user_id = ?", userID).Take(&st).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	return &dto.StreakMeResponse{
		CurrentStreak:    effectiveCurrent(&st, vnDay(s.now())),
		LongestStreak:    st.LongestStreak,
		FreezeCount:      st.FreezeCount,
		FreezePriceCoins: s.freezeCost,
	}, nil
}

// PurchaseFreeze: trừ freezeCost xu (SPEND_STREAK_FREEZE) và +1 freeze trong MỘT transaction; thiếu xu -> 409
// INSUFFICIENT_COINS, không đổi gì.
func (s *StreakService) PurchaseFreeze(ctx context.Context, userID uuid.UUID) (*dto.StreakFreezePurchaseResponse, error) {
	var out dto.StreakFreezePurchaseResponse
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Khoá ví trước rồi tới streak — cùng thứ tự với mọi nhánh khác dùng hai dòng này, tránh deadlock.
		balance, err := spendCoinsTx(tx, userID, s.freezeCost, model.CoinTxSpendStreakFreeze, "streak_freeze", nil,
			fmt.Sprintf("Mua 1 lượt đóng băng chuỗi học (%d xu)", s.freezeCost))
		if err != nil {
			return err
		}
		st, err := lockStreakTx(tx, userID)
		if err != nil {
			return err
		}
		if err := tx.Model(&model.UserStreak{}).Where("id = ?", st.ID).
			Updates(map[string]interface{}{"freeze_count": gorm.Expr("freeze_count + 1"), "updated_at": s.now()}).Error; err != nil {
			return err
		}
		out = dto.StreakFreezePurchaseResponse{FreezeCount: st.FreezeCount + 1, CoinBalance: balance}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

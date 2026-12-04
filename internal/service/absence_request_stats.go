package service

import (
	"context"
	"fmt"
	"log"
	"math"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// Cảnh báo nghỉ nhiều (xem dto.AbsenceStatsDTO). Ngưỡng tính CẢ buổi đang xin; chỉ cảnh báo, không chặn.
const (
	absenceMonthlyWarnAt     = 3 // >= 3 buổi vắng trong tháng của buổi đang xin (mọi lớp)
	absenceClassRateWarnPct  = 20
	absenceClassRateMinCount = 2 // tỉ lệ chỉ cảnh báo khi đã có ít nhất 2 buổi vắng trong lớp
	absenceConsecutiveWarnAt = 3 // >= 3 buổi vắng liên tiếp trong lớp
)

// absenceStats tính thống kê vắng của học sinh nếu buổi sessionID cũng tính là vắng. "Số buổi của lớp" = mọi buổi chưa
// huỷ, chưa xoá của lớp (cả đã qua lẫn sắp tới). classRows (tuỳ chọn) là kết quả ClassSessionAbsences dùng lại khi tính
// cho nhiều đơn cùng lớp + học sinh.
func (s *AbsenceRequestService) absenceStats(ctx context.Context, studentID, sessionID, classID uuid.UUID, className string,
	sessionDate time.Time, classRows []repository.ClassSessionAbsence) (*dto.AbsenceStatsDTO, error) {
	repo := s.repo(s.db)
	if classRows == nil {
		rows, err := repo.ClassSessionAbsences(ctx, classID, studentID)
		if err != nil {
			return nil, fmt.Errorf("load class session absences: %w", err)
		}
		classRows = rows
	}
	absent := make([]bool, len(classRows))
	idx, classAbsences := -1, 0
	for i, r := range classRows {
		absent[i] = r.Absent || r.ID == sessionID
		if r.ID == sessionID {
			idx = i
		}
		if absent[i] {
			classAbsences++
		}
	}
	consecutive := 0
	if idx >= 0 {
		lo, hi := idx, idx
		for lo > 0 && absent[lo-1] {
			lo--
		}
		for hi+1 < len(absent) && absent[hi+1] {
			hi++
		}
		consecutive = hi - lo + 1
	}

	y, m, _ := sessionDate.Date()
	monthStart := time.Date(y, m, 1, 0, 0, 0, 0, time.UTC)
	monthAbsences, err := repo.CountAbsencesInRange(ctx, studentID, monthStart.Format("2006-01-02"),
		monthStart.AddDate(0, 1, 0).Format("2006-01-02"), sessionID)
	if err != nil {
		return nil, fmt.Errorf("count month absences: %w", err)
	}

	total := len(classRows)
	stats := &dto.AbsenceStatsDTO{
		Month: monthStart.Format("2006-01"), MonthAbsences: monthAbsences, ClassSessions: total,
		ClassAbsences: classAbsences, ConsecutiveAbsences: consecutive, Warnings: []dto.AbsenceWarningDTO{},
	}
	if total > 0 {
		stats.ClassAbsenceRate = math.Round(float64(classAbsences)/float64(total)*10000) / 10000
	}
	if monthAbsences >= absenceMonthlyWarnAt {
		stats.Warnings = append(stats.Warnings, dto.AbsenceWarningDTO{Code: dto.AbsenceWarningMonthly,
			Message: fmt.Sprintf("Đây sẽ là buổi vắng thứ %d trong tháng %02d/%d.", monthAbsences, int(m), y)})
	}
	// So nguyên (abs*100 >= pct*total) để 20% đúng biên, không lệch vì làm tròn số thực.
	if total > 0 && classAbsences >= absenceClassRateMinCount && classAbsences*100 >= absenceClassRateWarnPct*total {
		stats.Warnings = append(stats.Warnings, dto.AbsenceWarningDTO{Code: dto.AbsenceWarningClassRate,
			Message: fmt.Sprintf("Số buổi vắng ở lớp %s sẽ là %d/%d buổi (%d%%).", className, classAbsences, total,
				int(math.Round(float64(classAbsences)*100/float64(total))))})
	}
	if consecutive >= absenceConsecutiveWarnAt {
		stats.Warnings = append(stats.Warnings, dto.AbsenceWarningDTO{Code: dto.AbsenceWarningConsecutive,
			Message: fmt.Sprintf("Đây sẽ là %d buổi vắng liên tiếp ở lớp %s.", consecutive, className)})
	}
	return stats, nil
}

// attachStats gắn absence_stats cho từng đơn PENDING (để giảng viên thấy học sinh đã nghỉ bao nhiêu khi duyệt). Buổi của lớp được đọc
// một lần cho mỗi cặp (lớp, học sinh). Lỗi chỉ ghi log và bỏ trống stats: danh sách đơn vẫn phải trả được.
func (s *AbsenceRequestService) attachStats(ctx context.Context, items []*dto.AbsenceRequestDTO) {
	type key struct{ class, student uuid.UUID }
	cache := map[key][]repository.ClassSessionAbsence{}
	repo := s.repo(s.db)
	for _, it := range items {
		// Chỉ đơn còn chờ duyệt: thống kê "tính cả buổi này" chỉ có nghĩa khi buổi đang/sẽ được tính vắng, và giảng viên
		// chỉ cần nó lúc quyết định. Đơn đã xử lý/huỷ không tính lại (đỡ truy vấn, không thổi phồng số liệu).
		if it.Status != model.AbsenceRequestPending {
			continue
		}
		k := key{it.ClassID, it.StudentID}
		rows, ok := cache[k]
		if !ok {
			var err error
			rows, err = repo.ClassSessionAbsences(ctx, it.ClassID, it.StudentID)
			if err != nil {
				log.Printf("[AbsenceRequest] thống kê vắng lớp %s / học sinh %s: %v", it.ClassID, it.StudentID, err)
				continue
			}
			if rows == nil {
				rows = []repository.ClassSessionAbsence{}
			}
			cache[k] = rows
		}
		date, err := time.Parse("2006-01-02", it.SessionDate)
		if err != nil {
			continue
		}
		stats, err := s.absenceStats(ctx, it.StudentID, it.SessionID, it.ClassID, it.ClassName, date, rows)
		if err != nil {
			log.Printf("[AbsenceRequest] thống kê vắng đơn %s: %v", it.ID, err)
			continue
		}
		it.AbsenceStats = stats
	}
}

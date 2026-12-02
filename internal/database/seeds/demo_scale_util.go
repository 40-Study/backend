package seeds

import (
	"fmt"
	"hash/fnv"
	"math"
	"math/rand"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// demo_scale_util.go — công cụ dùng chung của bộ seed quy mô lớn (SeedDemoScale).
//
// Nguyên tắc idempotent: mọi bản ghi có UUID tất định suy ra từ khoá tự nhiên (scaleID) và được ghi bằng
// INSERT ... ON CONFLICT DO NOTHING theo lô. Chạy lại cho cùng dữ liệu thì không thêm gì, mà không phải
// tra cứu từng dòng (DB đích ở xa, mỗi lượt gọi tốn hàng trăm ms).

const (
	scaleBatchSize = 500
	// scaleWindowDays: dữ liệu trải trong chừng này ngày gần nhất (6 tháng).
	scaleWindowDays = 180
	// scalePlatformFeePercent: phí nền tảng chốt vào đơn, bằng đơn demo cũ (demoPlatformFeePercent).
	scalePlatformFeePercent = demoPlatformFeePercent
)

// scaleNS: namespace UUIDv5 cố định của dữ liệu seed quy mô lớn. Đổi giá trị này là tạo ra bộ dữ liệu khác.
var scaleNS = uuid.MustParse("6f1c0a52-3b7e-4d1a-9a55-2c9b7d1e8f40")

// scaleID trả UUID tất định cho (loại bản ghi, khoá tự nhiên).
func scaleID(kind string, parts ...string) uuid.UUID {
	return uuid.NewSHA1(scaleNS, []byte(kind+"|"+strings.Join(parts, "|")))
}

// scaleRand trả bộ sinh ngẫu nhiên có hạt cố định theo từng phần, nên thêm/bớt một phần không làm đổi phần khác.
func scaleRand(section string) *rand.Rand {
	h := fnv.New64a()
	_, _ = h.Write([]byte("fortex-scale-v1/" + section))
	return rand.New(rand.NewSource(int64(h.Sum64())))
}

// scaleStats đếm số dòng thật sự được thêm theo bảng (RowsAffected của ON CONFLICT DO NOTHING).
type scaleStats map[string]int64

// scaleTx: transaction của một phần seed, kèm bộ đếm.
type scaleTx struct {
	db    *gorm.DB
	stats scaleStats
}

// scaleInsert ghi rows theo lô, bỏ qua dòng đã có (khoá chính hoặc ràng buộc unique tự nhiên).
func scaleInsert[T any](t *scaleTx, table string, rows []T) error {
	if len(rows) == 0 {
		return nil
	}
	res := t.db.Omit(clause.Associations).Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(&rows, scaleBatchSize)
	if res.Error != nil {
		return fmt.Errorf("scale insert %s: %w", table, res.Error)
	}
	t.stats[table] += res.RowsAffected
	return nil
}

// scaleExec chạy một câu lệnh SQL tập hợp (đồng bộ cột dẫn xuất); chỉ ghi dòng thực sự đổi nên chạy lại là no-op.
func scaleExec(t *scaleTx, label, sql string, args ...interface{}) error {
	res := t.db.Exec(sql, args...)
	if res.Error != nil {
		return fmt.Errorf("scale %s: %w", label, res.Error)
	}
	t.stats[label] += res.RowsAffected
	return nil
}

// scaleHourWeights: trọng số giờ trong ngày (0-23): cao điểm buổi tối, thấp lúc rạng sáng.
var scaleHourWeights = []int{1, 1, 0, 0, 0, 0, 1, 2, 4, 5, 5, 5, 5, 4, 4, 5, 5, 6, 8, 10, 12, 12, 9, 4}

func scaleHour(r *rand.Rand) int {
	total := 0
	for _, w := range scaleHourWeights {
		total += w
	}
	n := r.Intn(total)
	for h, w := range scaleHourWeights {
		if n < w {
			return h
		}
		n -= w
	}
	return 20
}

// scaleGrowthTime lấy một thời điểm trong [from, to], dày dần về phía to (mật độ tăng tuyến tính: tăng trưởng đều),
// giờ trong ngày theo scaleHourWeights. Kết quả luôn nằm trong [from, to].
func scaleGrowthTime(r *rand.Rand, from, to time.Time) time.Time {
	if !to.After(from) {
		return to
	}
	span := to.Sub(from)
	t := from.Add(time.Duration(float64(span) * math.Sqrt(r.Float64())))
	return scaleAtRandomClock(r, t, from, to)
}

// scaleUniformTime lấy thời điểm đều trong [from, to].
func scaleUniformTime(r *rand.Rand, from, to time.Time) time.Time {
	if !to.After(from) {
		return to
	}
	t := from.Add(time.Duration(r.Float64() * float64(to.Sub(from))))
	return scaleAtRandomClock(r, t, from, to)
}

// scaleAtRandomClock giữ ngày của t (giờ Việt Nam), đặt giờ:phút:giây ngẫu nhiên rồi kẹp vào [from, to].
func scaleAtRandomClock(r *rand.Rand, t, from, to time.Time) time.Time {
	d := t.In(seedZone)
	out := time.Date(d.Year(), d.Month(), d.Day(), scaleHour(r), r.Intn(60), r.Intn(60), 0, seedZone)
	if out.After(to) {
		out = out.AddDate(0, 0, -1)
	}
	if out.Before(from) || out.After(to) {
		return t
	}
	return out
}

// scaleLater trả t cộng d, nhưng không vượt quá limit (mọi sự kiện đã xảy ra phải nằm trước hiện tại).
func scaleLater(t time.Time, d time.Duration, limit time.Time) time.Time {
	if out := t.Add(d); out.Before(limit) {
		return out
	}
	return limit
}

func scalePick[T any](r *rand.Rand, items []T) T { return items[r.Intn(len(items))] }

// scaleWeighted chọn chỉ số theo trọng số.
func scaleWeighted(r *rand.Rand, weights []float64) int {
	total := 0.0
	for _, w := range weights {
		total += w
	}
	x := r.Float64() * total
	for i, w := range weights {
		if x < w {
			return i
		}
		x -= w
	}
	return len(weights) - 1
}

func scaleChance(r *rand.Rand, p float64) bool { return r.Float64() < p }

func scaleBetween(r *rand.Rand, lo, hi int) int { return lo + r.Intn(hi-lo+1) }

func onConflictDoNothing() clause.OnConflict { return clause.OnConflict{DoNothing: true} }

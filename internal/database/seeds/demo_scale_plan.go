package seeds

import (
	"fmt"
	"math"
	"math/rand"
	"sort"
	"time"
)

// demo_scale_plan.go — kế hoạch mua/ghi danh: học viên nào học khoá nào, khi nào, mua qua đơn nào.
// Chỉ dựng trong bộ nhớ; orders/learning sinh bản ghi từ kế hoạch này nên số liệu luôn khớp nhau.

// scaleEnrollPerDay: số ghi danh trung bình mỗi ngày tuổi tài khoản (chỉnh để đích ~2.000 ghi danh cho 300 học viên).
const scaleEnrollPerDay = 0.097

type scaleEnroll struct {
	Student  *scaleUser
	Course   *scaleCourse
	At       time.Time // enrolled_at
	Purchase *scalePurchase
	Class    *scaleClass
	Refunded bool // đơn đã hoàn tiền: ghi danh bị gỡ (xoá mềm) như luồng hoàn tiền thật
}

// scalePurchase: một đơn hàng (giỏ 1-3 khoá). Status quyết định có ghi danh đi kèm hay không.
type scalePurchase struct {
	Key        string
	Student    *scaleUser
	Status     string // completed | refunded | expired | cancelled | pending | processing
	Courses    []*scaleCourse
	Enrolls    []*scaleEnroll
	Created    time.Time
	Paid       time.Time
	Live       bool // mốc thời gian theo giờ thật (đơn vừa tạo, còn hạn thanh toán)
	Discount   int64
	RefundedAt time.Time
	Voucher    *scaleVoucher
}

type scalePlan struct {
	enrolls   []*scaleEnroll
	purchases []*scalePurchase
	byCourse  map[*scaleCourse][]*scaleEnroll
}

func (w *scaleWorld) buildScalePlan() {
	r := scaleRand("plan")
	p := &scalePlan{byCourse: map[*scaleCourse][]*scaleEnroll{}}
	w.plan = p
	for _, s := range w.students {
		w.planStudentEnrollments(r, p, s)
	}
	sort.SliceStable(p.enrolls, func(i, j int) bool { return p.enrolls[i].At.Before(p.enrolls[j].At) })
	for _, e := range p.enrolls {
		p.byCourse[e.Course] = append(p.byCourse[e.Course], e)
	}
	w.planRefunds(r)
	w.planFailedPurchases(r)
}

// planStudentEnrollments: số ghi danh tăng theo "tuổi" tài khoản (tốc độ đều theo ngày nên tổng hoạt động tăng theo số học
// viên), thời điểm rải đều trong đời tài khoản; mỗi lần chọn khoá trong số khoá đã xuất bản tại lúc đó.
func (w *scaleWorld) planStudentEnrollments(r *rand.Rand, p *scalePlan, s *scaleUser) {
	age := w.now.Sub(s.User.CreatedAt).Hours() / 24
	if age < 1 && scaleChance(r, 0.7) {
		return
	}
	mean := (0.9 + scaleEnrollPerDay*age) * (0.7 + 0.6*s.Diligence)
	k := int(math.Round(mean * (0.5 + r.Float64())))
	limit := w.now.Add(-time.Hour)
	times := make([]time.Time, 0, k)
	for i := 0; i < k; i++ {
		t := scaleUniformTime(r, s.User.CreatedAt, limit)
		if i == 0 {
			t = s.User.CreatedAt.Add(time.Duration(r.ExpFloat64()*1.5*24) * time.Hour)
		}
		if t.Before(limit) {
			times = append(times, t)
		}
	}
	sort.Slice(times, func(i, j int) bool { return times[i].Before(times[j]) })
	chosen := map[*scaleCourse]bool{}
	var own []*scaleEnroll
	for _, t := range times {
		c := w.pickScaleCourseAt(r, s, t, chosen)
		if c == nil {
			continue
		}
		chosen[c] = true
		own = append(own, &scaleEnroll{Student: s, Course: c, At: scaleAtRandomClock(r, t, maxTime(s.User.CreatedAt, c.PublishedAt), limit)})
	}
	w.groupScalePurchases(r, p, s, own)
}

// pickScaleCourseAt chọn một khoá chưa học, đã xuất bản trước thời điểm t, theo độ phổ biến và lĩnh vực quan tâm.
func (w *scaleWorld) pickScaleCourseAt(r *rand.Rand, s *scaleUser, t time.Time, chosen map[*scaleCourse]bool) *scaleCourse {
	weights := make([]float64, len(w.courses))
	for i, c := range w.courses {
		if chosen[c] || c.PublishedAt.Add(12*time.Hour).After(t) {
			continue
		}
		weights[i] = c.Popularity
		if c.CategorySlug == scaleCategorySlugs[s.Interest] {
			weights[i] *= 3
		}
	}
	if sum(weights) == 0 {
		return nil
	}
	return w.courses[scaleWeighted(r, weights)]
}

func sum(xs []float64) (t float64) {
	for _, x := range xs {
		t += x
	}
	return t
}

// groupScalePurchases gộp các khoá trả phí mua gần nhau (trong 6 giờ) thành một giỏ hàng; khoá miễn phí ghi danh thẳng.
func (w *scaleWorld) groupScalePurchases(r *rand.Rand, p *scalePlan, s *scaleUser, own []*scaleEnroll) {
	var cur *scalePurchase
	n := 0
	for _, e := range own {
		p.enrolls = append(p.enrolls, e)
		if e.Course.Free {
			continue
		}
		if cur != nil && len(cur.Courses) < 3 && e.At.Sub(cur.Paid) < 6*time.Hour && scaleChance(r, 0.5) {
			e.At = cur.Paid
		} else {
			n++
			cur = &scalePurchase{Key: fmt.Sprintf("%s#%d", s.User.Email, n), Student: s, Status: "completed",
				Paid: e.At, Created: e.At.Add(-time.Duration(scaleBetween(r, 2, 12)) * time.Minute)}
			p.purchases = append(p.purchases, cur)
		}
		cur.Courses, cur.Enrolls, e.Purchase = append(cur.Courses, e.Course), append(cur.Enrolls, e), cur
	}
}

// planRefunds đánh dấu ~20 đơn một khoá, đã thanh toán trên 5 ngày, là đã hoàn tiền (ghi danh bị gỡ, không có tiến độ).
func (w *scaleWorld) planRefunds(r *rand.Rand) {
	done := 0
	for _, pu := range w.plan.purchases {
		if done >= 20 {
			return
		}
		if len(pu.Courses) == 1 && pu.Paid.Before(w.now.AddDate(0, 0, -5)) && scaleChance(r, 0.025) {
			pu.Status, pu.Enrolls[0].Refunded = "refunded", true
			done++
		}
	}
}

// planFailedPurchases thêm đơn không hoàn tất: hết hạn, tự huỷ, và vài đơn mới còn đang chờ thanh toán.
func (w *scaleWorld) planFailedPurchases(r *rand.Rand) {
	owned := map[*scaleUser]map[*scaleCourse]bool{}
	for _, e := range w.plan.enrolls {
		if owned[e.Student] == nil {
			owned[e.Student] = map[*scaleCourse]bool{}
		}
		owned[e.Student][e.Course] = true
	}
	paid := len(w.plan.purchases)
	targets := []struct {
		status string
		n      int
	}{{"expired", paid * 7 / 100}, {"cancelled", paid * 35 / 1000}, {"pending", 6}, {"processing", 4}}
	idx := 0
	for _, t := range targets {
		for i := 0; i < t.n; i++ {
			idx++
			s := w.students[r.Intn(len(w.students))]
			c := w.courses[scaleWeighted(r, w.coursePopularity())]
			if c.Free || owned[s][c] || s.User.CreatedAt.After(w.now.AddDate(0, 0, -2)) || c.PublishedAt.After(w.now.AddDate(0, 0, -2)) {
				continue
			}
			pu := &scalePurchase{Key: fmt.Sprintf("x%s#%d", s.User.Email, idx), Student: s, Status: t.status, Courses: []*scaleCourse{c}}
			lo := maxTime(s.User.CreatedAt, c.PublishedAt)
			if t.status == "pending" || t.status == "processing" {
				pu.Live, pu.Created = true, w.live.Add(-time.Duration(scaleBetween(r, 15, 600))*time.Minute)
			} else {
				pu.Created = scaleGrowthTime(r, lo, w.now.AddDate(0, 0, -2))
			}
			w.plan.purchases = append(w.plan.purchases, pu)
		}
	}
}

func (w *scaleWorld) coursePopularity() []float64 {
	out := make([]float64, len(w.courses))
	for i, c := range w.courses {
		out[i] = c.Popularity
	}
	return out
}

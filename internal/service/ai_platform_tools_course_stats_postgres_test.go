package service

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// completedOrder: đơn đã thanh toán của `student` cho một khoá, có phí nền tảng đã chốt, thanh toán lúc paidAt.
func (w *aiToolWorld) paidOrder(student model.User, c model.Course, price, fee int64, status string, paidAt time.Time) model.Order {
	w.t.Helper()
	o := model.Order{UserID: student.ID, OrderNumber: "AI-" + uuid.NewString(), Currency: "VND", Status: status,
		Subtotal: decimal.NewFromInt(price), TotalAmount: decimal.NewFromInt(price), PlatformFeeAmount: decimal.NewFromInt(fee), PaidAt: &paidAt}
	w.must(w.db.Create(&o).Error)
	w.must(w.db.Create(&model.OrderItem{OrderID: o.ID, CourseID: c.ID, Price: decimal.NewFromInt(price), FinalPrice: decimal.NewFromInt(price)}).Error)
	return o
}

func statCourses(t *testing.T, data map[string]interface{}) map[string]map[string]interface{} {
	t.Helper()
	out := map[string]map[string]interface{}{}
	rows, _ := data["courses"].([]interface{})
	for _, r := range rows {
		row := r.(map[string]interface{})
		out[row["title"].(string)] = row
	}
	return out
}

// Giảng viên thấy khoá mình sở hữu (kèm doanh thu khớp ví) và khoá được phân công dạy (không doanh thu); khoá của người
// khác không xuất hiện và không truy vấn được dù đúng id hay slug.
func TestAITools_CourseStats_TeacherScopeAndRevenueOwnership(t *testing.T) {
	w := newAIToolWorld(t)
	owner := w.teacher
	stranger := w.user("t2", "TEACHER")
	other := w.user("t3", "TEACHER")
	mine := w.course(owner, "Khoá của tôi", "published", 500000)
	assigned := w.course(other, "Khoá được phân công", "published", 300000)
	foreign := w.course(stranger, "Khoá bí mật của người khác", "published", 900000)
	w.class("Lớp dạy khoá người khác", "", &assigned.ID) // w.teacher được phân công dạy lớp của khoá `assigned`

	s1, s2, s3 := w.user("s1", "STUDENT"), w.user("s2", "STUDENT"), w.user("s3", "STUDENT")
	old := parentChildNow.AddDate(0, 0, -60)
	for _, s := range []model.User{s1, s2} {
		w.enroll(s, mine)
	}
	w.enroll(s3, mine)
	w.must(w.db.Model(&model.Enrollment{}).Where("user_id = ? AND course_id = ?", s3.ID, mine.ID).Update("enrolled_at", old).Error)
	w.must(w.db.Model(&model.Enrollment{}).Where("user_id = ? AND course_id = ?", s1.ID, mine.ID).Update("completed_at", parentChildNow).Error)
	w.enroll(s1, assigned)
	w.enroll(s1, foreign)
	// Ghi danh đã huỷ không tính.
	w.enroll(w.other, mine)
	w.must(w.db.Where("user_id = ? AND course_id = ?", w.other.ID, mine.ID).Delete(&model.Enrollment{}).Error)

	recent, ancient := parentChildNow.AddDate(0, 0, -5), parentChildNow.AddDate(0, 0, -60)
	w.paidOrder(s1, mine, 500000, 50000, "completed", recent)  // phần GV 450.000 trong kỳ
	w.paidOrder(s2, mine, 500000, 50000, "completed", ancient) // phần GV 450.000 ngoài kỳ 30 ngày
	w.paidOrder(s3, mine, 500000, 0, "refunded", recent)       // hoàn tiền: không tính
	w.paidOrder(s1, assigned, 300000, 30000, "completed", recent)
	w.paidOrder(s1, foreign, 900000, 90000, "completed", recent)

	res := w.wantOK(w.call("TEACHER", owner, "get_my_course_stats", nil))
	courses := statCourses(t, res)
	if len(courses) != 2 || courses["Khoá bí mật của người khác"] != nil {
		t.Fatalf("giảng viên chỉ thấy khoá sở hữu + được phân công, nhận %s", aiToolJSON(res))
	}
	m := courses["Khoá của tôi"]
	if m["role"] != "owner" || m["enrolled_students"] != 3.0 || m["new_enrollments"] != 2.0 || m["completed_students"] != 1.0 || m["completion_rate_percentage"] != 33.3 {
		t.Fatalf("số liệu khoá sở hữu sai: %s", aiToolJSON(m))
	}
	earn := m["earnings"].(map[string]interface{})
	if earn["total"] != 900000.0 || earn["in_period"] != 450000.0 || earn["paid_orders"] != 2.0 || earn["paid_orders_in_period"] != 1.0 {
		t.Fatalf("doanh thu khoá sở hữu sai: %s", aiToolJSON(earn))
	}
	// Khớp ví giảng viên (cùng công thức chia phí).
	wallet, err := repository.NewWalletRepository(w.db).GetTeacherEarnings(owner.ID)
	w.must(err)
	if got := decimal.NewFromFloat(earn["total"].(float64)); !got.Equal(wallet.TotalEarnings) {
		t.Fatalf("doanh thu khoá %s phải bằng total_earnings của ví %s", got, wallet.TotalEarnings)
	}
	a := courses["Khoá được phân công"]
	if a["role"] != "assigned" || a["enrolled_students"] != 1.0 {
		t.Fatalf("khoá được phân công sai: %s", aiToolJSON(a))
	}
	if _, has := a["earnings"]; has {
		t.Fatalf("khoá chỉ được phân công dạy không được có doanh thu: %s", aiToolJSON(a))
	}

	// Chọn khoá bằng id hoặc slug; khoá người khác -> not_found và không lộ tên.
	one := w.wantOK(w.call("TEACHER", owner, "get_my_course_stats", map[string]interface{}{"course": mine.Slug}))
	if len(statCourses(t, one)) != 1 {
		t.Fatalf("chọn theo slug phải ra đúng 1 khoá: %s", aiToolJSON(one))
	}
	for _, ref := range []string{foreign.ID.String(), foreign.Slug, uuid.NewString(), "khong-co-slug-nay"} {
		denied := w.call("TEACHER", owner, "get_my_course_stats", map[string]interface{}{"course": ref})
		w.wantCode(denied, AIToolNotFound)
		w.wantNoLeak(denied, foreign.Title, "900000")
	}
	// Người ngoài cuộc không thấy khoá nào của w.teacher.
	if got := statCourses(t, w.wantOK(w.call("TEACHER", w.user("t4", "TEACHER"), "get_my_course_stats", nil))); len(got) != 0 {
		t.Fatalf("giảng viên không dạy khoá nào phải nhận danh sách rỗng, nhận %v", got)
	}
	// Không lộ tên, email học viên.
	w.wantNoLeak(res, s1.Email, s2.Email, s3.Email, "40study.test", s1.UserName)
}

func TestAITools_CourseStats_PeriodAndRoleGates(t *testing.T) {
	w := newAIToolWorld(t)
	c := w.course(w.teacher, "Khoá kỳ hạn", "published", 100000)
	s := w.user("s", "STUDENT")
	w.enroll(s, c)
	w.must(w.db.Model(&model.Enrollment{}).Where("user_id = ?", s.ID).Update("enrolled_at", parentChildNow.AddDate(0, 0, -45)).Error)
	w.paidOrder(s, c, 100000, 10000, "completed", parentChildNow.AddDate(0, 0, -45))

	row := func(period string) map[string]interface{} {
		args := map[string]interface{}{}
		if period != "" {
			args["period"] = period
		}
		return statCourses(t, w.wantOK(w.call("TEACHER", w.teacher, "get_my_course_stats", args)))["Khoá kỳ hạn"]
	}
	if r := row("30d"); r["new_enrollments"] != 0.0 || r["earnings"].(map[string]interface{})["in_period"] != 0.0 {
		t.Fatalf("30d phải loại ghi danh/đơn 45 ngày trước: %s", aiToolJSON(r))
	}
	if r := row("90d"); r["new_enrollments"] != 1.0 || r["earnings"].(map[string]interface{})["in_period"] != 90000.0 {
		t.Fatalf("90d phải gồm ghi danh/đơn 45 ngày trước: %s", aiToolJSON(r))
	}
	if r := row("all"); r["new_enrollments"] != 1.0 {
		t.Fatalf("all phải gồm mọi ghi danh: %s", aiToolJSON(r))
	}
	w.wantCode(w.call("TEACHER", w.teacher, "get_my_course_stats", map[string]interface{}{"period": "1y"}), AIToolInvalidArgs)

	// Học sinh và phụ huynh không dùng được tool giảng viên.
	w.wantCode(w.call("STUDENT", s, "get_my_course_stats", nil), AIToolPermissionDenied)
	w.wantCode(w.call("PARENT", w.parent, "get_my_course_stats", nil), AIToolPermissionDenied)

	// Admin phải chỉ rõ khoá, rồi xem được số liệu (kèm doanh thu của chủ khoá).
	admin := w.user("a", "TEACHER")
	w.wantCode(w.call("ADMIN", admin, "get_my_course_stats", nil), AIToolInvalidArgs)
	adminView := statCourses(t, w.wantOK(w.call("ADMIN", admin, "get_my_course_stats", map[string]interface{}{"course": c.ID.String(), "period": "all"})))
	if r := adminView["Khoá kỳ hạn"]; r == nil || r["enrolled_students"] != 1.0 || r["earnings"].(map[string]interface{})["total"] != 90000.0 {
		t.Fatalf("admin xem khoá bất kỳ: %s", aiToolJSON(adminView))
	}
	w.wantCode(w.call("ADMIN", admin, "get_my_course_stats", map[string]interface{}{"course": uuid.NewString()}), AIToolNotFound)
}

// Studio dùng cùng nguồn: giáo viên thấy khoá của mình, không thấy khoá người khác; admin chỉ thấy khoá đang gắn.
func TestOpenDesignWorkspace_CourseStatsScope(t *testing.T) {
	w := newAIToolWorld(t)
	mine := w.course(w.teacher, "Khoá Studio của tôi", "published", 200000)
	foreign := w.course(w.user("t2", "TEACHER"), "Khoá Studio người khác", "published", 200000)
	s := w.user("s", "STUDENT")
	w.enroll(s, mine)
	w.enroll(s, foreign)
	w.paidOrder(s, mine, 200000, 20000, "completed", time.Now())

	ws := NewOpenDesignWorkspace(w.db, nil, nil)
	stats, err := ws.CourseStats(w.ctx, w.teacher.ID, nil)
	w.must(err)
	if stats == nil || len(stats.Courses) != 1 || stats.Courses[0].Title != "Khoá Studio của tôi" || stats.Courses[0].Earnings == nil ||
		stats.Courses[0].Earnings.Total != 180000 || stats.Courses[0].EnrolledStudents != 1 {
		t.Fatalf("Studio phải chỉ thấy khoá của giáo viên: %s", aiToolJSON(stats))
	}
	if strings.Contains(aiToolJSON(stats), "người khác") {
		t.Fatalf("Studio lộ khoá người khác")
	}
	none, err := ws.AsAdmin().CourseStats(w.ctx, w.teacher.ID, nil)
	w.must(err)
	if none != nil {
		t.Fatalf("admin không gắn khoá nào thì không có số liệu: %s", aiToolJSON(none))
	}
	attached, err := ws.AsAdmin().CourseStats(w.ctx, w.teacher.ID, []uuid.UUID{foreign.ID})
	w.must(err)
	if attached == nil || len(attached.Courses) != 1 || attached.Courses[0].Title != "Khoá Studio người khác" {
		t.Fatalf("admin xem khoá đã gắn: %s", aiToolJSON(attached))
	}
}

// Khoá cũ (ngoài 30 khoá mới cập nhật nhất) vẫn chọn được bằng id hoặc slug; khoá người khác vẫn không.
func TestAITools_CourseStats_OldCourseBeyondListLimitStillResolves(t *testing.T) {
	w := newAIToolWorld(t)
	oldest := w.course(w.teacher, "Khoá cũ nhất", "published", 100000)
	for i := 0; i < courseStatsLimit+2; i++ {
		w.course(w.teacher, "Khoá mới "+uuid.NewString()[:6], "published", 100000)
	}
	foreign := w.course(w.user("t2", "TEACHER"), "Khoá người khác cũ", "published", 100000)
	w.must(w.db.Model(&model.Course{}).Where("id = ?", oldest.ID).Update("updated_at", parentChildNow.AddDate(-1, 0, 0)).Error)

	all := statCourses(t, w.wantOK(w.call("TEACHER", w.teacher, "get_my_course_stats", nil)))
	if len(all) != courseStatsLimit || all["Khoá cũ nhất"] != nil {
		t.Fatalf("danh sách không có ref bị cắt ở %d khoá mới nhất, nhận %d", courseStatsLimit, len(all))
	}
	for _, ref := range []string{oldest.Slug, oldest.ID.String(), strings.ToUpper(oldest.ID.String())} {
		one := statCourses(t, w.wantOK(w.call("TEACHER", w.teacher, "get_my_course_stats", map[string]interface{}{"course": ref})))
		if len(one) != 1 || one["Khoá cũ nhất"] == nil {
			t.Fatalf("khoá cũ phải tìm ra bằng %q: %v", ref, one)
		}
	}
	w.wantCode(w.call("TEACHER", w.teacher, "get_my_course_stats", map[string]interface{}{"course": foreign.Slug}), AIToolNotFound)
}

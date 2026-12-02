package seeds

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"study.com/v1/internal/model"
)

// demo_scale_notifications.go — thông báo cho học viên, phụ huynh và giáo viên, sinh từ sự kiện thật đã có (đơn đã thanh
// toán, chứng chỉ, huy hiệu, điểm danh của con, yêu cầu rút tiền); cộng với wishlist. Tỉ lệ đã đọc giảm dần theo độ mới.

// Giá trị notification_type (khớp model.NotificationTypes); model chỉ khai báo hằng cho một số loại.
const (
	noticePaymentSuccess = "payment_success"
	noticePaymentFailed  = "payment_failed"
	noticeCertificate    = "certificate_earned"
	noticeLessonReminder = "lesson_reminder"
	noticeAchievement    = "achievement"
	noticePromotion      = "promotion"
	noticeSystem         = "system"
	noticeCourseUpdate   = "course_update"
)

type scaleNotifier struct {
	w    *scaleWorld
	r    *rand.Rand
	rows []model.Notification
	seq  int
}

func (n *scaleNotifier) add(u *scaleUser, typ, title, content, refType string, ref *uuid.UUID, at time.Time, data interface{}) {
	n.addTo(u.User.ID, typ, title, content, refType, ref, at, data)
}

func (n *scaleNotifier) addTo(userID uuid.UUID, typ, title, content, refType string, ref *uuid.UUID, at time.Time, data interface{}) {
	n.seq++
	if at.After(n.w.now) {
		at = n.w.now
	}
	age := n.w.now.Sub(at).Hours() / 24
	pRead := 0.25
	if age > 14 {
		pRead = 0.92
	} else if age > 3 {
		pRead = 0.6
	}
	row := model.Notification{ID: scaleID("notification", fmt.Sprint(n.seq), userID.String(), typ), CreatedAt: at, UserID: userID,
		Title: title, Content: content, NotificationType: typ, ReferenceID: ref}
	if refType != "" {
		row.ReferenceType = ptr(refType)
	}
	if scaleChance(n.r, pRead) {
		readAt := scaleLater(at, time.Duration(scaleBetween(n.r, 1, 40))*time.Hour, n.w.now)
		row.IsRead, row.ReadAt = true, &readAt
	}
	if data != nil {
		if raw, err := json.Marshal(data); err == nil {
			row.Data = datatypes.JSON(raw)
		}
	}
	n.rows = append(n.rows, row)
}

func (w *scaleWorld) buildScaleNotifications(eng *scaleEngagement, rv *scaleReviewRows) []model.Notification {
	n := &scaleNotifier{w: w, r: scaleRand("notifications")}
	orderOf := map[string]model.Order{}
	for _, o := range w.orders.orders {
		orderOf[o.ID.String()] = o
	}
	for _, pu := range w.plan.purchases {
		o := orderOf[scaleID("order", pu.Key).String()]
		switch pu.Status {
		case "completed":
			n.add(pu.Student, noticePaymentSuccess, "Thanh toán thành công",
				fmt.Sprintf("Đơn hàng %s đã được thanh toán thành công. Bạn đã được ghi danh vào khoá \"%s\".", o.OrderNumber, pu.Courses[0].Title), "order", &o.ID, pu.Paid.Add(30*time.Second), nil)
		case "expired":
			n.add(pu.Student, noticePaymentFailed, "Đơn hàng đã hết hạn",
				fmt.Sprintf("Đơn hàng %s chưa được thanh toán trong thời hạn nên đã tự động đóng. Bạn có thể đặt lại bất cứ lúc nào.", o.OrderNumber), "order", &o.ID, o.UpdatedAt, nil)
		}
	}
	for _, e := range w.plan.enrolls {
		if res := w.learn.done[e]; res != nil && res.Finished {
			id := scaleID("certificate", scaleID("enrollment", e.Student.User.Email, e.Course.Slug).String())
			n.add(e.Student, noticeCertificate, "Bạn đã nhận chứng chỉ mới",
				fmt.Sprintf("Chúc mừng! Bạn đã hoàn thành khoá \"%s\" và nhận chứng chỉ.", e.Course.Title), "certificate", &id, res.CompletedAt.Add(time.Minute), nil)
		} else if res != nil && res.Completed > 0 && w.now.Sub(res.Last) > 6*24*time.Hour && scaleChance(n.r, 0.25) {
			id := e.Course.ID
			n.add(e.Student, noticeLessonReminder, "Đã lâu bạn chưa học tiếp",
				fmt.Sprintf("Bạn đang học dở khoá \"%s\". Dành 15 phút hôm nay để học tiếp bài kế nhé!", e.Course.Title), "course", &id, res.Last.Add(5*24*time.Hour), nil)
		}
	}
	w.scaleAchievementNotices(n, eng)
	w.scalePromoNotices(n)
	w.scaleParentNotices(n)
	w.scaleTeacherNotices(n, rv)
	return n.rows
}

func (w *scaleWorld) scaleAchievementNotices(n *scaleNotifier, eng *scaleEngagement) {
	names := map[string]string{"buoc-chan-dau-tien": "Bước chân đầu tiên", "hoc-vien-cham-chi": "Học viên chăm chỉ", "hoan-thanh-khoa-dau-tien": "Về đích lần đầu",
		"nguoi-danh-gia": "Người góp ý", "chuoi-7-ngay": "Chuỗi 7 ngày"}
	// Duyệt theo thứ tự học viên (không duyệt map) để thứ tự thông báo và dãy số ngẫu nhiên ổn định giữa các lần chạy.
	for _, s := range w.students {
		for _, a := range eng.achieved[s] {
			id := w.base.achievements[a.Slug]
			n.add(s, noticeAchievement, "Huy hiệu mới", fmt.Sprintf("Bạn vừa đạt huy hiệu \"%s\". Tiếp tục phát huy nhé!", names[a.Slug]), "achievement", &id, a.At.Add(time.Minute), nil)
		}
	}
}

func (w *scaleWorld) scalePromoNotices(n *scaleNotifier) {
	for i, s := range w.students {
		if i%3 == 0 && s.User.CreatedAt.Before(w.now.AddDate(0, 0, -20)) {
			n.add(s, noticePromotion, "Sale giữa tháng: giảm 20%",
				"Nhập mã SALEGIUATHANG20 để giảm 20% (tối đa 250.000 ₫) cho đơn từ 300.000 ₫. Chương trình chỉ diễn ra trong một tuần.", "", nil, w.now.AddDate(0, 0, -26).Add(8*time.Hour), nil)
		}
		if i%4 == 1 {
			n.add(s, noticePromotion, "Quà chào bạn mới",
				"Tặng bạn mã CHAOBANMOI15 giảm 15% (tối đa 150.000 ₫) cho đơn hàng đầu tiên.", "", nil, s.User.CreatedAt.Add(time.Hour), nil)
		}
	}
}

// scaleParentNotices: thông báo điểm danh (vắng/muộn) và huy hiệu của con, chỉ gửi cho phụ huynh liên kết active có quyền xem.
func (w *scaleWorld) scaleParentNotices(n *scaleNotifier) {
	parentsOf := map[uuid.UUID][]model.ParentStudentRelation{}
	for _, rel := range w.rels {
		if rel.Status == model.ParentStudentStatusActive {
			parentsOf[rel.StudentUserID] = append(parentsOf[rel.StudentUserID], rel)
		}
	}
	nameOf := map[uuid.UUID]string{}
	for _, s := range w.kids {
		nameOf[s.User.ID] = s.Person.Given
	}
	for _, a := range w.attendance {
		if a.Status != model.AttendanceAbsent && a.Status != model.AttendanceLate || !scaleChance(n.r, 0.5) {
			continue
		}
		for _, rel := range parentsOf[a.StudentID] {
			if !rel.CanViewAttendance {
				continue
			}
			sid, child := a.SessionID, nameOf[a.StudentID]
			data := map[string]interface{}{"child_id": a.StudentID, "child_name": child, "session_id": sid}
			if a.Status == model.AttendanceAbsent {
				n.addTo(rel.ParentUserID, model.NotificationTypeChildAbsent, "Con vắng buổi học", fmt.Sprintf("%s đã vắng mặt ở một buổi học.", child), "user", &a.StudentID, a.CreatedAt.Add(10*time.Minute), data)
			} else {
				data["late_minutes"] = a.LateMinutes
				n.addTo(rel.ParentUserID, model.NotificationTypeChildLate, "Con đi học muộn", fmt.Sprintf("%s đã đi muộn %d phút ở một buổi học.", child, a.LateMinutes), "user", &a.StudentID, a.CreatedAt.Add(10*time.Minute), data)
			}
		}
	}
}

func (w *scaleWorld) scaleTeacherNotices(n *scaleNotifier, rv *scaleReviewRows) {
	teacherOf := map[uuid.UUID]*scaleUser{}
	for _, t := range w.teachers {
		teacherOf[t.User.ID] = t
	}
	for _, p := range w.payouts {
		if t := teacherOf[p.InstructorID]; t != nil && p.ProcessedAt != nil {
			msg := map[string]string{model.PayoutStatusCompleted: "đã được chuyển khoản thành công", model.PayoutStatusApproved: "đã được duyệt, đang chờ chuyển khoản", model.PayoutStatusRejected: "bị từ chối"}[p.Status]
			if msg != "" {
				n.add(t, noticeSystem, "Cập nhật yêu cầu rút tiền", fmt.Sprintf("Yêu cầu rút %s ₫ của bạn %s.", scaleVnd(p.Amount.IntPart()), msg), "payout", &p.ID, p.ProcessedAt.Add(time.Minute), nil)
			}
		}
	}
	courseOf := map[uuid.UUID]*scaleCourse{}
	for _, c := range w.courses {
		courseOf[c.ID] = c
	}
	for _, r := range rv.reviews {
		if c := courseOf[r.CourseID]; c != nil && c.Teacher != nil && r.Rating == 5 && scaleChance(n.r, 0.3) {
			id := r.CourseID
			n.add(c.Teacher, noticeCourseUpdate, "Đánh giá mới cho khoá học", fmt.Sprintf("Khoá \"%s\" vừa nhận thêm một đánh giá 5 sao.", c.Title), "course", &id, r.CreatedAt.Add(time.Minute), nil)
		}
	}
}

func scaleVnd(v int64) string {
	s := fmt.Sprint(v)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "." + s[i:]
	}
	return s
}

func (w *scaleWorld) buildScaleWishlists(r *rand.Rand) []model.Wishlist {
	var out []model.Wishlist
	owned := map[*scaleUser]map[*scaleCourse]bool{}
	for _, e := range w.plan.enrolls {
		if owned[e.Student] == nil {
			owned[e.Student] = map[*scaleCourse]bool{}
		}
		owned[e.Student][e.Course] = true
	}
	for _, s := range w.students {
		if !scaleChance(r, 0.38) {
			continue
		}
		if owned[s] == nil {
			owned[s] = map[*scaleCourse]bool{}
		}
		for k := scaleBetween(r, 1, 3); k > 0; k-- {
			c := w.courses[scaleWeighted(r, w.coursePopularity())]
			if owned[s][c] || c.Free || c.PublishedAt.After(w.now.AddDate(0, 0, -3)) {
				continue
			}
			owned[s][c] = true
			at := scaleUniformTime(r, maxTime(s.User.CreatedAt, c.PublishedAt), w.now.Add(-time.Hour))
			out = append(out, model.Wishlist{ID: scaleID("wishlist", s.User.Email, c.Slug), CreatedAt: at, UserID: s.User.ID, CourseID: c.ID})
		}
	}
	return out
}

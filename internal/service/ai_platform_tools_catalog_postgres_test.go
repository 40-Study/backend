package service

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

const aiPaidLessonSecret = "NOI-DUNG-TRA-PHI-7f3a: công thức đệ quy đuôi chỉ dành cho học viên đã đăng ký."

// Học viên chưa ghi danh: không có chữ nào của bài trả phí; bài học thử và học viên đã ghi danh thì đọc được.
func TestAITools_LessonContent_EnrollmentGate(t *testing.T) {
	w := newAIToolWorld(t)
	course := w.course(w.teacher, "Lập trình Python cơ bản", model.CourseStatusPublished, 500000)
	paid := w.lesson(course, "Đệ quy", "<p>"+aiPaidLessonSecret+"</p><p>Đoạn hai nói về vòng lặp for.</p>", false)
	preview := w.lesson(course, "Giới thiệu khoá", "<h2>Chào mừng</h2><p>Bài học thử miễn phí về biến.</p>", true)
	quiz := "Kiểm tra nhanh"
	w.must(w.db.Create(&model.LessonContent{LessonID: paid.ID, Type: "quiz", Title: &quiz, DisplayOrder: 2}).Error)
	w.enroll(w.child, course)
	lessonArgs := func(l model.Lesson) map[string]interface{} { return map[string]interface{}{"lesson_id": l.ID.String()} }

	denied := w.call("STUDENT", w.other, "get_lesson_content", lessonArgs(paid))
	w.wantCode(denied, AIToolNotEnrolled)
	w.wantNoLeak(denied, "NOI-DUNG-TRA-PHI", "đệ quy đuôi")

	free := w.wantOK(w.call("STUDENT", w.other, "get_lesson_content", lessonArgs(preview)))
	if !strings.Contains(free["content"].(string), "Bài học thử miễn phí về biến") || free["is_free_preview"] != true {
		t.Fatalf("bài học thử phải đọc được khi chưa ghi danh, nhận %s", aiToolJSON(free))
	}

	enrolled := w.wantOK(w.call("STUDENT", w.child, "get_lesson_content", lessonArgs(paid)))
	content := enrolled["content"].(string)
	if !strings.Contains(content, aiPaidLessonSecret) || strings.Contains(content, "<p>") {
		t.Fatalf("học viên đã ghi danh phải đọc được bài dạng văn bản thuần, nhận %q", content)
	}
	if items := enrolled["items"].([]map[string]interface{}); len(items) != 2 || items[1]["type"] != "quiz" {
		t.Fatalf("mục trắc nghiệm chỉ góp tiêu đề, nhận %s", aiToolJSON(items))
	}
	focused := w.wantOK(w.call("STUDENT", w.child, "get_lesson_content", map[string]interface{}{"lesson_id": paid.ID.String(), "query": "vong lap for"}))
	if focused["matched_paragraphs"] != 1 || !strings.Contains(focused["content"].(string), "vòng lặp for") || strings.Contains(focused["content"].(string), "đệ quy đuôi") {
		t.Fatalf("query không dấu phải chọn đúng đoạn khớp, nhận %s", aiToolJSON(focused))
	}

	// Chủ khoá và admin đọc được; giảng viên khác thì như người chưa ghi danh.
	w.wantOK(w.call("TEACHER", w.teacher, "get_lesson_content", lessonArgs(paid)))
	w.wantOK(w.call("ADMIN", w.other, "get_lesson_content", lessonArgs(paid)))
	otherTeacher := w.user("t2", "TEACHER")
	w.wantCode(w.call("TEACHER", otherTeacher, "get_lesson_content", lessonArgs(paid)), AIToolNotEnrolled)
	// Giảng viên được phân công lớp ĐANG HOẠT ĐỘNG gắn với khoá này đọc được dù không phải chủ khoá.
	assign := func(teacher model.User, class model.Class) {
		w.must(w.db.Create(&class).Error)
		w.must(w.db.Create(&model.TeacherClass{TeacherID: teacher.ID, ClassID: class.ID, Role: "assistant"}).Error)
	}
	assign(otherTeacher, model.Class{Name: "Lớp Python tối", Status: "active", CourseID: &course.ID})
	viaClass := w.wantOK(w.call("TEACHER", otherTeacher, "get_lesson_content", lessonArgs(paid)))
	if !strings.Contains(viaClass["content"].(string), aiPaidLessonSecret) {
		t.Fatalf("giảng viên của lớp đang hoạt động phải đọc được bài, nhận %s", aiToolJSON(viaClass))
	}
	// Lớp đã lưu trữ, lớp nháp, lớp đã qua ngày kết thúc: không mở được bài.
	past := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	for name, class := range map[string]model.Class{
		"lớp đã lưu trữ":           {Name: "Lớp cũ", Status: "archived", CourseID: &course.ID},
		"lớp nháp":                 {Name: "Lớp nháp", Status: "draft", CourseID: &course.ID},
		"lớp đã qua ngày kết thúc": {Name: "Lớp hết hạn", Status: "active", CourseID: &course.ID, EndDate: &past},
	} {
		formerTeacher := w.user("t-"+uuid.NewString()[:6], "TEACHER")
		assign(formerTeacher, class)
		res := w.call("TEACHER", formerTeacher, "get_lesson_content", lessonArgs(paid))
		w.wantCode(res, AIToolNotEnrolled)
		w.wantNoLeak(res, "NOI-DUNG-TRA-PHI")
		t.Log("đã từ chối:", name)
	}
	// Lớp đang hoạt động nhưng khoá chưa xuất bản: cổng "khoá nháp" vẫn giữ, giảng viên của lớp nhận not_found.
	unpublished := w.course(w.teacher, "Khoá chưa mở", model.CourseStatusDraft, 0)
	unpublishedLesson := w.lesson(unpublished, "Bài chưa mở", "<p>BAI-CHUA-XUAT-BAN</p>", false)
	assign(otherTeacher, model.Class{Name: "Lớp của khoá chưa mở", Status: "active", CourseID: &unpublished.ID})
	gated := w.call("TEACHER", otherTeacher, "get_lesson_content", lessonArgs(unpublishedLesson))
	w.wantCode(gated, AIToolNotFound)
	w.wantNoLeak(gated, "BAI-CHUA-XUAT-BAN")
	// Khoá của đối tác hết hạn phí sàn: cổng khoá đối tác vẫn giữ với giảng viên của lớp.
	lockedPartner := w.user("t-locked", "TEACHER")
	lockedCourse := w.course(lockedPartner, "Khoá của đối tác hết hạn", model.CourseStatusPublished, 100000)
	lockedLesson := w.lesson(lockedCourse, "Bài của đối tác", "<p>BAI-CUA-DOI-TAC-BI-KHOA</p>", false)
	tier := model.PlatformFeeTier{Target: "TEACHER", Name: "Gói thử", Scale: "nhỏ"}
	w.must(w.db.Create(&tier).Error)
	w.must(w.db.Create(&model.PlatformSubscription{OwnerType: "TEACHER", OwnerID: lockedPartner.ID, TierID: tier.ID,
		PaidUntil: time.Now().Add(-24 * time.Hour)}).Error)
	assign(otherTeacher, model.Class{Name: "Lớp của khoá đối tác", Status: "active", CourseID: &lockedCourse.ID})
	partnerGated := w.call("TEACHER", otherTeacher, "get_lesson_content", lessonArgs(lockedLesson))
	w.wantCode(partnerGated, AIToolUnavailable)
	w.wantNoLeak(partnerGated, "BAI-CUA-DOI-TAC-BI-KHOA")

	// Bài của khoá chưa xuất bản: người ngoài nhận not_found, kể cả bài đánh dấu học thử.
	draft := w.course(w.teacher, "Khoá nháp", model.CourseStatusDraft, 0)
	draftLesson := w.lesson(draft, "Bài nháp", "<p>BAN-NHAP-BI-MAT</p>", true)
	hidden := w.call("STUDENT", w.other, "get_lesson_content", lessonArgs(draftLesson))
	w.wantCode(hidden, AIToolNotFound)
	w.wantNoLeak(hidden, "BAN-NHAP-BI-MAT")
}

// Tổng quan khoá: thông tin công khai + đề cương (tiêu đề, cờ học thử) + viewer_enrolled; không có nội dung bài.
func TestAITools_CourseOverview_PublicFieldsOnly(t *testing.T) {
	w := newAIToolWorld(t)
	course := w.course(w.teacher, "Lập trình Python cơ bản", model.CourseStatusPublished, 500000)
	w.lesson(course, "Đệ quy", "<p>"+aiPaidLessonSecret+"</p>", false)
	w.lesson(course, "Giới thiệu khoá", "<p>Bài học thử.</p>", true)
	w.enroll(w.child, course)

	for _, ref := range []string{course.ID.String(), course.Slug} {
		out := w.wantOK(w.call("STUDENT", w.other, "get_course_overview", map[string]interface{}{"course": ref}))
		if out["viewer_enrolled"] != false || out["title"] != course.Title || len(out["outline"].([]map[string]interface{})) != 2 {
			t.Fatalf("tổng quan cho người chưa ghi danh sai, nhận %s", aiToolJSON(out))
		}
		w.wantNoLeak(out, "NOI-DUNG-TRA-PHI", "Bài học thử.", w.teacher.Email, "40study.test")
	}
	if out := w.wantOK(w.call("STUDENT", w.child, "get_course_overview", map[string]interface{}{"course": course.Slug})); out["viewer_enrolled"] != true {
		t.Fatalf("học viên đã ghi danh phải có viewer_enrolled=true")
	}
	w.wantOK(w.call("PARENT", w.parent, "get_course_overview", map[string]interface{}{"course": course.Slug}))

	for _, status := range []string{model.CourseStatusDraft, model.CourseStatusPendingReview, model.CourseStatusRejected, model.CourseStatusArchived} {
		private := w.course(w.teacher, "Khoá riêng "+status, status, 0)
		for _, ref := range []string{private.ID.String(), private.Slug} {
			w.wantCode(w.call("STUDENT", w.other, "get_course_overview", map[string]interface{}{"course": ref}), AIToolNotFound)
		}
		w.wantOK(w.call("TEACHER", w.teacher, "get_course_overview", map[string]interface{}{"course": private.ID.String()}))
		w.wantOK(w.call("ADMIN", w.other, "get_course_overview", map[string]interface{}{"course": private.ID.String()}))
	}
	w.wantCode(w.call("STUDENT", w.other, "get_course_overview", map[string]interface{}{"course": "khong-co-khoa-nay"}), AIToolNotFound)
}

// Hồ sơ giảng viên: chỉ phần công khai, tìm được theo tên không dấu; không có email/số điện thoại.
func TestAITools_TeacherProfile_PublicOnly(t *testing.T) {
	w := newAIToolWorld(t)
	name, phone := "Nguyễn Thị Hồng Ánh", "0912345678"
	w.must(w.db.Model(&model.User{}).Where("id = ?", w.teacher.ID).Updates(map[string]interface{}{"full_name": name, "phone": phone}).Error)
	course := w.course(w.teacher, "Toán tư duy lớp 5", model.CourseStatusPublished, 300000)
	w.course(w.teacher, "Khoá nháp của cô", model.CourseStatusDraft, 0)

	for _, ref := range []string{w.teacher.ID.String(), "hong anh", "Nguyễn Thị Hồng Ánh"} {
		out := w.wantOK(w.call("PARENT", w.parent, "get_teacher_profile", map[string]interface{}{"teacher": ref}))
		courses, _ := out["courses"].([]map[string]interface{})
		if out["name"] != name || len(courses) != 1 || courses[0]["course_id"] != course.ID.String() {
			t.Fatalf("tìm %q phải ra đúng hồ sơ với 1 khoá đã xuất bản, nhận %s", ref, aiToolJSON(out))
		}
		w.wantNoLeak(out, w.teacher.Email, "40study.test", phone, "Khoá nháp của cô")
	}
	w.wantCode(w.call("STUDENT", w.child, "get_teacher_profile", map[string]interface{}{"teacher": "người không tồn tại"}), AIToolNotFound)
	// Học viên không phải giảng viên: không có hồ sơ công khai dù gửi đúng id.
	w.wantCode(w.call("STUDENT", w.child, "get_teacher_profile", map[string]interface{}{"teacher": w.other.ID.String()}), AIToolNotFound)
}

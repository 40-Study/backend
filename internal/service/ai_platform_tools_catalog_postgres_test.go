package service

import (
	"strings"
	"testing"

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
	// Giảng viên phụ trách lớp gắn với khoá này đọc được dù không phải chủ khoá.
	class := model.Class{Name: "Lớp Python tối", Status: "active", CourseID: &course.ID}
	w.must(w.db.Create(&class).Error)
	w.must(w.db.Create(&model.TeacherClass{TeacherID: otherTeacher.ID, ClassID: class.ID, Role: "assistant"}).Error)
	w.wantOK(w.call("TEACHER", otherTeacher, "get_lesson_content", lessonArgs(paid)))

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

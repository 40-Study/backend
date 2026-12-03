package service

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// Trang đang mở khi chat: đối tượng của trang (khoá theo slug hoặc uuid, bài, buổi trực tuyến theo tên phòng, con, lớp)
// chỉ vào ngữ cảnh khi người gọi được xem nó; id của thứ không được xem bị bỏ, không lộ tiêu đề.
func TestAIChat_PageEntityIsResolvedOnlyForPermittedViewer(t *testing.T) {
	w := newAIToolWorld(t)
	w.link(true, true)
	published := w.course(w.teacher, "Lập trình Python cơ bản", model.CourseStatusPublished, 500000)
	paid := w.lesson(published, "Đệ quy", "<p>nội dung trả phí</p>", false)
	otherTeacher := w.user("t2", "TEACHER")
	draft := w.course(otherTeacher, "KHOA-NHAP-CUA-NGUOI-KHAC", model.CourseStatusDraft, 0)
	class := w.class("Lớp Toán 8A", "active", &published.ID)
	room := "room-" + uuid.NewString()[:12]
	w.must(w.db.Create(&model.LivestreamSession{Title: "Buổi ôn tập chương 2", HostID: w.teacher.ID, ClassID: class.ID, RoomName: room}).Error)
	stranger := w.user("p2", "PARENT")

	page := func(role string, user model.User, kind, id string) *aiChatPlatformContext {
		return w.tools.ResolveChatContext(w.ctx, AIActor{UserID: user.ID, Role: role},
			dto.AIChatRequest{Message: "hỏi", Page: &dto.AIChatPage{Kind: kind, ID: id, Path: "/x"}})
	}
	resolved := func(name string, pc *aiChatPlatformContext, title, refKey, refValue string) {
		t.Helper()
		if pc.Page["title"] != title || pc.Page[refKey] != refValue || !strings.Contains(pc.Line, "Người dùng đang xem:") ||
			!strings.Contains(pc.Line, "«"+title+"»") || !strings.Contains(pc.Line, refKey+": "+refValue) {
			t.Fatalf("%s: trang phải có tiêu đề và %s trong ngữ cảnh, nhận %s | %s", name, refKey, aiToolJSON(pc.Page), pc.Line)
		}
	}
	dropped := func(name string, pc *aiChatPlatformContext, kind string, secrets ...string) {
		t.Helper()
		if pc.Page["kind"] != kind || pc.Page["id"] != nil || pc.Page["title"] != nil || strings.Contains(pc.Line, "đang xem") {
			t.Fatalf("%s: trang không được có id hay tiêu đề, nhận %s | %s", name, aiToolJSON(pc.Page), pc.Line)
		}
		w.wantNoLeak(pc, secrets...)
	}

	// Khoá học: slug trên URL hoặc uuid, cả trang khoá và trang học.
	resolved("chủ khoá mở khoá của mình theo slug", page("TEACHER", w.teacher, "course", published.Slug), published.Title, "course_id", published.ID.String())
	resolved("học viên mở khoá công khai theo uuid", page("STUDENT", w.other, "course", published.ID.String()), published.Title, "course_id", published.ID.String())
	resolved("trang học theo slug", page("STUDENT", w.other, "learn", published.Slug), published.Title, "course_id", published.ID.String())
	resolved("chủ khoá nháp mở khoá nháp của mình", page("TEACHER", otherTeacher, "course", draft.Slug), draft.Title, "course_id", draft.ID.String())
	// Khoá chưa xuất bản của giảng viên khác: không lộ tiêu đề, theo slug hay uuid.
	for _, ref := range []string{draft.Slug, draft.ID.String()} {
		dropped("khoá nháp của giảng viên khác", page("TEACHER", w.teacher, "course", ref), "course", "KHOA-NHAP-CUA-NGUOI-KHAC")
		dropped("khoá nháp với học viên", page("STUDENT", w.other, "learn", ref), "learn", "KHOA-NHAP-CUA-NGUOI-KHAC")
	}
	dropped("slug không tồn tại", page("STUDENT", w.other, "course", "khong-co-khoa-nay"), "course")

	// Bài học: chỉ khi người gọi học được bài.
	dropped("bài trả phí với người chưa ghi danh", page("STUDENT", w.other, "lesson", paid.ID.String()), "lesson", "Đệ quy")
	w.enroll(w.child, published)
	resolved("bài trả phí với học viên đã ghi danh", page("STUDENT", w.child, "lesson", paid.ID.String()), paid.Title, "lesson_id", paid.ID.String())

	// Trang theo dõi con: chỉ con đang liên kết của chính phụ huynh đó.
	childPage := page("PARENT", w.parent, "parent_child", w.child.ID.String())
	if childPage.Page["child_id"] != w.child.ID.String() || childPage.Page["title"] == nil {
		t.Fatalf("phụ huynh đã liên kết phải thấy tên con trên trang, nhận %s", aiToolJSON(childPage.Page))
	}
	dropped("con của người khác", page("PARENT", stranger, "parent_child", w.child.ID.String()), "parent_child", w.child.UserName)
	dropped("học viên tự xưng phụ huynh", page("STUDENT", w.other, "parent_child", w.child.ID.String()), "parent_child", w.child.UserName)

	// Trang lớp của giảng viên: chỉ lớp được phân công.
	resolved("giảng viên của lớp", page("TEACHER", w.teacher, "teacher_class", class.ID.String()), class.Name, "class_id", class.ID.String())
	dropped("giảng viên không dạy lớp", page("TEACHER", otherTeacher, "teacher_class", class.ID.String()), "teacher_class", "Lớp Toán 8A")
	dropped("học viên gửi id lớp ở trang giảng viên", page("STUDENT", w.child, "teacher_class", class.ID.String()), "teacher_class", "Lớp Toán 8A")

	// Buổi học trực tuyến: id là tên phòng; chỉ thành viên của buổi.
	resolved("chủ phòng", page("TEACHER", w.teacher, "live_session", room), "Buổi ôn tập chương 2", "class_id", class.ID.String())
	resolved("học viên của lớp", page("STUDENT", w.child, "live_session", room), "Buổi ôn tập chương 2", "class_id", class.ID.String())
	dropped("người ngoài lớp", page("STUDENT", w.other, "live_session", room), "live_session", "Buổi ôn tập chương 2")
	dropped("tên phòng không tồn tại", page("STUDENT", w.child, "live_session", "room-khong-co"), "live_session")

	// Trang không có đối tượng: id gửi kèm bị bỏ qua.
	dropped("trang chủ kèm id", page("STUDENT", w.other, "home", published.ID.String()), "home")

	// Dòng ngữ cảnh đi vào thân request gửi harness cùng bundle.platform_page.
	body := harnessChatBody(w.ctx, &harnessChatPlatform{tools: w.tools, secret: "bridge-secret"}, w.teacher.ID, "TEACHER",
		dto.AIChatRequest{Message: "tóm tắt khoá này", Page: &dto.AIChatPage{Kind: "course", ID: published.Slug, Path: "/courses/" + published.Slug}}, "s1")
	bundlePage, _ := body.Bundle["platform_page"].(map[string]interface{})
	if bundlePage["course_id"] != published.ID.String() || bundlePage["title"] != published.Title ||
		!strings.Contains(body.RuntimeInputs["workspace_items"], "«"+published.Title+"»") {
		t.Fatalf("thân request phải mang trang đã kiểm quyền, nhận %s | %s", aiToolJSON(body.Bundle["platform_page"]), body.RuntimeInputs["workspace_items"])
	}
}

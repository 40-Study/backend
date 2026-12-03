package service

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// Đính kèm của lượt chat: chỉ giữ thứ người gọi được xem; của người khác / chưa ghi danh / id rác bị bỏ kèm ghi chú.
func TestAIChat_AttachmentsOfOthersAreDropped(t *testing.T) {
	w := newAIToolWorld(t)
	w.link(true, true)
	course := w.course(w.teacher, "Lập trình Python cơ bản", model.CourseStatusPublished, 500000)
	paid := w.lesson(course, "Đệ quy", "<p>nội dung trả phí</p>", false)
	draft := w.course(w.teacher, "Khoá nháp bí mật", model.CourseStatusDraft, 0)
	class := w.class("Lớp Toán 8A", "active", nil)
	stranger := w.user("p2", "PARENT")
	att := func(kind string, id uuid.UUID) dto.AIChatAttachment {
		return dto.AIChatAttachment{Kind: kind, ID: id.String()}
	}
	req := dto.AIChatRequest{Message: "hỏi", Page: &dto.AIChatPage{Kind: "parent_child", ID: w.child.ID.String(), Path: "/parent/children/1?token=abc"},
		Attachments: []dto.AIChatAttachment{att("child", w.child.ID), att("course", course.ID), att("lesson", paid.ID), att("course", draft.ID), att("class", class.ID)}}

	parent := w.tools.ResolveChatContext(w.ctx, AIActor{UserID: w.parent.ID, Role: "PARENT"}, req)
	if len(parent.Attachments) != 2 || parent.Attachments[0]["kind"] != "child" || parent.Attachments[1]["title"] != course.Title {
		t.Fatalf("phụ huynh chỉ giữ được con đã liên kết và khoá công khai, nhận %s", aiToolJSON(parent.Attachments))
	}
	if parent.Page["kind"] != "parent_child" || parent.Page["path"] != "/parent/children/1" || !strings.Contains(parent.Line, "3 đính kèm đã bị bỏ qua") {
		t.Fatalf("trang phải bỏ query, dòng ngữ cảnh phải ghi số đính kèm bị bỏ: %s | %s", aiToolJSON(parent.Page), parent.Line)
	}
	w.wantNoLeak(parent, "Khoá nháp bí mật", "Lớp Toán 8A", "Đệ quy", "token=abc")

	// Phụ huynh khác gửi đúng id con người ta: bị bỏ.
	other := w.tools.ResolveChatContext(w.ctx, AIActor{UserID: stranger.ID, Role: "PARENT"}, req)
	if len(other.Attachments) != 1 || other.Attachments[0]["kind"] != "course" {
		t.Fatalf("phụ huynh lạ không được gắn con của người khác, nhận %s", aiToolJSON(other.Attachments))
	}
	// Học viên đã ghi danh gắn được bài học; học viên trong lớp gắn được lớp; giảng viên chủ khoá gắn được khoá nháp.
	w.enroll(w.child, course)
	child := w.tools.ResolveChatContext(w.ctx, AIActor{UserID: w.child.ID, Role: "STUDENT"}, req)
	if len(child.Attachments) != 3 {
		t.Fatalf("học viên giữ khoá, bài đã ghi danh và lớp đang học, nhận %s", aiToolJSON(child.Attachments))
	}
	// Mỗi đính kèm mang đúng tên tham số + id mà tool nhận, cả trong bundle lẫn dòng ngữ cảnh model đọc.
	for _, want := range []string{"course_id: " + course.ID.String(), "lesson_id: " + paid.ID.String(), "class_id: " + class.ID.String()} {
		if !strings.Contains(child.Line, want) {
			t.Fatalf("dòng ngữ cảnh thiếu %q: %s", want, child.Line)
		}
	}
	if child.Attachments[1]["lesson_id"] != paid.ID.String() || child.Attachments[0]["course_id"] != course.ID.String() {
		t.Fatalf("đính kèm trong bundle phải có lesson_id/course_id, nhận %s", aiToolJSON(child.Attachments))
	}
	// Video đính kèm bằng id nội dung: tham chiếu là bài học chứa video (thứ get_lesson_content nhận).
	videoTitle := "Video đệ quy"
	video := model.LessonContent{LessonID: paid.ID, Type: "video", Title: &videoTitle, DisplayOrder: 3}
	w.must(w.db.Create(&video).Error)
	withVideo := w.tools.ResolveChatContext(w.ctx, AIActor{UserID: w.child.ID, Role: "STUDENT"},
		dto.AIChatRequest{Message: "hỏi", Attachments: []dto.AIChatAttachment{att("video", video.ID)}})
	if len(withVideo.Attachments) != 1 || withVideo.Attachments[0]["lesson_id"] != paid.ID.String() ||
		!strings.Contains(withVideo.Line, "«Video đệ quy» (lesson_id: "+paid.ID.String()+")") {
		t.Fatalf("video đính kèm phải trỏ về lesson_id của bài chứa nó, nhận %s | %s", aiToolJSON(withVideo.Attachments), withVideo.Line)
	}
	teacher := w.tools.ResolveChatContext(w.ctx, AIActor{UserID: w.teacher.ID, Role: "TEACHER"}, req)
	if len(teacher.Attachments) != 4 {
		t.Fatalf("giảng viên chủ khoá giữ khoá, bài, khoá nháp và lớp của mình, nhận %s", aiToolJSON(teacher.Attachments))
	}

	// Thân request gửi sang harness: actor token hợp lệ trong bundle, không nằm trong phần văn bản; yêu cầu cũ vẫn chạy.
	now := time.Now()
	platform := &harnessChatPlatform{tools: w.tools, secret: "bridge-secret", now: func() time.Time { return now }}
	body := harnessChatBody(w.ctx, platform, w.parent.ID, "PARENT", req, "s1")
	token, _ := body.Bundle["platform_actor"].(string)
	actor, err := VerifyAIActorToken("bridge-secret", token, now.Add(aiStreamTimeout+59*time.Second))
	if err != nil || actor.UserID != w.parent.ID || actor.Role != "PARENT" || actor.RunID != body.RunID || body.RunID == "" {
		t.Fatalf("bundle phải có actor token của đúng người gọi, còn hạn tới hết run + 60 s: %+v err=%v", actor, err)
	}
	if _, err := VerifyAIActorToken("bridge-secret", token, now.Add(aiStreamTimeout+61*time.Second)); err == nil {
		t.Fatalf("actor token phải hết hạn sau timeout của run + 60 s")
	}
	if strings.Contains(body.RuntimeInputs["workspace_items"]+body.Message, token) || len(body.Bundle["platform_attachments"].([]map[string]interface{})) != 2 {
		t.Fatalf("token không được nằm trong văn bản; đính kèm trong bundle phải là danh sách đã kiểm quyền")
	}
	legacy := harnessChatBody(w.ctx, platform, w.child.ID, "STUDENT", dto.AIChatRequest{Message: "hi", Context: "Bài 1"}, "s2")
	if _, hasPage := legacy.Bundle["platform_page"]; hasPage || legacy.Bundle["platform_actor"] == nil || !strings.Contains(legacy.RuntimeInputs["workspace_items"], "Bài 1") {
		t.Fatalf("yêu cầu cũ (không page/attachments) phải giữ nguyên hành vi và vẫn có actor token: %s", aiToolJSON(legacy.Bundle))
	}
	if system := harnessChatBody(w.ctx, platform, w.child.ID, "SYSTEM", dto.AIChatRequest{Message: "hi"}, "s3"); system.Bundle["platform_actor"] != nil {
		t.Fatalf("vai SYSTEM không được cấp actor token")
	}
}

// Thẻ hành động: đích phải hợp lệ với người đang chat; đề xuất tới con chưa liên kết, giảng viên không dạy, khoá
// chưa công khai hay bài chưa được học đều bị bỏ. Không có gì được ghi vào DB.
func TestAIChat_ActionsToInvalidTargetsAreDropped(t *testing.T) {
	w := newAIToolWorld(t)
	course := w.course(w.teacher, "Lập trình Python cơ bản", model.CourseStatusPublished, 500000)
	paid := w.lesson(course, "Đệ quy", "<p>nội dung</p>", false)
	draft := w.course(w.teacher, "Khoá nháp bí mật", model.CourseStatusDraft, 0)
	otherTeacher := w.user("t2", "TEACHER")
	w.enroll(w.child, course)
	action := func(kind string, target string) map[string]interface{} {
		return map[string]interface{}{"kind": kind, "target_id": target, "text": "Con cố gắng nhé!"}
	}
	outputs := map[string]interface{}{"actions": []interface{}{
		action("message_child", w.child.ID.String()), action("message_child", w.other.ID.String()),
		action("message_teacher", w.teacher.ID.String()), action("message_teacher", otherTeacher.ID.String()),
		action("open_course", course.Slug), action("open_course", draft.ID.String()),
		action("open_lesson", paid.ID.String()), action("delete_account", w.child.ID.String()), "rác",
	}}
	parentActor := AIActor{UserID: w.parent.ID, Role: "PARENT"}

	// Chưa liên kết: chỉ còn thẻ mở khoá công khai.
	before := w.tools.ValidateActions(w.ctx, parentActor, outputs)
	if len(before) != 1 || before[0].Kind != "open_course" || before[0].Href != "/courses/"+course.Slug {
		t.Fatalf("phụ huynh chưa liên kết chỉ được thẻ mở khoá công khai, nhận %s", aiToolJSON(before))
	}
	w.wantNoLeak(before, "Khoá nháp bí mật")

	w.link(true, true)
	after := w.tools.ValidateActions(w.ctx, parentActor, outputs)
	kinds := map[string]dto.AIChatAction{}
	for _, a := range after {
		kinds[a.Kind+"|"+a.TargetID] = a
	}
	msgChild, msgTeacher := kinds["message_child|"+w.child.ID.String()], kinds["message_teacher|"+w.teacher.ID.String()]
	if len(after) != 3 || msgChild.RecipientUserID != w.child.ID.String() || msgChild.Text != "Con cố gắng nhé!" || msgChild.Label == "" ||
		msgTeacher.RecipientUserID != w.teacher.ID.String() {
		t.Fatalf("sau khi liên kết: nhắn con, nhắn giảng viên đang dạy con, mở khoá công khai; nhận %s", aiToolJSON(after))
	}
	// Học viên đã ghi danh mở được bài; học viên khác thì không; không ai nhắn được "con" khi không phải phụ huynh.
	student := w.tools.ValidateActions(w.ctx, AIActor{UserID: w.child.ID, Role: "STUDENT"}, outputs)
	var lessonHref string
	for _, a := range student {
		if a.Kind == "message_child" {
			t.Fatalf("học viên không được nhận thẻ nhắn cho con: %s", aiToolJSON(student))
		}
		if a.Kind == "open_lesson" {
			lessonHref = a.Href
		}
	}
	if len(student) != 3 || lessonHref != "/learn/"+course.Slug+"/"+paid.ID.String() {
		t.Fatalf("học viên đã ghi danh: nhắn giảng viên của mình, mở khoá, mở bài; nhận %s", aiToolJSON(student))
	}
	if outsider := w.tools.ValidateActions(w.ctx, AIActor{UserID: w.other.ID, Role: "STUDENT"}, outputs); len(outsider) != 1 || outsider[0].Kind != "open_course" {
		t.Fatalf("học viên ngoài khoá chỉ được thẻ mở khoá công khai, nhận %s", aiToolJSON(outsider))
	}
	var messages, conversations int64
	w.must(w.db.Table("messages").Count(&messages).Error)
	w.must(w.db.Table("conversations").Count(&conversations).Error)
	if messages != 0 || conversations != 0 {
		t.Fatalf("kiểm thẻ hành động không được ghi tin nhắn hay cuộc trò chuyện (%d, %d)", messages, conversations)
	}
}

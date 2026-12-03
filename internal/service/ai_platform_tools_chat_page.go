package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// Đối tượng của trang người dùng đang mở khi chat (page.id). Mỗi loại trang đi qua đúng phép kiểm quyền của đính kèm
// cùng loại, nên AI biết chính xác khoá/bài/buổi/con/lớp đang được xem (và gọi tool với đúng id) mà người dùng không
// phải đính kèm thủ công; id của thứ người gọi không được xem thì bị bỏ, không lộ tiêu đề.

// aiChatPageRef: phần "tên tham số: id" để model gọi tool đúng đối tượng của trang.
func aiChatPageRef(entity map[string]interface{}) string {
	for _, key := range []string{"lesson_id", "course_id", "child_id", "session_id", "class_id"} {
		if v, ok := entity[key]; ok {
			return fmt.Sprintf("%s: %v", key, v)
		}
	}
	return fmt.Sprintf("id: %v", entity["id"])
}

// resolveChatPage trả {id, title, ...} của đối tượng trên trang nếu actor được xem nó.
func (s *AIPlatformToolService) resolveChatPage(ctx context.Context, actor AIActor, kind, ref string) (map[string]interface{}, bool) {
	if ref == "" || len(ref) > 200 {
		return nil, false
	}
	switch kind {
	case "course", "learn":
		// Trang khoá học dùng slug trên URL; nhận cả uuid. CourseService quyết định ai xem được khoá chưa công khai.
		detail, err := s.courseDetail(ctx, actor, ref)
		if err != nil || detail == nil {
			return nil, false
		}
		return map[string]interface{}{"id": detail.ID.String(), "course_id": detail.ID.String(), "slug": detail.Slug,
			"title": aiClip(detail.Title, 160)}, true
	case "lesson", "video":
		id, err := uuid.Parse(ref)
		if err != nil {
			return nil, false
		}
		lessonID, videoTitle := id, ""
		if kind == "video" {
			lessonID, videoTitle = s.videoLesson(ctx, id)
		}
		lessonTitle, ok := s.openableLessonTitle(ctx, actor, lessonID)
		if !ok {
			return nil, false
		}
		return map[string]interface{}{"id": id.String(), "lesson_id": lessonID.String(), "title": aiOr(aiClip(videoTitle, 160), lessonTitle)}, true
	case "live_session":
		return s.resolveLiveSessionPage(ctx, actor, ref)
	case "parent_child":
		id, err := uuid.Parse(ref)
		if err != nil {
			return nil, false
		}
		name, ok := s.attachmentTitle(ctx, actor, "child", id)
		if !ok {
			return nil, false
		}
		return map[string]interface{}{"id": id.String(), "child_id": id.String(), "title": name}, true
	case "teacher_class":
		// Chỉ lớp giảng viên được phân công (đúng tập lớp mà get_class_insights nhận).
		id, err := uuid.Parse(ref)
		if err != nil || actor.Role != "TEACHER" {
			return nil, false
		}
		classes, err := s.teacherClasses(ctx, actor.UserID)
		if err != nil {
			return nil, false
		}
		for _, c := range classes {
			if c.ID == id {
				return map[string]interface{}{"id": id.String(), "class_id": id.String(), "title": aiClip(c.Name, 160)}, true
			}
		}
	}
	return nil, false
}

// resolveLiveSessionPage: page.id của buổi học trực tuyến là tên phòng (room_name). Người gọi phải là thành viên của
// buổi theo đúng luật của LivestreamService (chủ phòng, giảng viên/học viên của lớp, chưa bị mời ra); admin xem được.
func (s *AIPlatformToolService) resolveLiveSessionPage(ctx context.Context, actor AIActor, roomName string) (map[string]interface{}, bool) {
	if s.d.DB == nil || s.d.Livestream == nil || strings.ContainsAny(roomName, " \t\n") {
		return nil, false
	}
	var session model.LivestreamSession
	if err := s.d.DB.WithContext(ctx).Where("room_name = ?", roomName).Limit(1).Find(&session).Error; err != nil || session.ID == uuid.Nil {
		return nil, false
	}
	if !actor.IsAdmin() {
		if err := s.d.Livestream.ensureMemberOfSession(ctx, actor.UserID, &session); err != nil {
			return nil, false
		}
	}
	out := map[string]interface{}{"id": session.RoomName, "live_session_id": session.ID.String(), "class_id": session.ClassID.String(),
		"title": aiClip(session.Title, 160)}
	return out, true
}

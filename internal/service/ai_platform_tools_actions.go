package service

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// Thẻ hành động do AI đề xuất (tool propose_action của harness ghi vào outputs["actions"]). Backend KHÔNG thực hiện
// hành động nào ở đây: chỉ kiểm từng đề xuất theo người đang chat, gắn nhãn + đường dẫn hiển thị, bỏ cái không hợp lệ.
// Web hiện thẻ; tin nhắn chỉ được gửi qua API nhắn tin sẵn có (POST /api/conversations/direct rồi
// POST /api/conversations/:id/messages) sau khi người dùng bấm xác nhận.

const (
	aiChatMaxActions    = 10 // đủ cho "nhắn phụ huynh cả lớp"; web gom thành một nút Gửi tất cả
	aiActionTextMaxRune = 1000
)

// ValidateActions đọc outputs["actions"] của run và trả các thẻ hợp lệ với actor (có thể rỗng, không bao giờ lỗi).
func (s *AIPlatformToolService) ValidateActions(ctx context.Context, actor AIActor, outputs map[string]interface{}) []dto.AIChatAction {
	raw, _ := outputs["actions"].([]interface{})
	out := []dto.AIChatAction{}
	seen := map[string]bool{}
	for _, item := range raw {
		if len(out) == aiChatMaxActions {
			break
		}
		m, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		kind, _ := m["kind"].(string)
		target, _ := m["target_id"].(string)
		text, _ := m["text"].(string)
		kind, target = strings.TrimSpace(kind), strings.TrimSpace(target)
		payload := aiActionPayload(m)
		// Khoá chống trùng gồm cả payload: hai sự kiện cá nhân (không có đích) khác giờ là hai thẻ khác nhau.
		key := kind + "|" + target + "|" + aiPayloadKey(payload)
		if seen[key] {
			continue
		}
		seen[key] = true
		if action, ok := s.validateAction(ctx, actor, kind, target, aiClip(strings.TrimSpace(text), aiActionTextMaxRune), payload); ok {
			out = append(out, action)
		}
	}
	return out
}

func (s *AIPlatformToolService) validateAction(ctx context.Context, actor AIActor, kind, target, text string, payload aiToolArgs) (dto.AIChatAction, bool) {
	switch kind {
	case "message_child":
		// Chỉ phụ huynh nhắn cho con ĐANG liên kết của chính mình.
		childID, err := uuid.Parse(target)
		if err != nil || actor.Role != "PARENT" || s.d.ParentStudents == nil || text == "" {
			return dto.AIChatAction{}, false
		}
		if _, err := verifyParentChildRelation(ctx, s.d.ParentStudents, actor.UserID, childID); err != nil {
			return dto.AIChatAction{}, false
		}
		name, ok := s.userDisplayName(ctx, childID)
		if !ok {
			return dto.AIChatAction{}, false
		}
		return dto.AIChatAction{Kind: kind, TargetID: childID.String(), Label: "Gửi tin nhắn cho " + name, Href: "/messages",
			Text: text, RecipientUserID: childID.String()}, true
	case "message_teacher":
		// Giảng viên phải đang dạy chính người gọi (học viên) hoặc con đang liên kết của người gọi (phụ huynh).
		teacherID, err := uuid.Parse(target)
		if err != nil || s.d.TeacherReach == nil || s.d.TeacherProfile == nil || text == "" || teacherID == actor.UserID {
			return dto.AIChatAction{}, false
		}
		reachable := false
		switch actor.Role {
		case "STUDENT":
			reachable, err = s.d.TeacherReach.IsStudentOfTeacher(ctx, teacherID, actor.UserID)
		case "PARENT":
			reachable, err = s.d.TeacherReach.IsParentOfTaughtStudent(ctx, teacherID, actor.UserID)
		}
		if err != nil || !reachable {
			return dto.AIChatAction{}, false
		}
		page, err := s.d.TeacherProfile.Get(ctx, teacherID)
		if err != nil || page == nil {
			return dto.AIChatAction{}, false
		}
		return dto.AIChatAction{Kind: kind, TargetID: teacherID.String(), Label: "Gửi tin nhắn cho giảng viên " + aiOr(aiStrPtr(page.FullName), page.UserName),
			Href: "/messages", Text: text, RecipientUserID: teacherID.String()}, true
	case "open_course":
		// Chỉ khoá đang công khai (đã xuất bản và CourseService cho người này xem).
		detail, err := s.courseDetail(ctx, actor, target)
		if err != nil || detail == nil || detail.Status != model.CourseStatusPublished {
			return dto.AIChatAction{}, false
		}
		return dto.AIChatAction{Kind: kind, TargetID: detail.ID.String(), Label: "Xem khoá học " + aiClip(detail.Title, 120),
			Href: "/courses/" + detail.Slug}, true
	case "open_lesson":
		lessonID, err := uuid.Parse(target)
		if err != nil {
			return dto.AIChatAction{}, false
		}
		title, ok := s.openableLessonTitle(ctx, actor, lessonID)
		slug := s.lessonCourseSlug(ctx, lessonID)
		if !ok || slug == "" {
			return dto.AIChatAction{}, false
		}
		return dto.AIChatAction{Kind: kind, TargetID: lessonID.String(), Label: "Mở bài học " + title,
			Href: "/learn/" + slug + "/" + lessonID.String()}, true
	}
	if kind == aiActionCreateLiveAssignment { // bản nháp bài tập AI soạn cho buổi live (ai_platform_tools_live_teaching.go)
		return s.validateLiveAssignmentAction(ctx, actor, target)
	}
	if action, ok := s.validateTeacherAction(ctx, actor, kind, target, text); ok { // kind của giảng viên (ai_platform_tools_teacher_actions.go)
		return action, true
	}
	return s.validatePlannedAction(ctx, actor, kind, target, text, payload) // lịch, hạn bài, nghỉ phép, nhắn phụ huynh, ghi chú (…_actions_*.go)
}

// aiActionPayload lấy đối tượng `payload` của đề xuất; thiếu thì dùng các khoá còn lại của đề xuất, để harness gửi phẳng cũng được.
func aiActionPayload(m map[string]interface{}) aiToolArgs {
	if p, ok := m["payload"].(map[string]interface{}); ok {
		return aiToolArgs(p)
	}
	flat := aiToolArgs{}
	for k, v := range m {
		if k != "kind" && k != "target_id" && k != "text" {
			flat[k] = v
		}
	}
	return flat
}

func (s *AIPlatformToolService) lessonCourseSlug(ctx context.Context, lessonID uuid.UUID) string {
	if s.d.DB == nil {
		return ""
	}
	var slug string
	err := s.d.DB.WithContext(ctx).Raw(`SELECT c.slug FROM lessons l JOIN sections s ON s.id = l.section_id JOIN courses c ON c.id = s.course_id
		WHERE l.id = ? AND c.deleted_at IS NULL`, lessonID).Scan(&slug).Error
	if err != nil {
		return ""
	}
	return slug
}

func aiPayloadKey(p aiToolArgs) string {
	raw, _ := json.Marshal(p) // map: khoá được sắp xếp nên cùng nội dung ra cùng chuỗi
	return string(raw)
}

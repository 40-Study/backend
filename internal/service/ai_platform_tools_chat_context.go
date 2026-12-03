package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
)

// Ngữ cảnh nhẹ của một lượt chat: trang đang mở và các đối tượng người dùng đính kèm. Client chỉ gửi {kind, id}; ở đây
// từng đính kèm được kiểm quyền bằng service tương ứng theo người đang đăng nhập, lấy tiêu đề thật, và cái nào không
// hợp lệ (không tồn tại, của người khác, chưa được học) thì bỏ. Dữ liệu chi tiết AI tự lấy sau qua tool.

const AIChatMaxAttachments = 5

var aiChatPageKinds = map[string]string{
	"home": "trang chủ", "course": "trang khoá học", "lesson": "trang bài học", "video": "trang video bài học",
	"learn": "trang học của khoá học", "live_session": "buổi học trực tuyến", "schedule": "trang lịch học", "parent": "khu vực phụ huynh",
	"parent_child": "trang theo dõi con", "teacher": "khu vực giảng viên", "teacher_class": "trang lớp học của giảng viên",
	"studio": "AI Studio soạn học liệu", "other": "một trang khác",
}

var aiChatAttachmentLabels = map[string]string{
	"course": "khoá học", "lesson": "bài học", "video": "video", "session": "buổi học", "child": "học sinh", "class": "lớp học",
}

// aiChatAttachmentRefKeys: tên tham số tool ứng với id của từng loại đính kèm (video trỏ về bài học chứa nó).
var aiChatAttachmentRefKeys = map[string]string{
	"course": "course_id", "lesson": "lesson_id", "video": "lesson_id", "session": "session_id", "child": "child_id", "class": "class_id",
}

// aiChatPlatformContext: phần ngữ cảnh đã kiểm quyền, sẵn sàng đưa vào bundle và runtime_inputs của run.
type aiChatPlatformContext struct {
	Page        map[string]interface{}
	Attachments []map[string]interface{}
	Line        string
}

// ResolveChatContext không bao giờ trả lỗi: đính kèm hỏng chỉ bị bỏ kèm một ghi chú trong dòng ngữ cảnh.
func (s *AIPlatformToolService) ResolveChatContext(ctx context.Context, actor AIActor, req dto.AIChatRequest) *aiChatPlatformContext {
	out := &aiChatPlatformContext{Attachments: []map[string]interface{}{}}
	var parts []string
	if p := req.Page; p != nil {
		kind := strings.ToLower(strings.TrimSpace(p.Kind))
		if _, ok := aiChatPageKinds[kind]; !ok {
			kind = "other"
		}
		out.Page = map[string]interface{}{"kind": kind, "path": aiChatSafePath(p.Path)}
		// Đối tượng của trang (khoá, bài, buổi, con, lớp) chỉ được nêu tên khi người gọi được xem nó; id không hợp lệ
		// hoặc của người khác thì trang chỉ còn loại trang, không có id hay tiêu đề.
		if entity, ok := s.resolveChatPage(ctx, actor, kind, strings.TrimSpace(p.ID)); ok {
			for k, v := range entity {
				out.Page[k] = v
			}
			parts = append(parts, fmt.Sprintf("Người dùng đang xem: %s «%s» (%s).", aiChatPageKinds[kind], entity["title"], aiChatPageRef(entity)))
		} else {
			parts = append(parts, "Người dùng đang mở "+aiChatPageKinds[kind]+".")
		}
	}
	dropped := 0
	seen := map[string]bool{}
	for i, a := range req.Attachments {
		if i >= AIChatMaxAttachments {
			break
		}
		kind := strings.ToLower(strings.TrimSpace(a.Kind))
		id, err := uuid.Parse(strings.TrimSpace(a.ID))
		if err != nil || seen[kind+id.String()] {
			dropped++
			continue
		}
		seen[kind+id.String()] = true
		title, ok := s.attachmentTitle(ctx, actor, kind, id)
		if !ok {
			dropped++
			continue
		}
		// Kèm đúng tên tham số + id mà tool nhận (lesson_id, course_id...), nếu không model chỉ có tiêu đề để gọi tool.
		att := map[string]interface{}{"kind": kind, "id": id.String(), "title": title}
		refKey, refID := aiChatAttachmentRefKeys[kind], id
		if kind == "video" {
			refID, _ = s.videoLesson(ctx, id)
		}
		att[refKey] = refID.String()
		out.Attachments = append(out.Attachments, att)
		parts = append(parts, fmt.Sprintf("Đính kèm %s: «%s» (%s).", aiChatAttachmentLabels[kind], title, aiChatPageRef(att)))
	}
	if dropped > 0 {
		parts = append(parts, fmt.Sprintf("Có %d đính kèm đã bị bỏ qua vì không tồn tại hoặc người dùng không có quyền xem.", dropped))
	}
	out.Line = strings.Join(parts, " ")
	return out
}

// aiChatSafePath giữ đường dẫn nội bộ ngắn, bỏ query/fragment (có thể chứa token) và mọi thứ không bắt đầu bằng "/".
func aiChatSafePath(path string) string {
	path = strings.TrimSpace(path)
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return ""
	}
	return aiClip(path, 200)
}

// attachmentTitle trả tiêu đề của đối tượng nếu actor được phép gắn nó vào hội thoại.
func (s *AIPlatformToolService) attachmentTitle(ctx context.Context, actor AIActor, kind string, id uuid.UUID) (string, bool) {
	switch kind {
	case "course":
		if s.d.Course == nil {
			return "", false
		}
		c, err := s.d.Course.GetCourseByID(ctx, id, actor.UserID, actor.IsAdmin())
		if err != nil || c == nil {
			return "", false
		}
		return aiClip(c.Title, 160), true
	case "lesson":
		return s.openableLessonTitle(ctx, actor, id)
	case "video":
		lessonID, title := s.videoLesson(ctx, id)
		lessonTitle, ok := s.openableLessonTitle(ctx, actor, lessonID)
		if !ok {
			return "", false
		}
		return aiOr(aiClip(title, 160), lessonTitle), true
	case "session":
		if s.d.Schedule == nil {
			return "", false
		}
		sess, err := s.d.Schedule.GetSessionByID(ctx, id, actor.UserID, actor.IsAdmin())
		if err != nil || sess == nil {
			return "", false
		}
		title := fmt.Sprintf("Buổi %d ngày %s", sess.SessionNumber, sess.Date)
		if topic := aiStrPtr(sess.Topic); topic != "" {
			title += ": " + aiClip(topic, 120)
		}
		return title, true
	case "child":
		if actor.Role != "PARENT" || s.d.ParentStudents == nil {
			return "", false
		}
		if _, err := verifyParentChildRelation(ctx, s.d.ParentStudents, actor.UserID, id); err != nil {
			return "", false
		}
		return s.userDisplayName(ctx, id)
	case "class":
		if s.d.Class == nil {
			return "", false
		}
		c, err := s.d.Class.GetClassByID(ctx, id, actor.UserID, actor.IsAdmin())
		if err != nil || c == nil {
			return "", false
		}
		return aiClip(c.Name, 160), true
	}
	return "", false
}

// videoLesson: id của video là id nội dung bài học (lesson_contents); chấp nhận cả id bài học để client không phải phân
// biệt. Trả id bài học chứa video và tiêu đề video (rỗng khi id là id bài học).
func (s *AIPlatformToolService) videoLesson(ctx context.Context, id uuid.UUID) (uuid.UUID, string) {
	if s.d.DB == nil {
		return id, ""
	}
	var row struct {
		LessonID uuid.UUID
		Title    *string
	}
	if err := s.d.DB.WithContext(ctx).Raw(`SELECT lesson_id, title FROM lesson_contents WHERE id = ? AND type = 'video'`, id).Scan(&row).Error; err != nil || row.LessonID == uuid.Nil {
		return id, ""
	}
	return row.LessonID, aiStrPtr(row.Title)
}

// openableLessonTitle: bài mà actor mở học được ngay (đã ghi danh, học thử, chủ khoá, admin).
func (s *AIPlatformToolService) openableLessonTitle(ctx context.Context, actor AIActor, lessonID uuid.UUID) (string, bool) {
	if s.d.Lesson == nil {
		return "", false
	}
	lesson, err := s.d.Lesson.GetLessonByID(ctx, lessonID, actor.UserID, actor.IsAdmin())
	if err != nil || lesson == nil || lesson.Locked {
		return "", false
	}
	return aiClip(lesson.Title, 160), true
}

func (s *AIPlatformToolService) userDisplayName(ctx context.Context, userID uuid.UUID) (string, bool) {
	if s.d.DB == nil {
		return "", false
	}
	var row struct {
		FullName *string
		UserName string
	}
	if err := s.d.DB.WithContext(ctx).Raw(`SELECT full_name, user_name FROM users WHERE id = ? AND deleted_at IS NULL`, userID).Scan(&row).Error; err != nil || row.UserName == "" {
		return "", false
	}
	return aiOr(aiStrPtr(row.FullName), row.UserName), true
}

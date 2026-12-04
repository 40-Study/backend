package service

import (
	"context"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// Thẻ lịch dạy của giảng viên. Quyền là đúng luật của API ghi (ScheduleService.requireClassWrite: giảng viên lớp, chủ khoá, người
// tạo lớp, admin tổ chức; lớp chưa lưu trữ). Trùng giờ vẫn do service kiểm lúc xác nhận. Payload trả ra khớp từng trường của
// POST/PUT/DELETE /classes/:classId/sessions[/:id] (date YYYY-MM-DD, start_time/end_time HH:MM giờ Việt Nam).

const (
	aiActionCreateSession     = "create_class_session"
	aiActionRescheduleSession = "reschedule_class_session"
	aiActionCancelSession     = "cancel_class_session"
	aiActionStartNow          = "start_class_now"
	aiStartNowDefaultMinutes  = 60
	aiStartNowMinMinutes      = 30
	aiStartNowMaxMinutes      = 240
	aiSessionTopicMax         = 200
	aiSessionReasonMax        = 500
)

func (s *AIPlatformToolService) validateScheduleAction(ctx context.Context, actor AIActor, kind string, target uuid.UUID, args aiToolArgs) (dto.AIChatAction, bool) {
	if s.d.Schedule == nil {
		return dto.AIChatAction{}, false
	}
	switch kind {
	case aiActionCreateSession:
		return s.validateCreateSession(ctx, actor, target, args)
	case aiActionStartNow:
		return s.validateStartNow(ctx, actor, target, args)
	}
	sess, err := s.d.Schedule.sessionClass(ctx, target)
	if err != nil || s.d.Schedule.requireClassWrite(ctx, actor.UserID, false, sess.ClassID) != nil {
		return dto.AIChatAction{}, false
	}
	oldStart, err := sess.StartTime.On(sess.Date, vnZone)
	oldEnd, errEnd := sess.EndTime.On(sess.Date, vnZone)
	// Chỉ buổi chưa tới giờ bắt đầu mới dời/huỷ được (cùng luật huỷ buổi của service).
	if err != nil || errEnd != nil || sess.Status != model.SessionScheduled || !oldStart.After(s.now()) {
		return dto.AIChatAction{}, false
	}
	className := s.className(ctx, sess.ClassID)
	label := "buổi " + strconv.Itoa(sess.SessionNumber) + " " + aiClassLabel(className) + " (" + aiClockLabel(oldStart, oldEnd) + ")"
	base := map[string]interface{}{"class_id": sess.ClassID.String(), "session_id": sess.ID.String()}
	href := "/teacher/classes/" + sess.ClassID.String()
	if kind == aiActionCancelSession {
		if reason := aiClip(args.str("reason"), aiSessionReasonMax); reason != "" {
			base["cancel_reason"] = reason
		}
		base["session_date"], base["start_time"], base["end_time"] = oldStart.Format("2006-01-02"), oldStart.Format("15:04"), oldEnd.Format("15:04")
		return dto.AIChatAction{Kind: kind, TargetID: sess.ID.String(), Label: "Huỷ " + label, Href: href, Payload: base}, true
	}
	start, end, ok := s.aiSessionWindow(args)
	if !ok {
		return dto.AIChatAction{}, false
	}
	base["date"], base["start_time"], base["end_time"] = start.Format("2006-01-02"), start.Format("15:04"), end.Format("15:04")
	return dto.AIChatAction{Kind: kind, TargetID: sess.ID.String(), Label: "Dời " + label + " sang " + aiClockLabel(start, end), Href: href, Payload: base}, true
}

func (s *AIPlatformToolService) validateCreateSession(ctx context.Context, actor AIActor, classID uuid.UUID, args aiToolArgs) (dto.AIChatAction, bool) {
	start, end, ok := s.aiSessionWindow(args)
	if !ok || s.d.Schedule.requireClassWrite(ctx, actor.UserID, false, classID) != nil {
		return dto.AIChatAction{}, false
	}
	payload := map[string]interface{}{"class_id": classID.String(), "date": start.Format("2006-01-02"),
		"start_time": start.Format("15:04"), "end_time": end.Format("15:04")}
	topic := args.str("topic")
	if topic == "" {
		topic = args.str("title")
	}
	if topic = aiClip(topic, aiSessionTopicMax); topic != "" {
		payload["topic"] = topic
	}
	return dto.AIChatAction{Kind: aiActionCreateSession, TargetID: classID.String(), Href: "/teacher/classes/" + classID.String(), Payload: payload,
		Label: "Thêm buổi học " + aiClassLabel(s.className(ctx, classID)) + " (" + aiClockLabel(start, end) + ")"}, true
}

// aiClassLabel: "lớp X" cho nhãn thẻ; tên lớp đã mở đầu bằng "Lớp" thì giữ nguyên để không thành "lớp Lớp X".
func aiClassLabel(name string) string {
	name = strings.TrimSpace(name)
	if strings.HasPrefix(strings.ToLower(name), "lớp ") {
		return name
	}
	return "lớp " + name
}

func (s *AIPlatformToolService) className(ctx context.Context, classID uuid.UUID) string {
	if info := s.classInfo(ctx, []string{classID.String()})[classID.String()]; info != nil {
		return aiClip(info.ClassName, 120)
	}
	return ""
}

// start_class_now ("Dạy ngay"): quyền ghi lớp như tạo buổi, lớp đang hoạt động (điều kiện job mở phòng) và đối tác chưa hết hạn phí sàn.
// Web xác nhận rồi gọi POST /classes/:classId/sessions/start-now {duration_minutes, topic?} và chuyển tới join_url của phản hồi.
// Thời lượng ngoài 30..240 phút thì bỏ thẻ (cùng khoảng với API). Buổi trùng giờ vẫn do API quyết định lúc xác nhận.
func (s *AIPlatformToolService) validateStartNow(ctx context.Context, actor AIActor, classID uuid.UUID, args aiToolArgs) (dto.AIChatAction, bool) {
	minutes := aiStartNowDefaultMinutes
	if args.str("duration_minutes") != "" {
		minutes = args.intIn("duration_minutes", -1, -1, 1<<20)
	}
	if minutes < aiStartNowMinMinutes || minutes > aiStartNowMaxMinutes || s.d.DB == nil {
		return dto.AIChatAction{}, false
	}
	if s.d.Schedule.requireClassWrite(ctx, actor.UserID, false, classID) != nil || classPartnerLocked(ctx, classID) {
		return dto.AIChatAction{}, false
	}
	var status string
	if err := s.d.DB.WithContext(ctx).Raw(`SELECT status FROM classes WHERE id = ? AND deleted_at IS NULL`, classID).Scan(&status).Error; err != nil || status != "active" {
		return dto.AIChatAction{}, false
	}
	payload := map[string]interface{}{"class_id": classID.String(), "duration_minutes": minutes}
	if topic := aiClip(args.str("topic"), aiSessionTopicMax); topic != "" {
		payload["topic"] = topic
	} else if title := aiClip(args.str("title"), aiSessionTopicMax); title != "" {
		payload["topic"] = title
	}
	return dto.AIChatAction{Kind: aiActionStartNow, TargetID: classID.String(), Href: "/teacher/classes/" + classID.String(), Payload: payload,
		Label: "Dạy ngay " + aiClassLabel(s.className(ctx, classID)) + " (" + strconv.Itoa(minutes) + " phút)"}, true
}

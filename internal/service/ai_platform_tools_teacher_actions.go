package service

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
)

// Thẻ hành động của giảng viên (kind do harness ghi vào outputs["actions"]). Backend vẫn KHÔNG thực hiện gì: chỉ nhận
// đề xuất khi mục tiêu thuộc về chính giảng viên đang chat, gắn nhãn + đường dẫn. Việc ghi (nhắn tin, duyệt/từ chối đơn)
// chỉ xảy ra trên web, qua API sẵn có, sau khi giảng viên bấm xác nhận.

const (
	aiActionMessageStudent = "message_student"
	aiActionApproveAbsence = "approve_absence_request"
	aiActionRejectAbsence  = "reject_absence_request"
	aiActionOpenClass      = "open_class"
	aiActionOpenGrading    = "open_grading"
	aiActionOpenAbsences   = "open_absence_requests"
)

// validateTeacherAction trả thẻ hợp lệ cho các kind của giảng viên; kind khác hoặc vai trò khác -> false.
func (s *AIPlatformToolService) validateTeacherAction(ctx context.Context, actor AIActor, kind, target, text string) (dto.AIChatAction, bool) {
	switch kind {
	case aiActionMessageStudent, aiActionApproveAbsence, aiActionRejectAbsence, aiActionOpenClass, aiActionOpenGrading, aiActionOpenAbsences:
	default:
		return dto.AIChatAction{}, false
	}
	id, err := uuid.Parse(target)
	if err != nil || actor.Role != "TEACHER" {
		return dto.AIChatAction{}, false
	}
	switch kind {
	case aiActionMessageStudent:
		if text == "" || !s.teachesStudent(ctx, actor.UserID, id) {
			return dto.AIChatAction{}, false
		}
		name, ok := s.userDisplayName(ctx, id)
		if !ok {
			return dto.AIChatAction{}, false
		}
		return dto.AIChatAction{Kind: kind, TargetID: id.String(), Label: "Gửi tin nhắn cho học sinh " + name, Href: "/messages",
			Text: text, RecipientUserID: id.String()}, true
	case aiActionOpenClass:
		classes, err := s.teacherClasses(ctx, actor.UserID)
		if err != nil {
			return dto.AIChatAction{}, false
		}
		for i := range classes {
			if classes[i].ID == id {
				return dto.AIChatAction{Kind: kind, TargetID: id.String(), Label: "Mở lớp " + aiClip(classes[i].Name, 120), Href: "/teacher/classes/" + id.String()}, true
			}
		}
	case aiActionOpenGrading:
		if s.d.Assignment == nil {
			return dto.AIChatAction{}, false
		}
		if ok, err := s.d.Assignment.CanManage(ctx, id, actor.UserID, false); err != nil || !ok {
			return dto.AIChatAction{}, false
		}
		a, err := s.d.Assignment.GetByID(ctx, id, true)
		if err != nil || a == nil {
			return dto.AIChatAction{}, false
		}
		return dto.AIChatAction{Kind: kind, TargetID: id.String(), Label: "Chấm bài: " + aiClip(a.Title, 120), Href: "/teacher/assignments/" + id.String() + "/submissions"}, true
	default: // open_absence_requests, approve_absence_request, reject_absence_request
		status := ""
		if kind != aiActionOpenAbsences {
			status = "pending" // chỉ đơn còn chờ mới duyệt/từ chối được
		}
		req, ok := s.teacherAbsenceRequest(ctx, actor, id, status)
		if !ok {
			return dto.AIChatAction{}, false
		}
		who := aiClip(req.StudentName, 80) + " (buổi " + req.SessionDate + ")"
		label := map[string]string{aiActionOpenAbsences: "Xem đơn xin nghỉ của " + who, aiActionApproveAbsence: "Duyệt đơn xin nghỉ của " + who,
			aiActionRejectAbsence: "Từ chối đơn xin nghỉ của " + who}[kind]
		action := dto.AIChatAction{Kind: kind, TargetID: id.String(), Label: label, Href: "/teacher/absence-requests"}
		if kind != aiActionOpenAbsences {
			action.Text = text // ghi chú gửi kèm quyết định (tuỳ chọn)
		}
		return action, true
	}
	return dto.AIChatAction{}, false
}

// teachesStudent: học sinh đang học một lớp mà giảng viên được phân công.
func (s *AIPlatformToolService) teachesStudent(ctx context.Context, teacherID, studentID uuid.UUID) bool {
	if s.d.DB == nil {
		return false
	}
	classes, err := s.teacherClasses(ctx, teacherID)
	if err != nil || len(classes) == 0 {
		return false
	}
	ids := make([]uuid.UUID, len(classes))
	for i := range classes {
		ids[i] = classes[i].ID
	}
	var n int64
	err = s.d.DB.WithContext(ctx).Raw(`SELECT COUNT(*) FROM student_classes WHERE student_id = ? AND status = 'active' AND class_id IN ?`, studentID, ids).Scan(&n).Error
	return err == nil && n > 0
}

// teacherAbsenceRequest tra đơn `id` trực tiếp qua service (service tự kiểm quyền theo lớp của buổi). status "pending"
// nghĩa là thẻ duyệt/từ chối: cần đúng quyền ghi như Review và đơn còn chờ; status rỗng là thẻ chỉ mở trang đơn.
func (s *AIPlatformToolService) teacherAbsenceRequest(ctx context.Context, actor AIActor, id uuid.UUID, status string) (dto.AbsenceRequestDTO, bool) {
	if s.manage.Absences == nil {
		return dto.AbsenceRequestDTO{}, false
	}
	req, err := s.manage.Absences.GetForTeacher(ctx, actor.UserID, false, id, status == "pending")
	if err != nil || req == nil || (status != "" && req.Status != status) {
		return dto.AbsenceRequestDTO{}, false
	}
	req.Reason = strings.TrimSpace(req.Reason)
	return *req, true
}

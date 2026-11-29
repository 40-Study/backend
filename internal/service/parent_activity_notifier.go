package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// ParentActivityNotifier (contract C1): báo phụ huynh khi con vắng / đi muộn một buổi học hoặc nhận huy hiệu.
// Chỉ gửi cho liên kết ACTIVE có đúng quyền: vắng/muộn cần can_view_attendance, huy hiệu cần can_view_progress — phụ huynh
// bị con tắt quyền xem mục nào thì cũng không nhận thông báo của mục đó.
//
// Gửi thông báo là việc PHỤ: lỗi chỉ ghi log, không làm hỏng thao tác điểm danh / trao huy hiệu đã thành công.
type ParentActivityNotifier struct {
	parents  repository.ParentStudentRepositoryInterface
	users    repository.UserRepositoryInterface
	notifier NotificationServiceInterface
}

func NewParentActivityNotifier(parents repository.ParentStudentRepositoryInterface, users repository.UserRepositoryInterface,
	notifier NotificationServiceInterface) *ParentActivityNotifier {
	return &ParentActivityNotifier{parents: parents, users: users, notifier: notifier}
}

// childNoticeData: payload của notifications.data (contract C1).
type childNoticeData struct {
	ChildID         uuid.UUID  `json:"child_id"`
	ChildName       string     `json:"child_name"`
	SessionID       *uuid.UUID `json:"session_id,omitempty"`
	LateMinutes     *int       `json:"late_minutes,omitempty"`
	AchievementID   *uuid.UUID `json:"achievement_id,omitempty"`
	AchievementName *string    `json:"achievement_name,omitempty"`
}

// NotifyAttendance gọi SAU khi ghi điểm danh một buổi; chỉ absent/late phát thông báo.
func (n *ParentActivityNotifier) NotifyAttendance(ctx context.Context, childID, sessionID uuid.UUID, status model.AttendanceStatus, lateMinutes int) {
	if n == nil || (status != model.AttendanceAbsent && status != model.AttendanceLate) {
		return
	}
	n.send(ctx, childID, func(r model.ParentStudentRelation) bool { return r.CanViewAttendance }, func(name string) (string, string, string, childNoticeData) {
		data := childNoticeData{SessionID: &sessionID}
		if status == model.AttendanceAbsent {
			return model.NotificationTypeChildAbsent, "Con vắng buổi học", fmt.Sprintf("%s đã vắng mặt ở một buổi học.", name), data
		}
		data.LateMinutes = &lateMinutes
		content := fmt.Sprintf("%s đã đi muộn ở một buổi học.", name)
		if lateMinutes > 0 {
			content = fmt.Sprintf("%s đã đi muộn %d phút ở một buổi học.", name, lateMinutes)
		}
		return model.NotificationTypeChildLate, "Con đi học muộn", content, data
	})
}

// NotifyAchievement gọi SAU khi con nhận huy hiệu. Exported để logic mốc streak (lane gamification) gọi cùng một đường.
func (n *ParentActivityNotifier) NotifyAchievement(ctx context.Context, childID uuid.UUID, achievementID *uuid.UUID, achievementName string) {
	if n == nil {
		return
	}
	n.send(ctx, childID, func(r model.ParentStudentRelation) bool { return r.CanViewProgress }, func(name string) (string, string, string, childNoticeData) {
		return model.NotificationTypeChildAchievement, "Con nhận huy hiệu mới",
			fmt.Sprintf("%s vừa đạt huy hiệu \"%s\".", name, achievementName),
			childNoticeData{AchievementID: achievementID, AchievementName: &achievementName}
	})
}

type childNoticeBuilder func(childName string) (notificationType, title, content string, data childNoticeData)

func (n *ParentActivityNotifier) send(ctx context.Context, childID uuid.UUID, allowed func(model.ParentStudentRelation) bool, build childNoticeBuilder) {
	relations, err := n.parents.GetParentsByStudentID(ctx, childID)
	if err != nil {
		log.Printf("[WARN] parent activity notice: list parents of %s: %v", childID, err)
		return
	}
	recipients := []uuid.UUID{}
	for _, r := range relations {
		if r.Status == model.ParentStudentStatusActive && allowed(r) {
			recipients = append(recipients, r.ParentUserID)
		}
	}
	if len(recipients) == 0 {
		return
	}
	child, err := n.users.FindUserByID(ctx, childID)
	if err != nil {
		log.Printf("[WARN] parent activity notice: load child %s: %v", childID, err)
		return
	}
	childName := "Con"
	if child != nil {
		childName = displayName(child) // cùng cách hiển thị tên với withdrawal_service.go
	}
	typ, title, content, data := build(childName)
	data.ChildID, data.ChildName = childID, childName
	raw, err := json.Marshal(data)
	if err != nil {
		log.Printf("[WARN] parent activity notice: marshal: %v", err)
		return
	}
	refType := "user"
	if err := n.notifier.SendNotification(dto.CreateNotificationDTO{Title: title, Content: content, NotificationType: typ,
		ReferenceType: &refType, ReferenceID: &childID, UserIDs: recipients, Data: raw}); err != nil {
		log.Printf("[WARN] parent activity notice %s for child %s: %v", typ, childID, err)
	}
}

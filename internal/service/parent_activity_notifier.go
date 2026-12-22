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
	// attendanceNotices: xoá thông báo vắng/muộn đã gửi khi điểm danh được sửa (WithAttendanceNoticeStore); nil = không xoá.
	attendanceNotices attendanceNoticeStore
}

// attendanceNoticeStore: phần NotificationRepository dùng để gỡ thông báo vắng/muộn của một buổi.
type attendanceNoticeStore interface {
	DeleteChildAttendanceNotices(childID, sessionID uuid.UUID) error
}

// WithAttendanceNoticeStore gắn nơi xoá thông báo vắng/muộn cũ (setter để không đổi chữ ký NewParentActivityNotifier).
func (n *ParentActivityNotifier) WithAttendanceNoticeStore(store attendanceNoticeStore) *ParentActivityNotifier {
	n.attendanceNotices = store
	return n
}

// RetractAttendanceNotices gỡ thông báo child_absent/child_late đã gửi cho buổi này (giáo viên sửa điểm danh vắng/muộn thành
// trạng thái khác). Lỗi chỉ log như mọi thông báo phụ huynh.
func (n *ParentActivityNotifier) RetractAttendanceNotices(_ context.Context, childID, sessionID uuid.UUID) {
	if n == nil || n.attendanceNotices == nil {
		return
	}
	if err := n.attendanceNotices.DeleteChildAttendanceNotices(childID, sessionID); err != nil {
		log.Printf("[WARN] retract attendance notices for child %s session %s: %v", childID, sessionID, err)
	}
}

func NewParentActivityNotifier(parents repository.ParentStudentRepositoryInterface, users repository.UserRepositoryInterface,
	notifier NotificationServiceInterface) *ParentActivityNotifier {
	return &ParentActivityNotifier{parents: parents, users: users, notifier: notifier}
}

// childNoticeData: payload của notifications.data (contract C1 + UC-G8).
type childNoticeData struct {
	ChildID         uuid.UUID  `json:"child_id"`
	ChildName       string     `json:"child_name"`
	SessionID       *uuid.UUID `json:"session_id,omitempty"`
	LateMinutes     *int       `json:"late_minutes,omitempty"`
	AchievementID   *uuid.UUID `json:"achievement_id,omitempty"`
	AchievementName *string    `json:"achievement_name,omitempty"`
	EvaluationID    *uuid.UUID `json:"evaluation_id,omitempty"`
	SourceType      string     `json:"source_type,omitempty"`
	SessionTitle    string     `json:"session_title,omitempty"`
	OverallScore    *int       `json:"overall_score,omitempty"`
	PerformanceBand string     `json:"performance_band,omitempty"`
	RiskLevel       string     `json:"risk_level,omitempty"`
	// Điểm đã chốt (child_grade_published): client dựng link tới điểm/bài của con.
	ClassID      *uuid.UUID `json:"class_id,omitempty"`
	GradeID      *uuid.UUID `json:"grade_id,omitempty"`
	AssignmentID *uuid.UUID `json:"assignment_id,omitempty"`
	GradeTitle   string     `json:"grade_title,omitempty"`
	// Con mất tập trung khi học video (child_distracted, learning_focus_alert.go).
	LearningSessionID *uuid.UUID `json:"learning_session_id,omitempty"`
	LessonID          *uuid.UUID `json:"lesson_id,omitempty"`
	FocusScore        *int       `json:"focus_score,omitempty"`
	FocusLabel        string     `json:"focus_label,omitempty"`
	TabSwitches       *int       `json:"tab_switches,omitempty"`
	AwayMinutes       *int       `json:"away_minutes,omitempty"`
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

// NotifySessionEvaluated (UC-G8): gửi báo cáo đánh giá hiệu suất AI của từng video hoặc buổi học trực tuyến
// tới toàn bộ phụ huynh đang liên kết có quyền xem tiến độ (child_session_evaluated) VÀ tới học sinh (session_evaluated).
// Trả về số lượng phụ huynh đã được gửi thông báo.
func (n *ParentActivityNotifier) NotifySessionEvaluated(ctx context.Context, eval *model.SessionEvaluation, headline string) int {
	if n == nil || eval == nil || n.notifier == nil {
		return 0
	}
	evalID := eval.ID
	score := eval.OverallScore
	sourceLabel := "bài học video"
	if eval.SourceType == model.SessionEvalSourceLive {
		sourceLabel = "buổi học trực tuyến"
	}

	parentCount := 0
	relations, err := n.parents.GetParentsByStudentID(ctx, eval.StudentID)
	if err != nil {
		log.Printf("[WARN] session eval notice: list parents of %s: %v", eval.StudentID, err)
	} else {
		// Hai nhóm: phụ huynh được xem điểm nhận headline AI; phụ huynh bị con tắt quyền xem điểm nhận câu chung (headline có
		// thể nhắc kết quả câu hỏi kiểm tra).
		withGrades, withoutGrades := []uuid.UUID{}, []uuid.UUID{}
		for _, r := range relations {
			if r.Status != model.ParentStudentStatusActive || !r.CanViewProgress {
				continue
			}
			if r.CanViewGrades {
				withGrades = append(withGrades, r.ParentUserID)
			} else {
				withoutGrades = append(withoutGrades, r.ParentUserID)
			}
		}
		if len(withGrades)+len(withoutGrades) > 0 {
			childName := "Con"
			if child, err := n.users.FindUserByID(ctx, eval.StudentID); err == nil && child != nil {
				childName = displayName(child)
			}
			title := fmt.Sprintf("AI đánh giá %s của %s (%d/100)", sourceLabel, childName, score)
			generic := fmt.Sprintf("%s vừa hoàn thành %s \"%s\" với điểm hiệu suất %d/100. Nhấn để xem đánh giá chi tiết.", childName, sourceLabel, eval.SessionTitle, score)
			data := childNoticeData{
				ChildID:         eval.StudentID,
				ChildName:       childName,
				EvaluationID:    &evalID,
				SourceType:      eval.SourceType,
				SessionTitle:    eval.SessionTitle,
				OverallScore:    &score,
				PerformanceBand: eval.PerformanceBand,
				RiskLevel:       eval.RiskLevel,
			}
			raw, err := json.Marshal(data)
			if err == nil {
				refType := "session_evaluation"
				for _, group := range []struct {
					ids     []uuid.UUID
					content string
				}{{withGrades, headline}, {withoutGrades, generic}} {
					if len(group.ids) == 0 {
						continue
					}
					content := group.content
					if content == "" {
						content = generic
					}
					if err := n.notifier.SendNotification(dto.CreateNotificationDTO{
						Title:            title,
						Content:          content,
						NotificationType: model.NotificationTypeChildSessionEvaluated,
						ReferenceType:    &refType,
						ReferenceID:      &evalID,
						UserIDs:          group.ids,
						Data:             raw,
					}); err != nil {
						log.Printf("[WARN] session eval parent notice for %s: %v", eval.StudentID, err)
					} else {
						parentCount += len(group.ids)
					}
				}
			}
		}
	}

	// Gửi thông báo bấm-vào-xem cho chính học sinh.
	studentTitle := fmt.Sprintf("Đánh giá AI sau %s: %d/100", sourceLabel, score)
	studentContent := headline
	if studentContent == "" {
		studentContent = fmt.Sprintf("Báo cáo AI cho %s \"%s\" đã sẵn sàng. Nhấn để xem chi tiết.", sourceLabel, eval.SessionTitle)
	}
	studentData, err := json.Marshal(map[string]interface{}{
		"evaluation_id":    evalID,
		"source_type":      eval.SourceType,
		"session_title":    eval.SessionTitle,
		"overall_score":    score,
		"performance_band": eval.PerformanceBand,
	})
	if err == nil {
		refType := "session_evaluation"
		if err := n.notifier.SendNotification(dto.CreateNotificationDTO{
			Title:            studentTitle,
			Content:          studentContent,
			NotificationType: model.NotificationTypeSessionEvaluated,
			ReferenceType:    &refType,
			ReferenceID:      &evalID,
			UserIDs:          []uuid.UUID{eval.StudentID},
			Data:             studentData,
		}); err != nil {
			log.Printf("[WARN] session eval student notice for %s: %v", eval.StudentID, err)
		}
	}

	return parentCount
}

// NotifyParentEvaluationNote báo học sinh khi phụ huynh để lại lời nhắn khích lệ trên báo cáo đánh giá buổi học.
func (n *ParentActivityNotifier) NotifyParentEvaluationNote(ctx context.Context, eval *model.SessionEvaluation, parentName, note string) {
	if n == nil || eval == nil || n.notifier == nil {
		return
	}
	evalID := eval.ID
	if parentName == "" {
		parentName = "Phụ huynh"
	}
	raw, err := json.Marshal(map[string]interface{}{
		"evaluation_id": evalID,
		"source_type":   eval.SourceType,
		"session_title": eval.SessionTitle,
		"parent_name":   parentName,
	})
	if err != nil {
		return
	}
	refType := "session_evaluation"
	if err := n.notifier.SendNotification(dto.CreateNotificationDTO{
		Title:            fmt.Sprintf("%s đã nhắn về buổi học \"%s\"", parentName, eval.SessionTitle),
		Content:          note,
		NotificationType: model.NotificationTypeSessionEvaluated,
		ReferenceType:    &refType,
		ReferenceID:      &evalID,
		UserIDs:          []uuid.UUID{eval.StudentID},
		Data:             raw,
	}); err != nil {
		log.Printf("[WARN] parent evaluation note notice for %s: %v", eval.StudentID, err)
	}
}

type childNoticeBuilder func(childName string) (notificationType, title, content string, data childNoticeData)

// send trả số phụ huynh đã được gửi (0 khi không có ai hoặc gửi lỗi).
func (n *ParentActivityNotifier) send(ctx context.Context, childID uuid.UUID, allowed func(model.ParentStudentRelation) bool, build childNoticeBuilder) int {
	relations, err := n.parents.GetParentsByStudentID(ctx, childID)
	if err != nil {
		log.Printf("[WARN] parent activity notice: list parents of %s: %v", childID, err)
		return 0
	}
	recipients := []uuid.UUID{}
	for _, r := range relations {
		if r.Status == model.ParentStudentStatusActive && allowed(r) {
			recipients = append(recipients, r.ParentUserID)
		}
	}
	if len(recipients) == 0 {
		return 0
	}
	child, err := n.users.FindUserByID(ctx, childID)
	if err != nil {
		log.Printf("[WARN] parent activity notice: load child %s: %v", childID, err)
		return 0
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
		return 0
	}
	refType := "user"
	if err := n.notifier.SendNotification(dto.CreateNotificationDTO{Title: title, Content: content, NotificationType: typ,
		ReferenceType: &refType, ReferenceID: &childID, UserIDs: recipients, Data: raw}); err != nil {
		log.Printf("[WARN] parent activity notice %s for child %s: %v", typ, childID, err)
		return 0
	}
	return len(recipients)
}

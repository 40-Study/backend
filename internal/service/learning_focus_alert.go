package service

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// Cảnh báo phụ huynh khi con mất tập trung lúc học video (child_distracted, bug Discord 1578982105466273852).
//
// Quyết định user (06/12): gửi MỖI phiên đạt điều kiện, không giới hạn số lần; phụ huynh tắt được bằng
// notification_settings.push_child_focus_alerts. Vì không giới hạn, luật dưới chỉ chặn trường hợp THIẾU BẰNG CHỨNG hoặc
// QUÁ MUỘN, còn độ chính xác dựa vào phần tinh chỉnh dòng thời gian ở learning_focus_rules.go.
const (
	// focusAlertMinStudyMs: thời gian học tính điểm (đã trừ nghỉ giải lao) tối thiểu 3 phút — một phiên 1–2 phút có một
	// lần chuyển tab là quá ít dữ liệu để báo phụ huynh.
	focusAlertMinStudyMs = 3 * 60_000
	// focusAlertMaxDelay: phiên treo được chốt muộn (lúc học viên mở phiên mới, có khi vài ngày sau) thì không báo nữa —
	// cảnh báo về buổi học đã qua lâu không còn giúp phụ huynh can thiệp.
	focusAlertMaxDelay = 6 * time.Hour
)

// focusAlert là nội dung một cảnh báo đã quyết định gửi.
type focusAlert struct {
	LearningSessionID uuid.UUID
	LessonID          uuid.UUID
	LessonTitle       string
	Score             int
	Label             string
	TabSwitches       int
	AwayMinutes       int
	AvgRate           float64
	ForwardSeeks      int
}

// decideFocusAlert (hàm thuần): phiên vừa chốt LẦN ĐẦU có cần báo phụ huynh không. Chỉ distracted/superficial; abandoned
// ("rời sớm") là chuyện khác, đã có trong phiếu đánh giá.
func decideFocusAlert(sess *model.LearningSession, res focusResult, now time.Time) (focusAlert, bool) {
	if sess == nil || sess.EndedAt == nil || res.score == nil || res.label == nil {
		return focusAlert{}, false
	}
	if *res.label != model.LearningLabelDistracted && *res.label != model.LearningLabelSuperficial {
		return focusAlert{}, false
	}
	if res.timeline.totalMs < focusAlertMinStudyMs || now.Sub(*sess.EndedAt) > focusAlertMaxDelay {
		return focusAlert{}, false
	}
	t := res.timeline
	awayMs := t.totalMs - t.activeMs
	if awayMs < 0 {
		awayMs = 0
	}
	return focusAlert{
		LearningSessionID: sess.ID,
		LessonID:          sess.LessonID,
		Score:             *res.score,
		Label:             *res.label,
		TabSwitches:       t.switches,
		AwayMinutes:       int(math.Round(float64(awayMs) / 60_000)),
		AvgRate:           t.avgRate(),
		ForwardSeeks:      t.forwardSeeks,
	}, true
}

// focusAlertText dựng tiêu đề + nội dung có LÝ DO cụ thể, để phụ huynh biết con đã làm gì chứ không chỉ một con số.
func focusAlertText(childName string, a focusAlert) (title, content string) {
	lesson := strings.TrimSpace(a.LessonTitle)
	if lesson == "" {
		lesson = "bài học video"
	} else {
		lesson = fmt.Sprintf("\"%s\"", lesson)
	}
	reasons := []string{}
	if a.Label == model.LearningLabelSuperficial {
		title = fmt.Sprintf("%s học lướt bài video", childName)
		reasons = append(reasons, fmt.Sprintf("xem ở tốc độ %.1fx", a.AvgRate))
		if a.ForwardSeeks > 0 {
			reasons = append(reasons, fmt.Sprintf("tua bỏ qua %d đoạn", a.ForwardSeeks))
		}
		content = fmt.Sprintf("%s học lướt %s (%d/100 điểm tập trung): %s.", childName, lesson, a.Score, strings.Join(reasons, ", "))
		return title, content
	}
	title = fmt.Sprintf("%s mất tập trung khi học", childName)
	if a.TabSwitches > 0 {
		reasons = append(reasons, fmt.Sprintf("chuyển tab/ứng dụng %d lần", a.TabSwitches))
	}
	if a.AwayMinutes > 0 {
		reasons = append(reasons, fmt.Sprintf("rời màn hình khoảng %d phút", a.AwayMinutes))
	}
	if len(reasons) == 0 {
		reasons = append(reasons, "điểm tập trung thấp")
	}
	content = fmt.Sprintf("%s mất tập trung khi học %s (%d/100 điểm tập trung): %s.", childName, lesson, a.Score, strings.Join(reasons, ", "))
	return title, content
}

// NotifyFocusAlert gửi child_distracted tới phụ huynh đang liên kết có quyền xem tiến độ (can_view_progress). Cài đặt
// push_child_focus_alerts lọc ở NotificationService (tắt thì vẫn lưu hộp thông báo, chỉ không đẩy realtime/push).
func (n *ParentActivityNotifier) NotifyFocusAlert(ctx context.Context, childID uuid.UUID, a focusAlert) {
	if n == nil {
		return
	}
	n.send(ctx, childID, func(r model.ParentStudentRelation) bool { return r.CanViewProgress }, func(name string) (string, string, string, childNoticeData) {
		title, content := focusAlertText(name, a)
		sessionID, lessonID := a.LearningSessionID, a.LessonID
		score, switches, away := a.Score, a.TabSwitches, a.AwayMinutes
		return model.NotificationTypeChildDistracted, title, content, childNoticeData{
			LearningSessionID: &sessionID,
			LessonID:          &lessonID,
			SessionTitle:      a.LessonTitle,
			FocusScore:        &score,
			FocusLabel:        a.Label,
			TabSwitches:       &switches,
			AwayMinutes:       &away,
		}
	})
}

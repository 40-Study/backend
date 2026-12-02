package service

import (
	"context"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// Cửa sổ truy cập của người dạy thay (SSOT, mọi quyền cấp qua việc dạy thay đều dùng hàm ở file này). Người dạy thay không
// thuộc teacher_classes nên chỉ có quyền quanh đúng buổi mình dạy: từ substituteAccessLead trước giờ bắt đầu tới
// substituteAccessGrace sau giờ kết thúc (giờ Việt Nam). Buổi đã huỷ không cấp gì. Hết cửa sổ thì như người ngoài.
const (
	substituteAccessLead  = 24 * time.Hour // chuẩn bị bài, xem lớp trước buổi dạy
	substituteAccessGrace = 48 * time.Hour // bổ sung điểm danh sau buổi, kể cả qua cuối tuần
)

// substituteWindowOpen: now nằm trong cửa sổ của buổi. Giờ bắt đầu/kết thúc hỏng (không đọc được) thì KHÔNG cấp gì (đóng khi lỗi).
func substituteWindowOpen(sess *model.ClassSession, now time.Time) bool {
	if sess.Status == model.SessionCancelled {
		return false
	}
	start, startErr := sess.StartTime.On(sess.Date, sessionDayZone)
	end, endErr := sess.EndTime.On(sess.Date, sessionDayZone)
	if startErr != nil || endErr != nil {
		return false
	}
	return !now.Before(start.Add(-substituteAccessLead)) && now.Before(end.Add(substituteAccessGrace))
}

// isActiveSubstitute: actorID được chỉ định dạy thay buổi này và buổi đang trong cửa sổ truy cập.
func isActiveSubstitute(session *model.ClassSession, actorID uuid.UUID, now time.Time) bool {
	return session.SubstituteTeacherID != nil && *session.SubstituteTeacherID == actorID && substituteWindowOpen(session, now)
}

// substituteQueryRange: khoảng ngày (nới hai ngày mỗi phía) chứa mọi buổi có thể đang trong cửa sổ tại now, để truy vấn ngắn.
func substituteQueryRange(now time.Time) (from, to time.Time) {
	return now.Add(-substituteAccessGrace).AddDate(0, 0, -2), now.Add(substituteAccessLead).AddDate(0, 0, 2)
}

func anySubstituteWindowOpen(sessions []model.ClassSession, now time.Time) bool {
	for i := range sessions {
		if substituteWindowOpen(&sessions[i], now) {
			return true
		}
	}
	return false
}

// hasOpenSubstituteInClass: userID dạy thay ít nhất một buổi của lớp đang trong cửa sổ truy cập.
func hasOpenSubstituteInClass(ctx context.Context, repo repository.ClassRepositoryInterface, classID, userID uuid.UUID, now time.Time) (bool, error) {
	from, to := substituteQueryRange(now)
	sessions, err := repo.ListSubstituteSessionsInClass(ctx, classID, userID, from, to)
	if err != nil {
		return false, err
	}
	return anySubstituteWindowOpen(sessions, now), nil
}

// hasOpenSubstituteForLivestream: userID dạy thay một buổi gắn với phiên live này và buổi đang trong cửa sổ truy cập.
func hasOpenSubstituteForLivestream(ctx context.Context, repo repository.ClassRepositoryInterface, livestreamSessionID, userID uuid.UUID, now time.Time) (bool, error) {
	from, to := substituteQueryRange(now)
	sessions, err := repo.ListSubstituteSessionsForLivestream(ctx, livestreamSessionID, userID, from, to)
	if err != nil {
		return false, err
	}
	return anySubstituteWindowOpen(sessions, now), nil
}

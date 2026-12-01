package service

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/model"
)

// ErrLivekitUnavailable: LiveKit đã cấu hình nhưng không gọi được ở tầng mạng (sai địa chỉ, chưa chạy, timeout) —
// xem isLivekitUnreachable. Khác ErrLivekitNotConfigured (thiếu biến môi trường). Handler trả 503 ERR_LIVE_UNAVAILABLE
// kèm reason LIVEKIT_UNREACHABLE; startSession trả lỗi này TRƯỚC khi ghi DB nên phiên vẫn "scheduled".
var ErrLivekitUnavailable = errors.New("livekit server is unreachable")

// Mã lỗi ổn định của POST /livestream/:id/join khi phiên không vào được (409). Trường "error" giữ chuỗi cũ (trước đây
// trả 500 {"error": "..."}) để client đang đọc chuỗi đó không bị gãy.
const (
	JoinCodeSessionEnded     = "SESSION_ENDED"
	JoinCodeSessionCancelled = "SESSION_CANCELLED"
	JoinCodeSessionNotLive   = "SESSION_NOT_LIVE"
	JoinCodeSessionFull      = "SESSION_FULL"
)

func joinConflict(code, message, legacy string) *apperr.KnownError {
	return (&apperr.KnownError{Status: http.StatusConflict, Code: code, Message: message}).
		WithFields(map[string]any{"error": legacy})
}

// checkJoinable: phiên đã kết thúc/đã huỷ thì không ai vào được (không cấp token LiveKit); phiên chưa live chỉ vào
// sớm được trong khung giờ cho phép (host 30 phút, người khác 10 phút trước giờ hẹn).
func checkJoinable(session *model.LivestreamSession, isHost bool, now time.Time) error {
	switch session.Status {
	case model.LivestreamStatusLive:
		return nil
	case model.LivestreamStatusEnded:
		return joinConflict(JoinCodeSessionEnded, "Buổi học đã kết thúc.", "session has ended")
	case model.LivestreamStatusCancelled:
		return joinConflict(JoinCodeSessionCancelled, "Buổi học đã bị huỷ.", "session was cancelled")
	}
	if session.ScheduledAt != nil {
		earlyMinutes := 10
		if isHost {
			earlyMinutes = 30
		}
		if now.After(session.ScheduledAt.Add(-time.Duration(earlyMinutes) * time.Minute)) {
			return nil
		}
	}
	return joinConflict(JoinCodeSessionNotLive, "Buổi học chưa bắt đầu.", "session is not live")
}

func errSessionFull() error {
	return joinConflict(JoinCodeSessionFull, "Phòng học đã đủ người.", "session is full")
}

// checkCapacity: SESSION_FULL khi phòng có giới hạn và số người đang có mặt đã chạm giới hạn, trừ host và người đang
// có mặt sẵn (existing active) — họ vào lại không chiếm thêm chỗ.
func (s *LivestreamService) checkCapacity(ctx context.Context, session *model.LivestreamSession, userID uuid.UUID, existing *model.Participant) error {
	if session.MaxViewers <= 0 || userID == session.HostID || (existing != nil && existing.IsActive) {
		return nil
	}
	count, _ := s.participantRepo.CountActiveBySession(ctx, session.ID)
	if count >= session.MaxViewers {
		return errSessionFull()
	}
	return nil
}

// livestreamUserFinder: đọc hồ sơ người dùng để lấy tên hiển thị (LiveKit display name, user_name trong roster).
type livestreamUserFinder interface {
	FindUserByID(ctx context.Context, id uuid.UUID) (*model.User, error)
}

// SetUserFinder: nguồn hồ sơ cho tên hiển thị khi vào phòng. nil = token không mang tên (client hiển thị identity).
func (s *LivestreamService) SetUserFinder(f livestreamUserFinder) {
	s.users = f
}

// participantDisplayName: tên lấy từ hồ sơ trên server, không bao giờ từ body request (tránh mạo danh trong phòng).
func (s *LivestreamService) participantDisplayName(ctx context.Context, userID uuid.UUID) (string, error) {
	if s.users == nil {
		return "", nil
	}
	u, err := s.users.FindUserByID(ctx, userID)
	if err != nil {
		return "", err
	}
	return userDisplayName(u), nil
}

// userDisplayName: họ tên nếu có, không thì user_name. Dùng chung cho roster livestream và chat.
func userDisplayName(u *model.User) string {
	if u == nil {
		return ""
	}
	if u.FullName != nil && strings.TrimSpace(*u.FullName) != "" {
		return *u.FullName
	}
	return u.UserName
}

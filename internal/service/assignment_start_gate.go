package service

// assignment_start_gate.go: bài đã công bố nhưng hẹn giờ bắt đầu (start_time ở tương lai, trạng thái "scheduled"). Học viên
// được biết bài tồn tại và giờ bắt đầu (thông báo "Bắt đầu lúc ...", tab "Chưa mở" trên web), nhưng trước giờ đó KHÔNG đọc
// được đề, code mẫu, test case và KHÔNG chạy thử / nộp được. Người quản lý bài (giáo viên, admin, chủ/quản trị tổ chức của
// lớp) không bị ảnh hưởng để còn soạn và thử bài.

import (
	"context"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// ErrAssignmentNotStarted: học viên chạy thử / nộp / mở màn làm bài trước giờ bắt đầu.
var ErrAssignmentNotStarted = cerr(409, "ASSIGNMENT_NOT_STARTED", "Bài tập chưa đến giờ bắt đầu. Hãy quay lại khi bài mở.")

// AssignmentNotStarted: bài có giờ bắt đầu và giờ đó chưa tới.
func AssignmentNotStarted(a *model.Assignment, now time.Time) bool {
	return a != nil && a.StartTime != nil && a.StartTime.After(now)
}

// HideAssignmentContentBeforeStart gỡ nội dung làm bài khỏi bản trả về (bản trong DB giữ nguyên). Giữ tiêu đề, loại, ngôn
// ngữ, độ khó và các mốc giờ để client hiện "Chưa mở".
func HideAssignmentContentBeforeStart(a *model.Assignment) {
	a.Description, a.StarterCode, a.TestCases = "", "", nil
}

func hideAssignmentDTOContentBeforeStart(d *dto.AssignmentResponseDTO) {
	d.Description, d.StarterCode = "", ""
}

// requireStarted chặn học viên chạy thử / nộp bài trước giờ bắt đầu; người quản lý bài thì luôn qua.
func (s *SubmissionService) requireStarted(ctx context.Context, a *model.Assignment, userID uuid.UUID, isAdmin bool) error {
	if !AssignmentNotStarted(a, time.Now()) {
		return nil
	}
	manage, err := s.canManageAssignment(ctx, a, userID, isAdmin)
	if err != nil {
		return err
	}
	if manage {
		return nil
	}
	return ErrAssignmentNotStarted
}

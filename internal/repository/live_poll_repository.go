package repository

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// LivePollRepositoryInterface: câu hỏi nhanh trong buổi live (bảng live_polls, live_poll_votes).
type LivePollRepositoryInterface interface {
	// CreateWithinLimit tạo câu hỏi nếu phiên chưa đủ limit câu; ErrLivePollLimit khi đã đủ. Đếm và ghi cùng một giao
	// dịch dưới khoá theo phiên nên nhiều người tạo cùng lúc không vượt được giới hạn.
	CreateWithinLimit(ctx context.Context, poll *model.LivePoll, limit int) error
	GetByID(ctx context.Context, id uuid.UUID) (*model.LivePoll, error)
	ListBySession(ctx context.Context, sessionID uuid.UUID) ([]model.LivePoll, error)
	// Close chỉ đóng câu đang mở và chốt số học viên của phòng; changed=false khi nó đã đóng từ trước.
	Close(ctx context.Context, id uuid.UUID, at time.Time) (changed bool, err error)
	// CloseOpenBySession đóng mọi câu còn mở của phiên (phiên kết thúc) và trả id các câu vừa đóng.
	CloseOpenBySession(ctx context.Context, sessionID uuid.UUID, at time.Time) ([]uuid.UUID, error)
	Reveal(ctx context.Context, id uuid.UUID) error
	SetCorrectOption(ctx context.Context, id uuid.UUID, option *int) error
	// UpsertVote ghi hoặc đổi phiếu CHỈ khi câu còn mở (một câu lệnh; FOR SHARE khoá hàng câu hỏi nên đóng câu hỏi đang
	// diễn ra thì phiếu chờ rồi thấy trạng thái đóng, không ghi lọt sau lúc đóng).
	UpsertVote(ctx context.Context, pollID, userID uuid.UUID, optionIndex int) (applied bool, err error)
	CountsByPoll(ctx context.Context, pollIDs []uuid.UUID) (map[uuid.UUID]map[int]int, error)
	VotesOfUser(ctx context.Context, pollIDs []uuid.UUID, userID uuid.UUID) (map[uuid.UUID]int, error)
	Voters(ctx context.Context, pollID uuid.UUID) ([]model.LivePollVote, error)
	// VotersByPolls: như Voters cho nhiều câu hỏi trong một truy vấn, nhóm theo câu hỏi, mỗi nhóm theo thứ tự bỏ phiếu.
	VotersByPolls(ctx context.Context, pollIDs []uuid.UUID) (map[uuid.UUID][]model.LivePollVote, error)
	// EligibleStudentCount: học viên đã vào phòng của phiên ở bất kỳ lúc nào (kể cả đã rời), trừ người bị kick.
	EligibleStudentCount(ctx context.Context, sessionID uuid.UUID) (int, error)
	// ManagerUserIDs: giáo viên đang trong phòng, để gửi số liệu riêng cho họ khi chưa công bố.
	ManagerUserIDs(ctx context.Context, sessionID uuid.UUID) ([]uuid.UUID, error)
}

type LivePollRepository struct{ db *gorm.DB }

func NewLivePollRepository(db *gorm.DB) *LivePollRepository { return &LivePollRepository{db: db} }

// ErrLivePollLimit: phiên đã đủ số câu hỏi cho phép.
var ErrLivePollLimit = errors.New("live poll limit reached")

func (r *LivePollRepository) CreateWithinLimit(ctx context.Context, poll *model.LivePoll, limit int) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", "live_polls:"+poll.LivestreamSessionID.String()).Error; err != nil {
			return err
		}
		var n int64
		if err := tx.Model(&model.LivePoll{}).Where("livestream_session_id = ?", poll.LivestreamSessionID).Count(&n).Error; err != nil {
			return err
		}
		if n >= int64(limit) {
			return ErrLivePollLimit
		}
		return tx.Create(poll).Error
	})
}

func (r *LivePollRepository) GetByID(ctx context.Context, id uuid.UUID) (*model.LivePoll, error) {
	var poll model.LivePoll
	err := r.db.WithContext(ctx).Where("id = ?", id).Take(&poll).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &poll, nil
}

func (r *LivePollRepository) ListBySession(ctx context.Context, sessionID uuid.UUID) ([]model.LivePoll, error) {
	var polls []model.LivePoll
	err := r.db.WithContext(ctx).Where("livestream_session_id = ?", sessionID).Order("created_at ASC, id ASC").Find(&polls).Error
	return polls, err
}

// closePollSQL đóng câu hỏi và chốt eligible_count trong cùng một câu lệnh. Phần WHERE (id hoặc phiên) do người gọi thêm.
const closePollSQL = `UPDATE live_polls SET status = ?, closed_at = ?, updated_at = ?,
	eligible_count = (SELECT COUNT(DISTINCT p.user_id) FROM participants p
		WHERE p.session_id = live_polls.livestream_session_id AND p.role = ? AND p.is_kicked IS NOT TRUE AND p.deleted_at IS NULL)
	WHERE status = ? AND deleted_at IS NULL AND `

func (r *LivePollRepository) Close(ctx context.Context, id uuid.UUID, at time.Time) (bool, error) {
	res := r.db.WithContext(ctx).Exec(closePollSQL+"id = ?",
		model.LivePollStatusClosed, at, at, model.ParticipantRoleStudent, model.LivePollStatusOpen, id)
	return res.RowsAffected > 0, res.Error
}

func (r *LivePollRepository) CloseOpenBySession(ctx context.Context, sessionID uuid.UUID, at time.Time) ([]uuid.UUID, error) {
	var rows []struct{ ID uuid.UUID }
	err := r.db.WithContext(ctx).Raw(closePollSQL+"livestream_session_id = ? RETURNING id",
		model.LivePollStatusClosed, at, at, model.ParticipantRoleStudent, model.LivePollStatusOpen, sessionID).Scan(&rows).Error
	ids := make([]uuid.UUID, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	return ids, err
}

func (r *LivePollRepository) Reveal(ctx context.Context, id uuid.UUID) error {
	return r.db.WithContext(ctx).Model(&model.LivePoll{}).Where("id = ?", id).Update("revealed", true).Error
}

func (r *LivePollRepository) SetCorrectOption(ctx context.Context, id uuid.UUID, option *int) error {
	return r.db.WithContext(ctx).Model(&model.LivePoll{}).Where("id = ?", id).Update("correct_option", option).Error
}

func (r *LivePollRepository) UpsertVote(ctx context.Context, pollID, userID uuid.UUID, optionIndex int) (bool, error) {
	res := r.db.WithContext(ctx).Exec(`
		INSERT INTO live_poll_votes (poll_id, user_id, option_index, created_at, updated_at)
		SELECT id, ?, ?, now(), now() FROM live_polls WHERE id = ? AND status = ? AND deleted_at IS NULL FOR SHARE
		ON CONFLICT (poll_id, user_id) DO UPDATE SET option_index = EXCLUDED.option_index, updated_at = now()`,
		userID, optionIndex, pollID, model.LivePollStatusOpen)
	return res.RowsAffected > 0, res.Error
}

func (r *LivePollRepository) CountsByPoll(ctx context.Context, pollIDs []uuid.UUID) (map[uuid.UUID]map[int]int, error) {
	out := map[uuid.UUID]map[int]int{}
	if len(pollIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		PollID      uuid.UUID
		OptionIndex int
		N           int
	}
	err := r.db.WithContext(ctx).Model(&model.LivePollVote{}).Select("poll_id, option_index, count(*) AS n").
		Where("poll_id IN ?", pollIDs).Group("poll_id, option_index").Scan(&rows).Error
	for _, row := range rows {
		if out[row.PollID] == nil {
			out[row.PollID] = map[int]int{}
		}
		out[row.PollID][row.OptionIndex] = row.N
	}
	return out, err
}

func (r *LivePollRepository) VotesOfUser(ctx context.Context, pollIDs []uuid.UUID, userID uuid.UUID) (map[uuid.UUID]int, error) {
	out := map[uuid.UUID]int{}
	if len(pollIDs) == 0 {
		return out, nil
	}
	var votes []model.LivePollVote
	err := r.db.WithContext(ctx).Where("poll_id IN ? AND user_id = ?", pollIDs, userID).Find(&votes).Error
	for _, v := range votes {
		out[v.PollID] = v.OptionIndex
	}
	return out, err
}

func (r *LivePollRepository) Voters(ctx context.Context, pollID uuid.UUID) ([]model.LivePollVote, error) {
	var votes []model.LivePollVote
	err := r.db.WithContext(ctx).Preload("User").Where("poll_id = ?", pollID).Order("created_at ASC").Find(&votes).Error
	return votes, err
}

func (r *LivePollRepository) VotersByPolls(ctx context.Context, pollIDs []uuid.UUID) (map[uuid.UUID][]model.LivePollVote, error) {
	out := map[uuid.UUID][]model.LivePollVote{}
	if len(pollIDs) == 0 {
		return out, nil
	}
	var votes []model.LivePollVote
	if err := r.db.WithContext(ctx).Preload("User").Where("poll_id IN ?", pollIDs).Order("created_at ASC").Find(&votes).Error; err != nil {
		return nil, err
	}
	for _, v := range votes {
		out[v.PollID] = append(out[v.PollID], v)
	}
	return out, nil
}

func (r *LivePollRepository) EligibleStudentCount(ctx context.Context, sessionID uuid.UUID) (int, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.Participant{}).
		Where("session_id = ? AND role = ? AND is_kicked IS NOT TRUE", sessionID, model.ParticipantRoleStudent).
		Distinct("user_id").Count(&n).Error
	return int(n), err
}

func (r *LivePollRepository) ManagerUserIDs(ctx context.Context, sessionID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := r.db.WithContext(ctx).Model(&model.Participant{}).
		Where("session_id = ? AND role = ? AND is_active = ? AND is_kicked = ?", sessionID, model.ParticipantRoleTeacher, true, false).
		Pluck("user_id", &ids).Error
	return ids, err
}

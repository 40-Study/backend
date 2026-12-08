package service

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// livePollSessionAccess: quyền thành viên/quản trị phiên, dùng chung nguồn với chat (LivestreamService).
type livePollSessionAccess interface {
	EnsureSessionMember(ctx context.Context, sessionID, userID uuid.UUID) error
	EnsureSessionManage(ctx context.Context, sessionID, userID uuid.UUID) error
}

// livePollSender: phát gói vào phòng LiveKit (LivekitService).
type livePollSender interface {
	SendData(ctx context.Context, roomName string, req dto.SendDataDTO) error
}

// LivePollService: câu hỏi nhanh / kiểm tra mức hiểu bài trong buổi live. DB là nguồn sự thật; LiveKit chỉ để cập nhật
// tức thời. Chỉ người quản trị phiên (host, giáo viên lớp, instructor khoá, người dạy thay) tạo/đóng/công bố; chỉ học
// viên của phiên (chưa bị kick) bình chọn.
type LivePollService struct {
	repo        repository.LivePollRepositoryInterface
	sessions    livePollSessionAccess
	sessionRepo repository.LivestreamRepositoryInterface
	sender      livePollSender
	throttle    *livePollThrottle
}

func NewLivePollService(repo repository.LivePollRepositoryInterface, sessions livePollSessionAccess,
	sessionRepo repository.LivestreamRepositoryInterface, sender livePollSender) *LivePollService {
	return &LivePollService{repo: repo, sessions: sessions, sessionRepo: sessionRepo, sender: sender, throttle: newLivePollThrottle(livePollUpdateInterval)}
}

// loadForSession lấy câu hỏi và khẳng định nó thuộc phiên trên URL (tránh dùng id phiên này mở câu hỏi của phiên khác).
func (s *LivePollService) loadForSession(ctx context.Context, sessionID, pollID uuid.UUID) (*model.LivePoll, error) {
	poll, err := s.repo.GetByID(ctx, pollID)
	if err != nil {
		return nil, err
	}
	if poll == nil || poll.LivestreamSessionID != sessionID {
		return nil, errLivePollNotFound
	}
	return poll, nil
}

// loadManaged: người gọi phải quản trị được phiên; trả về câu hỏi cần thao tác.
func (s *LivePollService) loadManaged(ctx context.Context, userID, sessionID, pollID uuid.UUID) (*model.LivePoll, error) {
	if err := s.sessions.EnsureSessionManage(ctx, sessionID, userID); err != nil {
		return nil, err
	}
	return s.loadForSession(ctx, sessionID, pollID)
}

func (s *LivePollService) Create(ctx context.Context, userID, sessionID uuid.UUID, req dto.CreateLivePollDTO) (*dto.LivePollDTO, error) {
	if err := s.sessions.EnsureSessionManage(ctx, sessionID, userID); err != nil {
		return nil, err
	}
	question, options, kind, err := validLivePollInput(req)
	if err != nil {
		return nil, err
	}
	session, err := s.sessionRepo.GetByID(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if session == nil {
		return nil, ErrSessionNotFound
	}
	if session.Status != model.LivestreamStatusLive {
		return nil, errLivePollSessionNotLive
	}
	poll := &model.LivePoll{LivestreamSessionID: sessionID, CreatedBy: userID, Question: question, Options: options,
		Kind: kind, Status: model.LivePollStatusOpen, CorrectOption: req.CorrectOption}
	if err := s.repo.CreateWithinLimit(ctx, poll, maxLivePollsPerSession); errors.Is(err, repository.ErrLivePollLimit) {
		return nil, errLivePollLimit
	} else if err != nil {
		return nil, err
	}
	s.publish(poll.ID, LivePollEventOpened)
	res, err := s.resultsFor(ctx, *poll)
	if err != nil {
		return nil, err
	}
	view := livePollView(*poll, res)
	return &view, nil
}

// Close đóng câu hỏi (gọi lại khi đã đóng vẫn thành công). Đóng cũng cho học viên thấy kết quả.
func (s *LivePollService) Close(ctx context.Context, userID, sessionID, pollID uuid.UUID) (*dto.LivePollDTO, error) {
	poll, err := s.loadManaged(ctx, userID, sessionID, pollID)
	if err != nil {
		return nil, err
	}
	changed, err := s.repo.Close(ctx, pollID, time.Now())
	if err != nil {
		return nil, err
	}
	s.throttle.forget(pollID)
	if changed {
		s.publish(pollID, LivePollEventClosed)
	}
	return s.managerView(ctx, poll.ID)
}

// CloseAllForSession đóng mọi câu còn mở khi phiên kết thúc: chốt số liệu, báo cả phòng và dọn trạng thái gộp gói.
// Lỗi chỉ ghi log (kết thúc phiên không được vướng vì câu hỏi); câu nào sót vẫn được đóng khi gọi lại.
func (s *LivePollService) CloseAllForSession(ctx context.Context, sessionID uuid.UUID) {
	ids, err := s.repo.CloseOpenBySession(ctx, sessionID, time.Now())
	if err != nil {
		log.Printf("[LIVE-POLL] đóng câu hỏi của phiên %s khi kết thúc thất bại: %v", sessionID, err)
		return
	}
	for _, id := range ids {
		s.throttle.forget(id)
		s.publish(id, LivePollEventClosed)
	}
}

// Reveal công bố kết quả cho học viên khi câu hỏi còn mở.
func (s *LivePollService) Reveal(ctx context.Context, userID, sessionID, pollID uuid.UUID) (*dto.LivePollDTO, error) {
	poll, err := s.loadManaged(ctx, userID, sessionID, pollID)
	if err != nil {
		return nil, err
	}
	if !poll.Revealed {
		if err := s.repo.Reveal(ctx, pollID); err != nil {
			return nil, err
		}
		s.publish(pollID, LivePollEventUpdated)
	}
	return s.managerView(ctx, pollID)
}

// SetCorrect đánh dấu (hoặc bỏ đánh dấu khi nil) đáp án đúng; được phép cả sau khi đã đóng.
func (s *LivePollService) SetCorrect(ctx context.Context, userID, sessionID, pollID uuid.UUID, option *int) (*dto.LivePollDTO, error) {
	poll, err := s.loadManaged(ctx, userID, sessionID, pollID)
	if err != nil {
		return nil, err
	}
	if poll.Kind != model.LivePollKindChoice {
		return nil, errLivePollCorrectNotChoice
	}
	if option != nil && !livePollOptionInRange(*option, len(poll.Options)) {
		return nil, errLivePollInvalidOption
	}
	if err := s.repo.SetCorrectOption(ctx, pollID, option); err != nil {
		return nil, err
	}
	s.publish(pollID, LivePollEventUpdated)
	return s.managerView(ctx, pollID)
}

// managerView: câu hỏi với số liệu đầy đủ (không có danh sách người bầu).
func (s *LivePollService) managerView(ctx context.Context, pollID uuid.UUID) (*dto.LivePollDTO, error) {
	poll, err := s.repo.GetByID(ctx, pollID)
	if err != nil {
		return nil, err
	}
	if poll == nil {
		return nil, errLivePollNotFound
	}
	res, err := s.resultsFor(ctx, *poll)
	if err != nil {
		return nil, err
	}
	view := livePollView(*poll, res)
	return &view, nil
}

// Vote ghi hoặc đổi phiếu của học viên khi câu hỏi còn mở và buổi còn live.
func (s *LivePollService) Vote(ctx context.Context, userID, sessionID, pollID uuid.UUID, req dto.VoteLivePollDTO) (*dto.LivePollDTO, error) {
	if err := s.sessions.EnsureSessionMember(ctx, sessionID, userID); err != nil {
		return nil, err
	}
	// Người dạy (kể cả host) không bình chọn: phiếu của họ làm lệch số học viên.
	if s.sessions.EnsureSessionManage(ctx, sessionID, userID) == nil {
		return nil, errLivePollManagerCantVote
	}
	poll, err := s.loadForSession(ctx, sessionID, pollID)
	if err != nil {
		return nil, err
	}
	if req.OptionIndex == nil || !livePollOptionInRange(*req.OptionIndex, len(poll.Options)) {
		return nil, errLivePollInvalidOption
	}
	if poll.Status != model.LivePollStatusOpen {
		return nil, errLivePollClosed
	}
	session, err := s.sessionRepo.GetByID(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if session == nil || session.Status != model.LivestreamStatusLive {
		return nil, errLivePollSessionNotLive
	}
	applied, err := s.repo.UpsertVote(ctx, pollID, userID, *req.OptionIndex)
	if err != nil {
		return nil, err
	}
	if !applied {
		return nil, errLivePollClosed
	}
	s.publishUpdate(poll)
	return s.viewerPoll(ctx, userID, pollID)
}

// viewerPoll: câu hỏi theo góc nhìn học viên (kèm lựa chọn của chính họ; số liệu chỉ khi đã công bố/đóng).
func (s *LivePollService) viewerPoll(ctx context.Context, userID, pollID uuid.UUID) (*dto.LivePollDTO, error) {
	poll, err := s.repo.GetByID(ctx, pollID)
	if err != nil {
		return nil, err
	}
	if poll == nil {
		return nil, errLivePollNotFound
	}
	var res *dto.LivePollResultsDTO
	if poll.ResultsVisible() {
		if res, err = s.resultsFor(ctx, *poll); err != nil {
			return nil, err
		}
	}
	view := livePollView(*poll, res)
	mine, err := s.repo.VotesOfUser(ctx, []uuid.UUID{pollID}, userID)
	if err != nil {
		return nil, err
	}
	if idx, ok := mine[pollID]; ok {
		view.MyOption = &idx
	}
	return &view, nil
}

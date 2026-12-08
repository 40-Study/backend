package service

import (
	"context"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// List trả các câu hỏi của phiên cho thành viên phiên (học viên vào muộn lấy câu đang mở ở đây). Người quản trị luôn có
// số liệu; học viên chỉ có khi câu hỏi đã công bố/đóng, kèm lựa chọn của chính họ.
func (s *LivePollService) List(ctx context.Context, userID, sessionID uuid.UUID) ([]dto.LivePollDTO, error) {
	if err := s.sessions.EnsureSessionMember(ctx, sessionID, userID); err != nil {
		return nil, err
	}
	manager := s.sessions.EnsureSessionManage(ctx, sessionID, userID) == nil
	polls, err := s.repo.ListBySession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	out := make([]dto.LivePollDTO, 0, len(polls))
	if len(polls) == 0 {
		return out, nil
	}
	ids := make([]uuid.UUID, len(polls))
	for i, p := range polls {
		ids[i] = p.ID
	}
	counts, err := s.repo.CountsByPoll(ctx, ids)
	if err != nil {
		return nil, err
	}
	eligible, err := s.repo.EligibleStudentCount(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	mine, err := s.repo.VotesOfUser(ctx, ids, userID)
	if err != nil {
		return nil, err
	}
	for _, p := range polls {
		var res *dto.LivePollResultsDTO
		if manager || p.ResultsVisible() {
			res = livePollResults(p, counts[p.ID], eligible)
		}
		view := livePollView(p, res)
		if idx, ok := mine[p.ID]; ok {
			view.MyOption = &idx
		}
		out = append(out, view)
	}
	return out, nil
}

// Results: kết quả một câu hỏi. Người quản trị nhận thêm ai chọn gì; học viên chỉ nhận số liệu gộp và chỉ khi đã công bố/đóng.
func (s *LivePollService) Results(ctx context.Context, userID, sessionID, pollID uuid.UUID) (*dto.LivePollDTO, error) {
	if err := s.sessions.EnsureSessionMember(ctx, sessionID, userID); err != nil {
		return nil, err
	}
	poll, err := s.loadForSession(ctx, sessionID, pollID)
	if err != nil {
		return nil, err
	}
	if s.sessions.EnsureSessionManage(ctx, sessionID, userID) != nil {
		if !poll.ResultsVisible() {
			return nil, errLivePollResultsHidden
		}
		return s.viewerPoll(ctx, userID, pollID)
	}
	view, err := s.managerView(ctx, pollID)
	if err != nil {
		return nil, err
	}
	votes, err := s.repo.Voters(ctx, pollID)
	if err != nil {
		return nil, err
	}
	view.Results.Voters = livePollVoters(votes)
	return view, nil
}

func livePollVoters(votes []model.LivePollVote) []dto.LivePollVoterDTO {
	out := make([]dto.LivePollVoterDTO, 0, len(votes))
	for _, v := range votes {
		out = append(out, dto.LivePollVoterDTO{UserID: v.UserID, UserName: userDisplayName(v.User), OptionIndex: v.OptionIndex})
	}
	return out
}

// ManagerOverview: mọi câu hỏi của phiên kèm số liệu đầy đủ và ai chọn gì, chỉ cho người quản trị phiên (cùng góc nhìn
// REST Results của người quản trị). Dùng cho tool MCP của giảng viên.
func (s *LivePollService) ManagerOverview(ctx context.Context, userID, sessionID uuid.UUID) ([]dto.LivePollDTO, error) {
	if err := s.sessions.EnsureSessionManage(ctx, sessionID, userID); err != nil {
		return nil, err
	}
	return s.ManagerOverviewAuthorized(ctx, sessionID)
}

// ManagerOverviewAuthorized: như ManagerOverview nhưng KHÔNG kiểm quyền; chỉ gọi khi người gọi đã qua EnsureSessionManage
// của đúng phiên này (tránh kiểm quyền hai lần trong một lời gọi).
func (s *LivePollService) ManagerOverviewAuthorized(ctx context.Context, sessionID uuid.UUID) ([]dto.LivePollDTO, error) {
	polls, err := s.repo.ListBySession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	out := make([]dto.LivePollDTO, 0, len(polls))
	if len(polls) == 0 {
		return out, nil
	}
	ids := make([]uuid.UUID, len(polls))
	for i, p := range polls {
		ids[i] = p.ID
	}
	counts, err := s.repo.CountsByPoll(ctx, ids)
	if err != nil {
		return nil, err
	}
	eligible, err := s.repo.EligibleStudentCount(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	voters, err := s.repo.VotersByPolls(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, p := range polls {
		view := livePollView(p, livePollResults(p, counts[p.ID], eligible))
		view.Results.Voters = livePollVoters(voters[p.ID])
		out = append(out, view)
	}
	return out, nil
}

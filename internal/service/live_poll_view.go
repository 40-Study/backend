package service

import (
	"context"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// livePollResults gộp số phiếu theo từng lựa chọn. counts luôn đủ len(options) phần tử. roomStudents là số học viên đã
// vào phòng tính đến bây giờ; câu đã đóng dùng số chốt lúc đóng. Số người đã trả lời không bao giờ vượt eligible.
func livePollResults(poll model.LivePoll, counts map[int]int, roomStudents int) *dto.LivePollResultsDTO {
	res := &dto.LivePollResultsDTO{Counts: make([]int, len(poll.Options)), CorrectOption: poll.CorrectOption}
	for idx, n := range counts {
		if livePollOptionInRange(idx, len(res.Counts)) {
			res.Counts[idx] = n
			res.VoterCount += n
		}
	}
	res.EligibleCount = roomStudents
	if poll.EligibleCount != nil {
		res.EligibleCount = *poll.EligibleCount
	}
	if res.EligibleCount < res.VoterCount {
		res.EligibleCount = res.VoterCount // người bầu rồi bị kick sau đó vẫn tính, tỷ lệ không vượt 100%
	}
	return res
}

// livePollView dựng DTO của một câu hỏi. results nil = người xem chưa được xem số liệu.
func livePollView(poll model.LivePoll, results *dto.LivePollResultsDTO) dto.LivePollDTO {
	return dto.LivePollDTO{
		ID: poll.ID, SessionID: poll.LivestreamSessionID, Question: poll.Question, Options: poll.Options,
		Kind: poll.Kind, Status: poll.Status, Revealed: poll.Revealed, ResultsVisible: poll.ResultsVisible(),
		CreatedAt: poll.CreatedAt, ClosedAt: poll.ClosedAt, Results: results,
	}
}

// resultsFor đọc số phiếu mới nhất của một câu hỏi.
func (s *LivePollService) resultsFor(ctx context.Context, poll model.LivePoll) (*dto.LivePollResultsDTO, error) {
	counts, err := s.repo.CountsByPoll(ctx, []uuid.UUID{poll.ID})
	if err != nil {
		return nil, err
	}
	roomStudents := 0
	if poll.EligibleCount == nil {
		if roomStudents, err = s.repo.EligibleStudentCount(ctx, poll.LivestreamSessionID); err != nil {
			return nil, err
		}
	}
	return livePollResults(poll, counts[poll.ID], roomStudents), nil
}

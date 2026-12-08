package service

// Phần "phòng" của ngữ cảnh buổi live: người trong phòng, câu hỏi nhanh (kèm ai chọn gì) và mức tập trung từng học viên.

import (
	"context"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func liveRoomName(name string) string {
	return liveChatClip(liveChatSanitizeText(name), liveRoomNameRunes)
}

func rfc3339Ptr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	v := t.UTC().Format(time.RFC3339)
	return &v
}

// Overview gom người trong phòng, câu hỏi nhanh và mức tập trung của một buổi. Quyền được kiểm một lần cho cả ba phần.
func (s *LiveRoomContextService) Overview(ctx context.Context, actor, sessionID uuid.UUID) (*dto.LiveRoomOverviewDTO, error) {
	session, err := s.authorize(ctx, actor, sessionID)
	if err != nil {
		return nil, err
	}
	out := &dto.LiveRoomOverviewDTO{SessionID: sessionID.String(), Title: liveChatClip(liveChatSanitizeText(session.Title), 200), Status: string(session.Status),
		StartedAt: rfc3339Ptr(session.StartedAt), EndedAt: rfc3339Ptr(session.EndedAt)}
	if out.Participants, err = s.roster(ctx, sessionID); err != nil {
		return nil, err
	}
	if out.Polls, err = s.pollViews(ctx, actor, sessionID); err != nil {
		return nil, err
	}
	if out.Attention, err = s.attentionView(ctx, sessionID); err != nil {
		return nil, err
	}
	return out, nil
}

func participantStatus(p model.Participant) string {
	switch {
	case p.IsKicked:
		return dto.LiveParticipantKicked
	case p.IsActive:
		return dto.LiveParticipantInRoom
	default:
		return dto.LiveParticipantLeft
	}
}

func (s *LiveRoomContextService) roster(ctx context.Context, sessionID uuid.UUID) (dto.LiveRoomParticipantsDTO, error) {
	rows, total, err := s.participants.GetBySession(ctx, sessionID, 1, liveRoomMaxParticipants)
	if err != nil {
		return dto.LiveRoomParticipantsDTO{}, err
	}
	out := dto.LiveRoomParticipantsDTO{Total: int(total), Truncated: int(total) > len(rows), Items: make([]dto.LiveRoomParticipantDTO, 0, len(rows))}
	for _, p := range rows {
		status := participantStatus(p)
		switch status {
		case dto.LiveParticipantKicked:
			out.Kicked++
		case dto.LiveParticipantInRoom:
			out.InRoom++
		default:
			out.Left++
		}
		out.Items = append(out.Items, dto.LiveRoomParticipantDTO{UserName: liveRoomName(userDisplayName(p.User)), Role: string(p.Role), Status: status,
			JoinedAt: p.JoinedAt.UTC().Format(time.RFC3339), LeftAt: rfc3339Ptr(p.LeftAt), KickedAt: rfc3339Ptr(p.KickedAt)})
	}
	return out, nil
}

func (s *LiveRoomContextService) pollViews(ctx context.Context, actor, sessionID uuid.UUID) ([]dto.LiveRoomPollDTO, error) {
	polls, err := s.polls.ManagerOverview(ctx, actor, sessionID)
	if err != nil {
		return nil, err
	}
	out := make([]dto.LiveRoomPollDTO, 0, len(polls))
	for _, p := range polls {
		view := dto.LiveRoomPollDTO{Question: liveChatSanitizeText(p.Question), Kind: p.Kind, Status: p.Status, Revealed: p.Revealed,
			Options: make([]string, 0, len(p.Options)), CreatedAt: p.CreatedAt.UTC().Format(time.RFC3339), ClosedAt: rfc3339Ptr(p.ClosedAt),
			Counts: []int{}, Voters: []dto.LiveRoomPollVoterDTO{}}
		for _, o := range p.Options {
			view.Options = append(view.Options, liveChatSanitizeText(o))
		}
		if r := p.Results; r != nil {
			view.Counts, view.VoterCount, view.EligibleCount, view.CorrectOption = r.Counts, r.VoterCount, r.EligibleCount, r.CorrectOption
			for _, v := range r.Voters {
				view.Voters = append(view.Voters, dto.LiveRoomPollVoterDTO{UserName: liveRoomName(v.UserName), OptionIndex: v.OptionIndex})
			}
		}
		out = append(out, view)
	}
	return out, nil
}

func (s *LiveRoomContextService) attentionView(ctx context.Context, sessionID uuid.UUID) (dto.LiveRoomAttentionDTO, error) {
	rows, err := s.attention.StudentAggregates(ctx, sessionID, liveRoomMaxAttention)
	if err != nil {
		return dto.LiveRoomAttentionDTO{}, err
	}
	out := dto.LiveRoomAttentionDTO{BinSeconds: int(attentionBinSeconds), Students: make([]dto.LiveRoomAttentionStudentDTO, 0, len(rows))}
	for _, r := range rows {
		out.Students = append(out.Students, dto.LiveRoomAttentionStudentDTO{UserName: liveRoomName(r.UserName), Bins: r.Bins, AvgFocusScore: round1(r.AvgFocusScore),
			DriftingBins: r.DriftingBins, DistractedBins: r.DistractedBins, CameraOnBins: r.CameraOnBins})
	}
	return out, nil
}

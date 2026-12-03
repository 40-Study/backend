package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// Luồng thí sinh (contract §3.4, §4). Đáp án KHÔNG bao giờ đi ra ở đây, trừ MyResult khi phase
// ENDED/FINALIZED (engine.GetContestAttemptReview).

func isOpenPhase(phase string) bool {
	return phase == model.ContestPhaseUpcoming || phase == model.ContestPhaseActive
}

func isClosedPhase(phase string) bool {
	return phase == model.ContestPhaseEnded || phase == model.ContestPhaseFinalized
}

// loadPublished — người ngoài chỉ thấy cuộc thi PUBLISHED; chủ/admin thấy mọi trạng thái.
func (s *ContestService) loadPublished(c *model.Contest, err error, actor *ContestActor) (*model.Contest, error) {
	if err != nil {
		return nil, err
	}
	if c == nil || (c.Status != model.ContestStatusPublished && !actor.canManage(c)) {
		return nil, ErrContestNotFound
	}
	return c, nil
}

func (s *ContestService) hasEnrollment(ctx context.Context, c *model.Contest, userID uuid.UUID) (bool, error) {
	if c.CourseID == nil {
		return true, nil
	}
	e, err := s.enrollments.GetByUserAndCourse(ctx, userID, *c.CourseID)
	return e != nil, err
}

// joinBlock trả "" khi được đăng ký; thứ tự kiểm giống Join (contract §3.4).
func (s *ContestService) joinBlock(ctx context.Context, c *model.Contest, actor *ContestActor, now time.Time) (string, error) {
	switch {
	case !actor.isStudent():
		return model.ContestJoinBlockRoleNotAllowed, nil
	case actor.isOwnerOf(c):
		return model.ContestJoinBlockOwner, nil
	case c.Status != model.ContestStatusPublished || !isOpenPhase(c.Phase(now)):
		return model.ContestJoinBlockClosed, nil
	}
	ok, err := s.hasEnrollment(ctx, c, actor.UserID)
	if err != nil {
		return "", err
	}
	if !ok {
		return model.ContestJoinBlockCourseRequired, nil
	}
	if c.MaxParticipants > 0 && c.ParticipantCount >= c.MaxParticipants {
		return model.ContestJoinBlockFull, nil
	}
	return "", nil
}

func (s *ContestService) myParticipation(ctx context.Context, c *model.Contest, userID uuid.UUID, now time.Time) (*dto.MyParticipationDTO, *repository.ParticipationRow, error) {
	parts, err := s.repo.ParticipationsOfUser(ctx, userID, []uuid.UUID{c.ID})
	if err != nil {
		return nil, nil, err
	}
	p, ok := parts[c.ID]
	if !ok {
		return nil, nil, nil
	}
	awards, err := s.repo.AwardsOfUser(ctx, userID, []uuid.UUID{c.ID})
	if err != nil {
		return nil, nil, err
	}
	var aw *repository.AwardRow
	if a, ok := awards[c.ID]; ok {
		aw = &a
	}
	return toParticipation(c, p, aw, now), &p, nil
}

// getBySlugOrID: khoá dạng UUID tra theo id trước (deep link/thông báo chỉ mang contest_id), không thấy thì tra như slug —
// slug do hệ thống sinh từ tiêu đề nên một slug trùng hình dạng UUID vẫn tìm được.
func (s *ContestService) getBySlugOrID(ctx context.Context, key string) (*model.Contest, error) {
	if id, err := uuid.Parse(key); err == nil {
		c, err := s.repo.GetByID(ctx, id)
		if err != nil || c != nil {
			return c, err
		}
	}
	return s.repo.GetBySlug(ctx, key)
}

// Detail — #7. GET /contests/:slug nhận cả slug lẫn id; cùng luật hiển thị (loadPublished) cho cả hai cách tra.
func (s *ContestService) Detail(ctx context.Context, slug string, actor *ContestActor) (*dto.ContestDetailDTO, error) {
	c, err := s.getBySlugOrID(ctx, slug)
	if c, err = s.loadPublished(c, err, actor); err != nil {
		return nil, err
	}
	now := s.now()
	stats, err := s.statsFor(ctx, *c)
	if err != nil {
		return nil, err
	}
	out := &dto.ContestDetailDTO{ContestSummaryDTO: toSummary(c, stats, now), ServerTime: now,
		CertificateMinPercentage: c.CertificateMinPercentage}
	reason := model.ContestJoinBlockClosed
	if actor == nil {
		if isOpenPhase(c.Phase(now)) {
			reason = model.ContestJoinBlockLoginRequired
		}
	} else {
		mp, _, err := s.myParticipation(ctx, c, actor.UserID, now)
		if err != nil {
			return nil, err
		}
		out.Viewer.MyParticipation = mp
		if mp != nil {
			reason = model.ContestJoinBlockAlreadyJoined
		} else if reason, err = s.joinBlock(ctx, c, actor, now); err != nil {
			return nil, err
		}
	}
	out.Viewer.CanJoin = reason == ""
	if reason != "" {
		out.Viewer.JoinBlockReason = &reason
	}
	return out, nil
}

// Join — #12.
func (s *ContestService) Join(ctx context.Context, id uuid.UUID, actor *ContestActor) (*dto.MyParticipationDTO, error) {
	c, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if c == nil || c.Status != model.ContestStatusPublished {
		return nil, ErrContestNotFound
	}
	now := s.now()
	switch reason, err := s.joinBlock(ctx, c, actor, now); {
	case err != nil:
		return nil, err
	case reason == model.ContestJoinBlockRoleNotAllowed:
		return nil, ErrContestRoleNotAllowed
	case reason == model.ContestJoinBlockOwner:
		return nil, ErrContestOwnerCannotJoin
	case reason == model.ContestJoinBlockClosed:
		return nil, ErrContestClosed
	case reason == model.ContestJoinBlockCourseRequired:
		return nil, ErrContestCourseRequired
	}
	// FULL không chặn ở đây: bộ đếm nguyên tử trong transaction mới là nguồn sự thật (race).
	err = s.repo.Transaction(ctx, func(tx *gorm.DB) error {
		n, err := s.repo.InsertParticipantTx(tx, id, actor.UserID)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrContestAlreadyJoined
		}
		if n, err = s.repo.IncrementParticipantCountTx(tx, id, now); err != nil {
			return err
		}
		if n == 0 {
			return ErrContestFull
		}
		return nil
	})
	if errors.Is(err, ErrContestFull) {
		// 0 dòng cũng xảy ra khi cuộc thi bị huỷ/hết giờ ngay trước UPDATE: báo đúng lý do.
		if cur, gerr := s.repo.GetByID(ctx, id); gerr == nil && cur != nil &&
			(cur.Status != model.ContestStatusPublished || !now.Before(cur.EndTime)) {
			return nil, ErrContestClosed
		}
	}
	if err != nil {
		return nil, err
	}
	mp, _, err := s.myParticipation(ctx, c, actor.UserID, now)
	return mp, err
}

// Start — #13, idempotent (contract §4.1).
func (s *ContestService) Start(ctx context.Context, id uuid.UUID, actor *ContestActor) (*dto.ContestStartResponseDTO, error) {
	c, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if c == nil || c.Status != model.ContestStatusPublished || c.QuizID == nil {
		return nil, ErrContestNotFound
	}
	if !actor.isStudent() {
		return nil, ErrContestRoleNotAllowed
	}
	now := s.now()
	var attemptID uuid.UUID
	var startedAt time.Time
	var draft []byte
	err = s.repo.Transaction(ctx, func(tx *gorm.DB) error {
		p, err := s.repo.LockParticipantTx(tx, id, actor.UserID)
		if err != nil {
			return err
		}
		if p == nil {
			return ErrContestNotJoined
		}
		if p.AttemptID != nil {
			a, err := s.repo.GetAttemptTx(tx, *p.AttemptID)
			if err != nil || a == nil {
				return fmt.Errorf("contest start: load attempt %v: %w", p.AttemptID, err)
			}
			switch attemptStatus(c, &a.ID, &a.StartedAt, a.CompletedAt, now) {
			case model.ContestAttemptSubmitted:
				return ErrContestAlreadySubmitted
			case model.ContestAttemptExpired:
				return ErrContestDeadlinePassed
			}
			attemptID, startedAt = a.ID, a.StartedAt // reload trang: trả lại ĐÚNG attempt cũ
			draft = p.DraftAnswers
			return nil
		}
		if c.Phase(now) != model.ContestPhaseActive {
			return ErrContestNotActive
		}
		newID, err := s.engine.CreateContestAttemptTx(ctx, tx, *c.QuizID, actor.UserID, now)
		if err != nil {
			return err
		}
		n, err := s.repo.SetParticipantAttemptTx(tx, p.ID, newID)
		if err != nil {
			return err
		}
		if n != 1 { // không thể xảy ra khi đang giữ FOR UPDATE — báo lỗi thay vì tạo attempt mồ côi
			return fmt.Errorf("contest start: participant %s already has an attempt", p.ID)
		}
		attemptID, startedAt = newID, now
		return nil
	})
	if err != nil {
		return nil, err
	}
	questions, err := s.engine.GetContestAttemptQuestions(ctx, *c.QuizID, attemptID)
	if err != nil {
		return nil, err
	}
	return &dto.ContestStartResponseDTO{AttemptID: attemptID, DeadlineAt: contestDeadline(c, startedAt),
		ServerTime: now, DurationMinutes: derefInt(c.DurationMinutes), Questions: questions, SavedAnswers: decodeContestDraft(draft)}, nil
}

// decodeContestDraft: nháp đã lưu, [] khi chưa có hoặc hỏng (nháp chỉ để khôi phục giao diện, không chặn việc làm bài).
func decodeContestDraft(raw []byte) []dto.SubmitAnswerDTO {
	out := []dto.SubmitAnswerDTO{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &out); err != nil || out == nil {
			return []dto.SubmitAnswerDTO{}
		}
	}
	return out
}

// Giới hạn kích thước nháp: đủ cho bài thi thật, chặn client ghi khối dữ liệu tuỳ ý vào DB.
const (
	contestDraftMaxAnswers   = 500
	contestDraftMaxSelected  = 50
	contestDraftMaxTextRunes = 10000
	contestDraftMaxBytes     = 512 << 10 // tổng JSON nháp lưu vào DB
)

// ErrContestDraftTooLarge: nháp vượt giới hạn trên.
var ErrContestDraftTooLarge = cerr(413, "CONTEST_DRAFT_TOO_LARGE", "Bản nháp bài làm quá lớn")

// SaveDraft — PUT /contests/:id/draft: lưu đáp án đang làm của bài thi QUIZ (ghi đè cả bộ) để mở lại bài sau khi đóng app
// hoặc đổi thiết bị vẫn còn (Discord bug-report: bài thi cuộc thi không khôi phục được đáp án). Cùng điều kiện với Submit:
// đúng attempt của mình, chưa nộp, chưa hết giờ. Nháp không được chấm; chỉ POST /submit chấm bài.
func (s *ContestService) SaveDraft(ctx context.Context, id uuid.UUID, actor *ContestActor, req *dto.ContestSubmitRequest) (*dto.ContestDraftResponseDTO, error) {
	if len(req.Answers) > contestDraftMaxAnswers {
		return nil, ErrContestDraftTooLarge
	}
	for _, a := range req.Answers {
		if len(a.SelectedAnswerIDs) > contestDraftMaxSelected || utf8.RuneCountInString(a.TextAnswer) > contestDraftMaxTextRunes {
			return nil, ErrContestDraftTooLarge
		}
	}
	c, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if c == nil || c.Status != model.ContestStatusPublished || c.QuizID == nil {
		return nil, ErrContestNotFound
	}
	if !actor.isStudent() {
		return nil, ErrContestRoleNotAllowed
	}
	p, err := s.repo.GetParticipant(ctx, id, actor.UserID)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, ErrContestNotJoined
	}
	if p.AttemptID == nil || *p.AttemptID != req.AttemptID {
		return nil, ErrContestAttemptMismatch
	}
	a, err := s.repo.GetAttemptTx(s.repo.DB(ctx), req.AttemptID)
	if err != nil || a == nil {
		return nil, fmt.Errorf("contest draft: load attempt: %w", err)
	}
	now := s.now()
	switch attemptStatus(c, &a.ID, &a.StartedAt, a.CompletedAt, now) {
	case model.ContestAttemptSubmitted:
		return nil, ErrContestAlreadySubmitted
	case model.ContestAttemptExpired:
		return nil, ErrContestDeadlinePassed
	}
	answers := req.Answers
	if answers == nil {
		answers = []dto.SubmitAnswerDTO{}
	}
	raw, err := json.Marshal(answers)
	if err != nil {
		return nil, err
	}
	if len(raw) > contestDraftMaxBytes {
		return nil, ErrContestDraftTooLarge
	}
	n, err := s.repo.SaveDraftAnswers(ctx, p.ID, a.ID, raw, now)
	if err != nil {
		return nil, err
	}
	if n != 1 { // attempt đã khớp ở trên: 0 dòng nghĩa là vừa nộp xong giữa chừng
		return nil, ErrContestAlreadySubmitted
	}
	return &dto.ContestDraftResponseDTO{AttemptID: a.ID, SavedAt: now, AnswerCount: len(answers)}, nil
}

func derefInt(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

// Submit — #14 (contract §4.2). Chấm ở server qua engine; response chỉ có điểm tổng.
func (s *ContestService) Submit(ctx context.Context, id uuid.UUID, actor *ContestActor, req *dto.ContestSubmitRequest) (*dto.ContestSubmitResponseDTO, error) {
	c, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if c == nil || c.Status != model.ContestStatusPublished || c.QuizID == nil {
		return nil, ErrContestNotFound
	}
	if !actor.isStudent() {
		return nil, ErrContestRoleNotAllowed
	}
	p, err := s.repo.GetParticipant(ctx, id, actor.UserID)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, ErrContestNotJoined
	}
	if p.AttemptID == nil || *p.AttemptID != req.AttemptID {
		return nil, ErrContestAttemptMismatch
	}
	a, err := s.repo.GetAttemptTx(s.repo.DB(ctx), req.AttemptID)
	if err != nil || a == nil {
		return nil, fmt.Errorf("contest submit: load attempt: %w", err)
	}
	switch attemptStatus(c, &a.ID, &a.StartedAt, a.CompletedAt, s.now()) {
	case model.ContestAttemptSubmitted:
		return nil, ErrContestAlreadySubmitted
	case model.ContestAttemptExpired:
		return nil, ErrContestDeadlinePassed
	}
	res, err := s.engine.SubmitContestAttempt(ctx, *c.QuizID, actor.UserID, a.ID, req.Answers, derefInt(c.DurationMinutes)*60)
	if errors.Is(err, ErrQuizAttemptAlreadySubmitted) {
		return nil, ErrContestAlreadySubmitted
	}
	if err != nil {
		return nil, err
	}
	// Bài đã chấm: nháp hết tác dụng. Lỗi chỉ log, bài đã nộp xong.
	if err := s.repo.ClearDraftAnswers(ctx, p.ID); err != nil {
		log.Printf("[contest] không xoá được nháp đáp án của thí sinh %s: %v", p.ID, err)
	}
	return &dto.ContestSubmitResponseDTO{AttemptID: a.ID, Score: res.Score, TotalPoints: res.TotalPoints,
		Percentage: res.Percentage, TimeSpentSeconds: res.TimeSpentSecs, SubmittedAt: res.CompletedAt}, nil
}

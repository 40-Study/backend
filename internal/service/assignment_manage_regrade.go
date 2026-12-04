package service

// assignment_manage_regrade.go: chấm lại khi giảng viên đổi test case.
//
// Trước đây thêm/xoá/import test case KHÔNG chấm lại gì: bài đã chấm giữ verdict theo bộ test cũ. Máy chấm của bài tập lớp
// chạy trong tiến trình (SubmissionService.gradeAndAward, không qua hàng đợi), nên chấm lại dùng cùng đường đó:
//   1. Đánh dấu (submissions.regrade_requested_at) bài nộp MỚI NHẤT của từng người nộp, chỉ bài code đã có kết quả, theo lô
//      cho tới hết (không giới hạn tổng). Verdict cũ giữ nguyên tới khi có kết quả mới (không có cửa sổ "pending").
//   2. Một runner cho mỗi bài (khoá Redis qua SweepLocker khi nhiều instance, khoá trong tiến trình khi không có Redis), tối
//      đa regradeMaxRunners runner mỗi tiến trình, chấm TUẦN TỰ (nghỉ regradeDefaultPause giữa hai lần) từng bài đã đánh dấu
//      theo bộ test hiện tại; chỉ xoá dấu khi chấm lại THÀNH CÔNG. Đổi test tiếp trong lúc đang chấm chỉ đánh
//      dấu lại; runner lặp tới khi hết dấu (tối đa regradeMaxRounds lượt).
//   3. Máy chấm không trả lời (ErrJudgeUnavailable): dừng, giữ dấu (verdict cũ giữ nguyên). Job quét RunRegradeSweep (5 phút)
//      chạy lại các bài còn dấu, kể cả khi tiến trình chết giữa chừng.

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

const (
	// regradeMarkBatch: số bài đánh dấu mỗi câu UPDATE (lặp tới khi hết, không giới hạn tổng).
	regradeMarkBatch  = 500
	regradeBatch      = 100
	regradeMaxRounds  = 10
	regradeLockTTL    = 30 * time.Minute
	regradeSweepLimit = 50
	// regradeMaxRunners: tối đa số bài được chấm lại cùng lúc trong một tiến trình (máy chấm dùng chung với bài nộp mới).
	regradeMaxRunners = 2
	// regradeDefaultPause: nghỉ giữa hai lần chấm lại để không chiếm hết hàng đợi máy chấm.
	regradeDefaultPause = 200 * time.Millisecond
)

// regradeSlots: semaphore toàn tiến trình cho runner chấm lại. Hết chỗ thì không khởi động (dấu giữ nguyên, job quét chạy sau).
var regradeSlots = make(chan struct{}, regradeMaxRunners)

type assignmentRegrader struct {
	repo     *repository.AssignmentManageRepository
	rejudger submissionRejudger
	locker   SweepLocker
	mu       sync.Mutex
	running  map[uuid.UUID]bool
	// pause: nghỉ giữa hai lần chấm lại (test đặt 0).
	pause time.Duration
	// wg: chờ runner xong (test).
	wg sync.WaitGroup
}

func newAssignmentRegrader(repo *repository.AssignmentManageRepository, rejudger submissionRejudger, locker SweepLocker) *assignmentRegrader {
	return &assignmentRegrader{repo: repo, rejudger: rejudger, locker: locker, running: map[uuid.UUID]bool{}, pause: regradeDefaultPause}
}

// request đánh dấu rồi khởi động runner. started=false khi đã có runner khác của bài (nó sẽ chấm cả dấu mới).
func (g *assignmentRegrader) request(ctx context.Context, assignmentID uuid.UUID) (int64, bool, error) {
	marked, err := g.repo.MarkLatestForRegrade(ctx, assignmentID, judgeableLanguageNames(), time.Now(), regradeMarkBatch)
	if err != nil || marked == 0 {
		return marked, false, err
	}
	return marked, g.kick(assignmentID), nil
}

func (g *assignmentRegrader) tryLock(assignmentID uuid.UUID) (func(), bool) {
	g.mu.Lock()
	if g.running[assignmentID] {
		g.mu.Unlock()
		return nil, false
	}
	g.running[assignmentID] = true
	g.mu.Unlock()
	local := func() {
		g.mu.Lock()
		delete(g.running, assignmentID)
		g.mu.Unlock()
	}
	if g.locker == nil {
		return local, true
	}
	release, ok, err := g.locker.TryLock(context.Background(), "assignment:regrade:"+assignmentID.String(), regradeLockTTL)
	if err != nil || !ok {
		if err != nil {
			log.Printf("[regrade] khoá bài %s: %v", assignmentID, err)
		}
		local()
		return nil, false
	}
	return func() { release(); local() }, true
}

func (g *assignmentRegrader) kick(assignmentID uuid.UUID) bool {
	if g.rejudger == nil {
		return false
	}
	select {
	case regradeSlots <- struct{}{}:
	default:
		log.Printf("[regrade] đã đủ %d runner, bài %s chờ job quét", regradeMaxRunners, assignmentID)
		return false
	}
	release, ok := g.tryLock(assignmentID)
	if !ok {
		<-regradeSlots
		return false
	}
	g.wg.Add(1)
	utils.SafeGo(func() {
		defer g.wg.Done()
		defer func() { <-regradeSlots }()
		defer release()
		ctx, cancel := context.WithTimeout(context.Background(), regradeLockTTL-time.Minute)
		defer cancel()
		g.run(ctx, assignmentID)
	})
	return true
}

func (g *assignmentRegrader) run(ctx context.Context, assignmentID uuid.UUID) {
	failed := map[uuid.UUID]bool{}
	for round := 0; round < regradeMaxRounds; round++ {
		marks, err := g.repo.ListRegradeMarks(ctx, assignmentID, regradeBatch+len(failed))
		if err != nil {
			log.Printf("[regrade] đọc dấu bài %s: %v", assignmentID, err)
			return
		}
		progressed := false
		for _, m := range marks {
			if failed[m.ID] {
				continue
			}
			if g.pause > 0 {
				select {
				case <-ctx.Done():
					return
				case <-time.After(g.pause):
				}
			}
			err := g.rejudger.RejudgeCodeSubmission(ctx, m.ID)
			if errors.Is(err, ErrJudgeUnavailable) || ctx.Err() != nil {
				log.Printf("[regrade] dừng chấm lại bài %s (giữ dấu để chấm lại sau): %v", assignmentID, err)
				return
			}
			if err != nil {
				// Giữ dấu (job quét thử lại), bỏ qua bài này trong lượt chạy hiện tại.
				log.Printf("[regrade] chấm lại bài nộp %s: %v", m.ID, err)
				failed[m.ID] = true
				continue
			}
			progressed = true
			if err := g.repo.ClearRegradeMark(ctx, m.ID, m.RegradeRequestedAt); err != nil {
				log.Printf("[regrade] xoá dấu bài nộp %s: %v", m.ID, err)
				return
			}
		}
		if !progressed {
			return
		}
	}
}

// RequestRegrade (POST /assignments/:id/regrade): chấm lại bài nộp mới nhất của bài theo bộ test hiện tại.
func (s *AssignmentManageService) RequestRegrade(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin bool) (*dto.RegradeResultDTO, error) {
	a, err := s.authorizeWrite(ctx, assignmentID, actorID, isAdmin)
	if err != nil {
		return nil, err
	}
	if !assignmentNeedsTestCases(a.Language) {
		return nil, errNotAutoJudged
	}
	marked, started, err := s.regrade.request(ctx, assignmentID)
	if err != nil {
		return nil, err
	}
	finals, err := s.repo.CountFinalGrades(ctx, assignmentID)
	if err != nil {
		return nil, err
	}
	return &dto.RegradeResultDTO{Marked: marked, Started: started, FinalizedGrades: finals}, nil
}

var errNotAutoJudged = apperr.BadRequestCode("ASSIGNMENT_NOT_AUTO_JUDGED", "Chỉ bài lập trình chấm bằng test mới chấm lại được.")

// OnTestCasesChanged: hook của AssignmentService sau khi thêm/xoá/import test case — chấm lại tự động. Lỗi chỉ ghi log
// (thao tác test case đã thành công).
func (s *AssignmentManageService) OnTestCasesChanged(ctx context.Context, assignmentID uuid.UUID) {
	if _, _, err := s.regrade.request(ctx, assignmentID); err != nil {
		log.Printf("[regrade] đánh dấu chấm lại bài %s: %v", assignmentID, err)
	}
}

// RunRegradeSweep (job 5 phút): khởi động runner cho các bài còn bài nộp chờ chấm lại.
func (s *AssignmentManageService) RunRegradeSweep(ctx context.Context) error {
	ids, err := s.repo.AssignmentsWithRegradeMarks(ctx, regradeSweepLimit)
	if err != nil {
		return err
	}
	for _, id := range ids {
		s.regrade.kick(id)
	}
	return nil
}

// waitRegrade: chờ mọi runner trong tiến trình xong (test).
func (s *AssignmentManageService) waitRegrade() { s.regrade.wg.Wait() }

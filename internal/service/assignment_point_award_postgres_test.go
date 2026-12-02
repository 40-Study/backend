package service

// Điểm thưởng đạt bài tập: lần đầu một học viên đạt (mọi test hoặc mọi câu đúng) cộng đúng một lần; chấm lại, nộp lại,
// chấm song song, bài trượt, bài tự luận chưa ai chấm và người quản lý bài tập nộp thử không cộng. Postgres thật.

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// verdictJudge trả cùng một mã trạng thái Judge0 cho mọi test; an toàn khi nhiều goroutine cùng chấm.
type verdictJudge struct {
	mu     sync.Mutex
	status int
}

func (j *verdictJudge) set(status int) { j.mu.Lock(); j.status = status; j.mu.Unlock() }

func (j *verdictJudge) Submit(_ context.Context, req dto.Judge0SubmissionDTO) (*dto.Judge0ResponseDTO, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return &dto.Judge0ResponseDTO{Status: dto.Judge0StatusDTO{ID: j.status}, Stdout: req.ExpectedOutput, Time: "0.01", Memory: 16}, nil
}

func (j *verdictJudge) GetResult(context.Context, string) (*dto.Judge0ResponseDTO, error) {
	return nil, nil
}

type assignmentPointsEnv struct {
	*liveJudgeEnv
	judge *verdictJudge
}

func newAssignmentPointsEnv(t *testing.T) *assignmentPointsEnv {
	t.Helper()
	judge := &verdictJudge{status: 3}
	e := &assignmentPointsEnv{liveJudgeEnv: newLiveJudgeEnv(t, judge), judge: judge}
	e.svc.SetPointAwards(NewPointAwardService(repository.NewPointAwardRepository(e.f.db)))
	return e
}

// grade ghi một bài nộp pending cho user rồi chấm và cộng điểm ngay trong goroutine gọi (đường Submit chạy đúng hàm này
// ở nền).
func (e *assignmentPointsEnv) grade(t *testing.T, userID uuid.UUID, language, code string) uuid.UUID {
	t.Helper()
	sub := model.Submission{AssignmentID: e.assignment.ID, UserID: userID, Language: language, Code: code, Verdict: model.VerdictPending}
	if err := e.f.db.Create(&sub).Error; err != nil {
		t.Fatal(err)
	}
	e.svc.gradeAndAward(context.Background(), &sub, false)
	return sub.ID
}

func (e *assignmentPointsEnv) transactions(userID uuid.UUID) []model.PointTransaction {
	var txs []model.PointTransaction
	e.f.db.Where("user_id = ? AND type = ?", userID, PointTypeAssignmentPass).Find(&txs)
	return txs
}

func (e *assignmentPointsEnv) total(userID uuid.UUID) int {
	var up model.UserPoint
	e.f.db.Where("user_id = ?", userID).Find(&up)
	return up.TotalPoints
}

func TestAssignmentPoints_LanDauDatCongDungMotLan_Postgres(t *testing.T) {
	e := newAssignmentPointsEnv(t)
	want := pointAwardRules[PointTypeAssignmentPass].Points

	// Trượt không cộng, kể cả nhiều lần.
	e.judge.set(4)
	e.grade(t, e.student.ID, "python", "print(0)")
	e.grade(t, e.student.ID, "python", "print(1)")
	if got := e.total(e.student.ID); got != 0 {
		t.Fatalf("bài trượt không được điểm, có %d", got)
	}

	// Lần đầu đạt (sau các lần trượt) cộng một lần.
	e.judge.set(3)
	first := e.grade(t, e.student.ID, "python", "print(input())")
	if got := e.total(e.student.ID); got != want {
		t.Fatalf("lần đầu đạt phải được %d điểm, có %d", want, got)
	}
	txs := e.transactions(e.student.ID)
	if len(txs) != 1 || txs[0].Points != want || txs[0].Balance != want || txs[0].ReferenceID == nil || *txs[0].ReferenceID != e.assignment.ID {
		t.Fatalf("giao dịch điểm sai: %+v", txs)
	}

	// Chấm lại đúng bài nộp đó, rồi nộp thêm bài đạt khác: không cộng thêm.
	e.svc.gradeAndAward(context.Background(), &model.Submission{BaseModel: model.BaseModel{ID: first}}, false)
	e.grade(t, e.student.ID, "python", "print(input())")
	if got, n := e.total(e.student.ID), len(e.transactions(e.student.ID)); got != want || n != 1 {
		t.Fatalf("chấm lại/nộp lại đạt không được cộng thêm: điểm=%d giao dịch=%d", got, n)
	}

	// Bài sau đó bị chấm trượt: điểm đã cộng giữ nguyên (không thu hồi).
	e.judge.set(4)
	e.grade(t, e.student.ID, "python", "print(2)")
	if got := e.total(e.student.ID); got != want {
		t.Fatalf("chấm trượt sau đó không được đổi điểm đã cộng, có %d", got)
	}

	// Bảng xếp hạng tuần và tháng thấy điểm này.
	var rows []model.LeaderboardEntry
	e.f.db.Where("user_id = ? AND period_type IN ('weekly','monthly')", e.student.ID).Find(&rows)
	if len(rows) != 2 || rows[0].Points != want || rows[1].Points != want {
		t.Fatalf("bảng xếp hạng tuần+tháng phải có %d điểm: %+v", want, rows)
	}
}

func TestAssignmentPoints_ChamSongSongChiCongMotLan_Postgres(t *testing.T) {
	e := newAssignmentPointsEnv(t)
	var subs []model.Submission
	for i := 0; i < 8; i++ {
		sub := model.Submission{AssignmentID: e.assignment.ID, UserID: e.student.ID, Language: "python", Code: "print(input())", Verdict: model.VerdictPending}
		if err := e.f.db.Create(&sub).Error; err != nil {
			t.Fatal(err)
		}
		subs = append(subs, sub)
	}
	var wg sync.WaitGroup
	for i := range subs {
		wg.Add(1)
		go func(s *model.Submission) {
			defer wg.Done()
			e.svc.gradeAndAward(context.Background(), s, false)
		}(&subs[i])
	}
	wg.Wait()
	want := pointAwardRules[PointTypeAssignmentPass].Points
	if got, n := e.total(e.student.ID), len(e.transactions(e.student.ID)); got != want || n != 1 {
		t.Fatalf("8 lần chấm đạt song song phải cộng đúng một lần: điểm=%d giao dịch=%d", got, n)
	}
	var weekly []model.LeaderboardEntry
	e.f.db.Where("user_id = ? AND period_type = 'weekly'", e.student.ID).Find(&weekly)
	if len(weekly) != 1 || weekly[0].Points != want {
		t.Fatalf("bảng xếp hạng tuần phải đúng một dòng %d điểm: %+v", want, weekly)
	}
}

func TestAssignmentPoints_TuLuanChuaChamVaNguoiQuanLyKhongDuocDiem_Postgres(t *testing.T) {
	e := newAssignmentPointsEnv(t)

	// Tự luận được ghi accepted ngay khi nộp, không ai chấm: không phải "đạt".
	id := e.grade(t, e.student.ID, "text", "bài văn")
	var essay model.Submission
	e.f.db.First(&essay, "id = ?", id)
	if essay.Verdict != model.VerdictAccepted {
		t.Fatalf("tự luận phải được ghi accepted, có %s", essay.Verdict)
	}
	if got := e.total(e.student.ID); got != 0 {
		t.Fatalf("bài tự luận chưa chấm không được điểm, có %d", got)
	}

	// Chủ khoá (quản lý bài tập) nộp thử và đạt: không được điểm.
	var course model.Course
	e.f.db.First(&course, "id = (SELECT course_id FROM classes WHERE id = ?)", *e.assignment.ClassID)
	e.grade(t, course.InstructorID, "python", "print(input())")
	if got := e.total(course.InstructorID); got != 0 {
		t.Fatalf("người quản lý bài tập không được điểm khi nộp thử, có %d", got)
	}

	// Bài chưa chấm được (không có test nào) nằm lại pending chờ chấm tay: không có bước "đạt" nào để cộng điểm.
	e.f.db.Where("assignment_id = ?", e.assignment.ID).Delete(&model.TestCase{})
	pendingID := e.grade(t, e.student.ID, "python", "print(input())")
	var pending model.Submission
	e.f.db.First(&pending, "id = ?", pendingID)
	if pending.Verdict != model.VerdictPending || e.total(e.student.ID) != 0 {
		t.Fatalf("bài chưa chấm được phải còn pending và không có điểm: verdict=%s điểm=%d", pending.Verdict, e.total(e.student.ID))
	}
}

func TestAssignmentPoints_TracNghiemDungHetMoiDuocDiem_Postgres(t *testing.T) {
	e := newAssignmentPointsEnv(t)
	cfg, _ := json.Marshal(map[string]interface{}{"type": "multiple_choice", "questions": []map[string]interface{}{
		{"question": "1+1", "answers": []string{"1", "2"}, "correctIndex": 1},
		{"question": "2+2", "answers": []string{"4", "5"}, "correctIndex": 0},
	}})
	if err := e.f.db.Model(&model.Assignment{}).Where("id = ?", e.assignment.ID).Updates(map[string]interface{}{
		"language": pq.StringArray{"json"}, "starter_code": string(cfg)}).Error; err != nil {
		t.Fatal(err)
	}
	e.grade(t, e.student.ID, "json", `{"answers":[1,1]}`)
	if got := e.total(e.student.ID); got != 0 {
		t.Fatalf("trắc nghiệm sai một câu không được điểm, có %d", got)
	}
	e.grade(t, e.student.ID, "json", `{"answers":[1,0]}`)
	if got := e.total(e.student.ID); got != pointAwardRules[PointTypeAssignmentPass].Points {
		t.Fatalf("trắc nghiệm đúng hết phải được điểm, có %d", got)
	}
}

// Đường thật: Submit trả bài pending ngay, chấm chạy ở nền rồi cộng điểm.
func TestAssignmentPoints_QuaSubmitCongDiemONen_Postgres(t *testing.T) {
	e := newAssignmentPointsEnv(t)
	e.submitAndWait(t, "print(input())")
	want := pointAwardRules[PointTypeAssignmentPass].Points
	waitUntil(t, func() bool { return e.total(e.student.ID) == want }, "điểm bài tập được cộng sau khi chấm")
}

func waitUntil(t *testing.T, ok func() bool, what string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("hết 5 giây mà chưa thấy: %s", what)
}

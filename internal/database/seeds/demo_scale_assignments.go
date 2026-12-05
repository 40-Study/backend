package seeds

import (
	"fmt"
	"math/rand"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/model"
)

// demo_scale_assignments.go — bài tập về nhà gắn phiên live của lớp, test case, bài nộp và điểm (bài tập, giữa kỳ, cuối khoá).

type scaleAssignmentRows struct {
	assignments []model.Assignment
	tests       []model.TestCase
	submissions []model.Submission
	grades      []model.Grade
}

func (w *scaleWorld) buildScaleAssignments(classes []*scaleClass) *scaleAssignmentRows {
	r := scaleRand("assignments")
	out := &scaleAssignmentRows{}
	difficulty := []model.AssignmentDifficulty{model.DifficultyEasy, model.DifficultyMedium, model.DifficultyHard}
	for _, cl := range classes {
		tasks := scaleTasks[cl.Course.CategorySlug]
		if len(cl.Lives) == 0 || len(tasks) == 0 {
			continue
		}
		for i, task := range tasks {
			live := cl.Lives[i%len(cl.Lives)]
			due := time.Date(live.ScheduledAt.Year(), live.ScheduledAt.Month(), live.ScheduledAt.Day()+7+3*i, 23, 59, 0, 0, seedZone)
			a := model.Assignment{BaseModel: model.BaseModel{ID: scaleID("assignment", cl.Key, fmt.Sprint(i))}, SessionID: &live.ID, ClassID: &cl.ID, Title: task.Title,
				Description: task.Desc, Difficulty: difficulty[i%3], Language: pq.StringArray{task.Lang}, StarterCode: task.Starter,
				IsPublished: true, PublishedAt: live.ScheduledAt, EndTime: &due, AllowLateSubmission: true, Type: "homework"}
			a.CreatedAt, a.UpdatedAt = live.ScheduledAt.Add(-time.Hour), *live.ScheduledAt
			out.assignments = append(out.assignments, a)
			for n, tc := range task.Tests {
				out.tests = append(out.tests, model.TestCase{BaseModel: model.BaseModel{ID: scaleID("test_case", a.ID.String(), fmt.Sprint(n)), CreatedAt: a.CreatedAt, UpdatedAt: a.CreatedAt}, AssignmentID: a.ID,
					Input: tc[0], ExpectedOutput: tc[1], IsHidden: n == len(task.Tests)-1, DisplayOrder: n + 1})
			}
			w.scaleSubmissions(r, out, cl, a, task, due)
		}
		w.scaleExamGrades(r, out, cl)
	}
	return out
}

func (w *scaleWorld) scaleSubmissions(r *rand.Rand, out *scaleAssignmentRows, cl *scaleClass, a model.Assignment, task scaleTask, due time.Time) {
	total := len(task.Tests)
	for i, e := range cl.Students {
		open := maxTime(*a.PublishedAt, e.At)
		past := due.Before(w.now)
		if (cl.Status == "archived" && i%11 == 3 && !past) || !open.Before(w.now.Add(-2*time.Hour)) || !scaleChance(r, map[bool]float64{true: 0.85, false: 0.4}[past]) {
			continue
		}
		hi := minTime(due, w.now.Add(-time.Hour))
		at := scaleUniformTime(r, open.Add(time.Hour), hi)
		late := past && scaleChance(r, 0.08)
		if late {
			at = scaleLater(due, time.Duration(scaleBetween(r, 1, 40))*time.Hour, w.now.Add(-time.Hour))
		}
		verdict, passed := model.VerdictAccepted, total
		switch x := r.Float64(); {
		case x < 0.22:
			verdict, passed = model.VerdictWrongAnswer, r.Intn(total)
		case x < 0.27:
			verdict, passed = model.VerdictCompilationError, 0
		case x < 0.31:
			verdict, passed = model.VerdictRuntimeError, r.Intn(total)
		}
		sub := model.Submission{BaseModel: model.BaseModel{ID: scaleID("submission", a.ID.String(), e.Student.User.Email)}, AssignmentID: a.ID, UserID: e.Student.User.ID,
			Language: task.Lang, Code: task.Solution, Verdict: verdict, TestCasesPassed: passed, TotalTestCases: total, IsLate: late,
			ExecutionTime: 40 + 15*passed, MemoryUsed: 2048}
		if late {
			sub.LatePenaltyPercent = a.LatePenaltyPercent + 10
		}
		sub.CreatedAt, sub.UpdatedAt = at, at
		out.submissions = append(out.submissions, sub)
		if past && scaleChance(r, 0.9) {
			score := 10 * float64(passed) / float64(total)
			if verdict == model.VerdictAccepted {
				score = 7.5 + float64(r.Intn(6))/2
			} else {
				score = float64(int(score*10*(0.55+0.4*r.Float64())/5)) / 2
			}
			if late {
				score = float64(int(score*0.9*2)) / 2
			}
			fb := scalePick(r, scaleFeedbackHigh)
			if verdict != model.VerdictAccepted {
				fb = scalePick(r, scaleFeedbackMid)
			}
			gradedAt := scaleLater(at, time.Duration(scaleBetween(r, 6, 72))*time.Hour, w.now.Add(-time.Hour))
			out.grades = append(out.grades, w.scaleGrade(cl, e, &a.ID, model.GradeAssignment, "Bài tập: "+a.Title, score, 0.2, gradedAt, fb))
		}
	}
}

// scaleExamGrades: điểm giữa kỳ cho lớp đã qua nửa chặng và điểm cuối khoá cho lớp đã kết thúc.
func (w *scaleWorld) scaleExamGrades(r *rand.Rand, out *scaleAssignmentRows, cl *scaleClass) {
	half, end := cl.sessionDate(cl.sessionCount()/2), cl.endDate()
	for i, e := range cl.Students {
		if cl.Status == "archived" && i%11 == 3 {
			continue
		}
		if half.Before(w.now.AddDate(0, 0, -2)) {
			s := 5 + float64(r.Intn(10))/2
			out.grades = append(out.grades, w.scaleGrade(cl, e, nil, model.GradeMidterm, "Kiểm tra giữa kỳ", s, 0.3, half.Add(21*time.Hour), "Nắm được nội dung chính, cần luyện thêm các bài tập nâng cao."))
		}
		if cl.Status == "archived" {
			s := 5 + float64(r.Intn(11))/2
			g := w.scaleGrade(cl, e, nil, model.GradeFinal, "Điểm thi cuối khoá", s, 0.4, end.Add(36*time.Hour), "Hoàn thành khoá học, chúc em áp dụng tốt vào dự án thực tế.")
			g.IsFinal = true
			out.grades = append(out.grades, g)
		}
	}
}

func (w *scaleWorld) scaleGrade(cl *scaleClass, e *scaleEnroll, assignmentID *uuid.UUID, t model.GradeType, title string, score, weight float64, at time.Time, feedback string) model.Grade {
	g := model.Grade{BaseModel: model.BaseModel{ID: scaleID("grade", cl.Key, e.Student.User.Email, title)}, StudentID: e.Student.User.ID, ClassID: cl.ID, GradeType: t, Title: title,
		Score: decimal.NewFromFloat(score), MaxScore: decimal.NewFromInt(10), Weight: decimal.NewFromFloat(weight),
		GradedBy: cl.Teacher.User.ID, GradedAt: at, Feedback: ptr(feedback), IsFinal: true} // chỉ điểm đã chốt hiện cho học viên / phụ huynh
	g.AssignmentID = assignmentID
	g.CreatedAt, g.UpdatedAt = at, at
	return g
}

func (w *scaleWorld) insertScaleAssignments(t *scaleTx) error {
	rows := w.assigns
	for _, step := range []func() error{
		func() error { return scaleInsert(t, "assignments", rows.assignments) },
		func() error { return scaleInsert(t, "test_cases", rows.tests) },
		func() error { return scaleInsert(t, "submissions", rows.submissions) },
		func() error { return scaleInsert(t, "grades", rows.grades) },
		func() error { return finalizeScaleGrades(t, rows.grades) },
		func() error { return syncScaleAssignmentContent(t, rows) },
	} {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

// syncScaleAssignmentContent nâng DB đã seed từ ngân hàng bài cũ (test mô tả, Bash phụ thuộc file/ngày, code không đọc stdin)
// lên nội dung hiện tại, vì INSERT ... DO NOTHING không sửa dòng đã có. Chỉ đụng dòng do seed sinh (UUID suy ra) và chỉ khi nội
// dung còn Y NGUYÊN giá trị seed cũ (legacyScaleExercises): bài giáo viên đã sửa giữ nguyên, bài nộp thật của học viên có UUID
// khác nên không bao giờ bị chạm. Mỗi bài một câu UPDATE cho cả nhóm lớp; chạy lại là no-op vì nội dung cũ không còn khớp.
func syncScaleAssignmentContent(t *scaleTx, rows *scaleAssignmentRows) error {
	type assignmentGroup struct {
		ids []uuid.UUID
		row model.Assignment
	}
	type testKey struct {
		title string
		order int
	}
	type testGroup struct {
		ids []uuid.UUID
		row model.TestCase
	}
	assignments := map[string]*assignmentGroup{}
	titleOf := map[uuid.UUID]string{}
	for _, a := range rows.assignments {
		titleOf[a.ID] = a.Title
		g := assignments[a.Title]
		if g == nil {
			g = &assignmentGroup{row: a}
			assignments[a.Title] = g
		}
		g.ids = append(g.ids, a.ID)
	}
	tests := map[testKey]*testGroup{}
	for _, tc := range rows.tests {
		k := testKey{titleOf[tc.AssignmentID], tc.DisplayOrder}
		g := tests[k]
		if g == nil {
			g = &testGroup{row: tc}
			tests[k] = g
		}
		g.ids = append(g.ids, tc.ID)
	}
	submissions := map[string][]uuid.UUID{}
	codes := map[string]string{}
	for _, sub := range rows.submissions {
		title := titleOf[sub.AssignmentID]
		submissions[title] = append(submissions[title], sub.ID)
		codes[title] = sub.Code
	}

	for title, g := range assignments {
		old, ok := legacyScaleExercises[title]
		if !ok {
			continue
		}
		a := g.row
		if old.Description != a.Description || old.StarterCode != a.StarterCode {
			if err := scaleExec(t, "sync_assignment_content", `UPDATE assignments SET description = ?, language = ?, starter_code = ?
				WHERE id IN ? AND description = ? AND starter_code = ?`,
				a.Description, a.Language, a.StarterCode, g.ids, old.Description, old.StarterCode); err != nil {
				return err
			}
		}
		for i, o := range old.Tests {
			tg := tests[testKey{title, i + 1}]
			if tg == nil || (tg.row.Input == o[0] && tg.row.ExpectedOutput == o[1]) {
				continue
			}
			if err := scaleExec(t, "sync_test_case_content", `UPDATE test_cases SET input = ?, expected_output = ?, is_hidden = ?
				WHERE id IN ? AND input = ? AND expected_output = ?`,
				tg.row.Input, tg.row.ExpectedOutput, tg.row.IsHidden, tg.ids, o[0], o[1]); err != nil {
				return err
			}
		}
		if code, ok := codes[title]; ok && code != old.Solution {
			if err := scaleExec(t, "sync_submission_code", `UPDATE submissions SET code = ? WHERE id IN ? AND code = ?`,
				code, submissions[title], old.Solution); err != nil {
				return err
			}
		}
	}
	return nil
}

// finalizeScaleGrades đặt is_final = true cho đúng các điểm seed sở hữu (id cố định): DB đã seed từ trước khi quy tắc "học
// viên/phụ huynh chỉ thấy điểm đã chốt" có điểm seed ở trạng thái nháp; chạy lại seed là hiện lại, chỉ ghi dòng thực sự đổi.
func finalizeScaleGrades(t *scaleTx, grades []model.Grade) error {
	ids := make([]uuid.UUID, 0, len(grades))
	for _, g := range grades {
		ids = append(ids, g.ID)
	}
	for start := 0; start < len(ids); start += scaleBatchSize {
		end := min(start+scaleBatchSize, len(ids))
		if err := scaleExec(t, "finalize_scale_grades", `UPDATE grades SET is_final = TRUE WHERE id IN ? AND is_final = FALSE`, ids[start:end]); err != nil {
			return err
		}
	}
	return nil
}

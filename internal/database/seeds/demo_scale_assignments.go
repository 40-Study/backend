package seeds

import (
	"fmt"
	"math/rand"
	"strings"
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
		GradedBy: cl.Teacher.User.ID, GradedAt: at, Feedback: ptr(feedback)}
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
		func() error { return syncScaleAssignmentContent(t, rows) },
	} {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

// syncScaleAssignmentContent ghi lại đề, code mẫu, test case và code bài nộp của các dòng do seed sinh (theo UUID suy ra),
// vì INSERT ... DO NOTHING không sửa DB đã seed từ ngân hàng bài cũ (test mô tả, Bash phụ thuộc file/ngày). Gom theo nội dung
// nên mỗi nhóm một câu UPDATE, và chỉ ghi dòng khác nội dung nên chạy lại là no-op. Dòng giáo viên/học viên tự tạo không bị đụng.
func syncScaleAssignmentContent(t *scaleTx, rows *scaleAssignmentRows) error {
	type assignmentContent struct{ desc, lang, starter string }
	assignments := map[assignmentContent][]uuid.UUID{}
	langs := map[string]pq.StringArray{}
	for _, a := range rows.assignments {
		k := assignmentContent{a.Description, strings.Join(a.Language, ","), a.StarterCode}
		assignments[k] = append(assignments[k], a.ID)
		langs[k.lang] = a.Language
	}
	for k, ids := range assignments {
		if err := scaleExec(t, "sync_assignment_content", `UPDATE assignments SET description = ?, language = ?, starter_code = ?
			WHERE id IN ? AND (description IS DISTINCT FROM ? OR language IS DISTINCT FROM ? OR starter_code IS DISTINCT FROM ?)`,
			k.desc, langs[k.lang], k.starter, ids, k.desc, langs[k.lang], k.starter); err != nil {
			return err
		}
	}
	type testContent struct {
		input, expected string
		hidden          bool
	}
	tests := map[testContent][]uuid.UUID{}
	for _, tc := range rows.tests {
		k := testContent{tc.Input, tc.ExpectedOutput, tc.IsHidden}
		tests[k] = append(tests[k], tc.ID)
	}
	for k, ids := range tests {
		if err := scaleExec(t, "sync_test_case_content", `UPDATE test_cases SET input = ?, expected_output = ?, is_hidden = ?
			WHERE id IN ? AND (input IS DISTINCT FROM ? OR expected_output IS DISTINCT FROM ? OR is_hidden IS DISTINCT FROM ?)`,
			k.input, k.expected, k.hidden, ids, k.input, k.expected, k.hidden); err != nil {
			return err
		}
	}
	codes := map[string][]uuid.UUID{}
	for _, sub := range rows.submissions {
		codes[sub.Code] = append(codes[sub.Code], sub.ID)
	}
	for code, ids := range codes {
		if err := scaleExec(t, "sync_submission_code", `UPDATE submissions SET code = ? WHERE id IN ? AND code IS DISTINCT FROM ?`,
			code, ids, code); err != nil {
			return err
		}
	}
	return nil
}

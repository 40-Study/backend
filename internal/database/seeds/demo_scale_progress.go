package seeds

import (
	"fmt"
	"math"
	"math/rand"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// demo_scale_progress.go — ghi danh, tiến độ từng bài học và chứng chỉ, suy ra từ kế hoạch mua.
// Tiến độ mô phỏng theo tốc độ học của từng học viên: nhiều người học dở dang, một phần bỏ giữa chừng, một phần hoàn thành.
// completed_lessons / total_lessons / progress_percentage khớp đúng số bài completed (cùng công thức recalculateProgress).

type scaleFacts struct {
	LessonTimes []time.Time // mốc hoàn thành từng bài
	Courses     int         // số khoá đã hoàn thành
	StudyMins   int
	Last        time.Time
}

type scaleLearning struct {
	enrollments []model.Enrollment
	progress    []model.LessonProgress
	certs       []model.Certificate
	facts       map[*scaleUser]*scaleFacts
	done        map[*scaleEnroll]*scaleEnrollResult
}

type scaleEnrollResult struct {
	Completed, Total int
	Percent          float64
	Finished         bool
	CompletedAt      time.Time
	Last             time.Time
}

func (w *scaleWorld) buildScaleLearning() {
	r := scaleRand("learning")
	l := &scaleLearning{facts: map[*scaleUser]*scaleFacts{}, done: map[*scaleEnroll]*scaleEnrollResult{}}
	w.learn = l
	for _, e := range w.plan.enrolls {
		row := model.Enrollment{BaseModel: model.BaseModel{ID: scaleID("enrollment", e.Student.User.Email, e.Course.Slug), CreatedAt: e.At, UpdatedAt: e.At},
			UserID: e.Student.User.ID, CourseID: e.Course.ID, EnrolledAt: e.At, TotalLessons: len(e.Course.Lessons)}
		if e.Refunded {
			row.DeletedAt = gorm.DeletedAt{Time: e.Purchase.RefundedAt, Valid: true}
			l.enrollments = append(l.enrollments, row)
			continue
		}
		res := w.simulateScaleProgress(r, l, e, row.ID)
		l.done[e] = res
		row.CompletedLessons, row.ProgressPercent = res.Completed, decimal.NewFromFloat(res.Percent).Round(2)
		row.LastAccessedAt, row.UpdatedAt = ptr(res.Last), res.Last
		if res.Finished {
			row.CompletedAt = ptr(res.CompletedAt)
			l.certs = append(l.certs, model.Certificate{ID: scaleID("certificate", row.ID.String()), UserID: row.UserID, CourseID: row.CourseID, EnrollmentID: row.ID,
				CertificateNumber: fmt.Sprintf("CERT-%s-%s", res.CompletedAt.In(seedZone).Format("20060102"), row.ID.String()[:8]),
				IssuedAt:          res.CompletedAt.Add(time.Minute), CreatedAt: res.CompletedAt.Add(time.Minute)})
		}
		l.enrollments = append(l.enrollments, row)
	}
}

// simulateScaleProgress quyết định học viên học tới đâu và sinh các dòng lesson_progress.
func (w *scaleWorld) simulateScaleProgress(r *rand.Rand, l *scaleLearning, e *scaleEnroll, enrollID uuid.UUID) *scaleEnrollResult {
	lessons := e.Course.Lessons
	total := len(lessons)
	span := w.now.Sub(e.At).Hours() / 24
	res := &scaleEnrollResult{Total: total, Last: e.At}
	d := e.Student.Diligence
	if span < 0.4 || scaleChance(r, 0.07) || total == 0 {
		return res
	}
	perDay := 0.04 + 0.5*d*(0.4+1.2*r.Float64())
	active := span
	if scaleChance(r, 0.2+0.4*(1-d)) { // bỏ dở: chỉ học trong một phần thời gian kể từ ngày ghi danh
		active = span * (0.1 + 0.8*r.Float64())
	}
	done := int(math.Min(float64(total), math.Floor(active*perDay*(0.6+0.8*r.Float64()))))
	if done == 0 && scaleChance(r, 0.6) {
		done = 1
	}
	days := math.Min(active, float64(done)/perDay+0.2)
	facts := l.facts[e.Student]
	if facts == nil {
		facts = &scaleFacts{}
		l.facts[e.Student] = facts
	}
	start, limit := e.At.Add(10*time.Minute), w.now.Add(-time.Minute)
	for j := 0; j < done; j++ {
		t := scaleAtRandomClock(r, start.Add(time.Duration(float64(j+1)/float64(done)*days*24)*time.Hour), start, limit)
		l.progress = append(l.progress, w.scaleLessonRow(r, enrollID, e, lessons[j], "completed", t))
		facts.LessonTimes = append(facts.LessonTimes, t)
		facts.StudyMins += lessons[j].Mins
		res.Last = maxTime(res.Last, t)
	}
	if done < total && done > 0 {
		t := scaleLater(res.Last, time.Duration(scaleBetween(r, 1, 20))*time.Hour, limit)
		l.progress = append(l.progress, w.scaleLessonRow(r, enrollID, e, lessons[done], "in_progress", t))
		res.Last = maxTime(res.Last, t)
	}
	res.Completed, res.Percent = done, 100*float64(done)/float64(total)
	if done == total {
		res.Finished, res.CompletedAt = true, res.Last
		facts.Courses++
	}
	facts.Last = maxTime(facts.Last, res.Last)
	return res
}

func (w *scaleWorld) scaleLessonRow(r *rand.Rand, enrollID uuid.UUID, e *scaleEnroll, ls scaleLesson, status string, at time.Time) model.LessonProgress {
	p := model.LessonProgress{BaseModel: model.BaseModel{ID: scaleID("lesson_progress", enrollID.String(), ls.ID.String())}, UserID: e.Student.User.ID, LessonID: ls.ID, EnrollmentID: enrollID,
		Status: status, LastAccessedAt: at, ViewsCount: 1 + r.Intn(2), PlayedRanges: model.PlayedRanges{}}
	p.CreatedAt, p.UpdatedAt = at.Add(-time.Duration(ls.Mins)*time.Minute), at
	p.TimeSpentSeconds = int(float64(ls.Mins*60) * (0.7 + 0.6*r.Float64()))
	if status == "completed" {
		p.ProgressPercent, p.CompletedAt, p.WatchedPct = decimal.NewFromInt(100), &at, decimal.NewFromInt(100)
	} else {
		p.ProgressPercent, p.WatchedPct = decimal.NewFromInt(40), decimal.NewFromInt(40)
		p.TimeSpentSeconds /= 3
	}
	if ls.Type == "video" {
		secs := demoVideoDurationSeconds
		if status != "completed" {
			secs = 2
		}
		p.VideoWatchedSecs, p.LastPositionSeconds = secs, secs
		p.PlayedRanges = model.PlayedRanges{{Start: 0, End: float64(secs)}}
	}
	return p
}

func (w *scaleWorld) insertScaleLearning(t *scaleTx) error {
	l := w.learn
	for _, step := range []func() error{
		func() error { return scaleInsert(t, "enrollments", l.enrollments) },
		func() error { return scaleInsert(t, "lesson_progress", l.progress) },
		func() error { return scaleInsert(t, "certificates", l.certs) },
		func() error {
			return scaleExec(t, "sync_enrollments_certificate_link", `UPDATE enrollments e SET certificate_id = c.id FROM certificates c
				WHERE c.enrollment_id = e.id AND c.revoked_at IS NULL AND e.certificate_id IS DISTINCT FROM c.id AND e.id IN ?`, scaleEnrollmentIDs(l.certs))
		},
	} {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

func scaleEnrollmentIDs(certs []model.Certificate) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(certs))
	for _, c := range certs {
		ids = append(ids, c.EnrollmentID)
	}
	if len(ids) == 0 {
		ids = append(ids, uuid.Nil)
	}
	return ids
}

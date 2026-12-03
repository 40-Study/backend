package service

// Tình hình lớp cho AI Studio: số liệu tổng hợp theo lớp từ đánh giá buổi học và quiz kiểm tra nhanh. Chỉ lớp
// giáo viên được phân công; không có tên hay dữ liệu từng học sinh.

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

const (
	designClassLimit          = 6
	designInsightWindow       = 90 * 24 * time.Hour
	tableSessionInterventions = "session_quiz_interventions"
	// designMinGroup: số học sinh tối thiểu để một số liệu tổng hợp được gửi cho AI.
	designMinGroup = 3
)

type DesignWeakConcept struct {
	Concept string `json:"concept"`
	Count   int    `json:"count"`
}

type DesignSessionScore struct {
	SessionTitle     string `json:"session_title"`
	Evaluations      int    `json:"evaluations"`
	AvgOverall       int    `json:"avg_overall"`
	AvgComprehension *int   `json:"avg_comprehension"`
}

type DesignClassInsight struct {
	ClassID          string               `json:"class_id"`
	ClassName        string               `json:"class_name"`
	CourseTitle      string               `json:"course_title"`
	Students         int                  `json:"students"`
	Evaluations      int                  `json:"evaluations"`
	AvgOverall       *int                 `json:"avg_overall"`
	AvgFocus         *int                 `json:"avg_focus"`
	AvgComprehension *int                 `json:"avg_comprehension"`
	NeedsAttention   int                  `json:"needs_attention_evaluations"`
	WeakestSessions  []DesignSessionScore `json:"weakest_sessions"`
	WeakConcepts     []DesignWeakConcept  `json:"weak_concepts"`
}

// ClassInsights: số liệu tổng hợp 90 ngày gần nhất của các lớp giáo viên được phân công. Lớp chưa có dữ liệu thì bỏ qua.
func (w *OpenDesignWorkspace) ClassInsights(ctx context.Context, teacher uuid.UUID, courseIDs []uuid.UUID) ([]DesignClassInsight, error) {
	var classes []struct {
		ID          uuid.UUID
		Name        string
		CourseTitle string
		Students    int
	}
	err := w.db.WithContext(ctx).Raw(`
SELECT c.id, c.name, COALESCE(co.title, '') AS course_title,
       (SELECT COUNT(*) FROM student_classes sc WHERE sc.class_id = c.id AND sc.status = 'active') AS students
  FROM classes c
  LEFT JOIN courses co ON co.id = c.course_id AND co.deleted_at IS NULL
 WHERE c.deleted_at IS NULL AND c.status <> 'archived'
   AND (@admin OR EXISTS (SELECT 1 FROM teacher_classes tc WHERE tc.class_id = c.id AND tc.teacher_id = @teacher))
 ORDER BY (c.course_id IN @courses) DESC, c.updated_at DESC
 LIMIT @limit`, map[string]interface{}{"teacher": teacher, "admin": w.admin, "courses": courseFilter(courseIDs), "limit": designClassLimit}).Scan(&classes).Error
	if err != nil {
		return nil, err
	}
	since := time.Now().Add(-designInsightWindow)
	hasInterventions := w.hasTable(ctx, tableSessionInterventions)
	out := []DesignClassInsight{}
	for _, c := range classes {
		insight := DesignClassInsight{ClassID: c.ID.String(), ClassName: c.Name, CourseTitle: c.CourseTitle, Students: c.Students,
			WeakestSessions: []DesignSessionScore{}, WeakConcepts: []DesignWeakConcept{}}
		if err := w.classScores(w.db.WithContext(ctx), c.ID, since, &insight); err != nil {
			return nil, err
		}
		if hasInterventions {
			if insight.WeakConcepts, err = w.classWeakConcepts(ctx, c.ID, since); err != nil {
				return nil, err
			}
		}
		if insight.Evaluations > 0 || len(insight.WeakConcepts) > 0 {
			out = append(out, insight)
		}
	}
	return out, nil
}

func roundedPtr(v *float64) *int {
	if v == nil {
		return nil
	}
	n := int(*v + 0.5)
	return &n
}

func (w *OpenDesignWorkspace) classScores(db *gorm.DB, classID uuid.UUID, since time.Time, insight *DesignClassInsight) error {
	var total struct {
		Evaluations    int
		Overall        *float64
		Focus          *float64
		Comprehension  *float64
		NeedsAttention int
	}
	// Nhóm dưới designMinGroup học sinh không được tổng hợp: số trung bình của 1-2 em chính là điểm của từng em.
	if err := db.Raw(`SELECT COUNT(*) AS evaluations, AVG(overall_score) AS overall, AVG(focus_score) AS focus,
       AVG(comprehension_score) AS comprehension, COUNT(*) FILTER (WHERE performance_band = 'needs_attention') AS needs_attention
  FROM session_evaluations WHERE class_id = ? AND session_ended_at >= ?
HAVING COUNT(DISTINCT student_id) >= ?`, classID, since, designMinGroup).Scan(&total).Error; err != nil {
		return err
	}
	insight.Evaluations, insight.NeedsAttention = total.Evaluations, total.NeedsAttention
	insight.AvgOverall, insight.AvgFocus, insight.AvgComprehension = roundedPtr(total.Overall), roundedPtr(total.Focus), roundedPtr(total.Comprehension)
	if total.Evaluations == 0 {
		return nil
	}
	var sessions []struct {
		SessionTitle  string
		Evaluations   int
		Overall       float64
		Comprehension *float64
	}
	if err := db.Raw(`SELECT session_title, COUNT(*) AS evaluations, AVG(overall_score) AS overall, AVG(comprehension_score) AS comprehension
  FROM session_evaluations WHERE class_id = ? AND session_ended_at >= ?
 GROUP BY session_title HAVING COUNT(DISTINCT student_id) >= ?
 ORDER BY AVG(COALESCE(comprehension_score, overall_score)) ASC, session_title LIMIT 5`, classID, since, designMinGroup).Scan(&sessions).Error; err != nil {
		return err
	}
	for _, s := range sessions {
		insight.WeakestSessions = append(insight.WeakestSessions, DesignSessionScore{SessionTitle: s.SessionTitle, Evaluations: s.Evaluations,
			AvgOverall: int(s.Overall + 0.5), AvgComprehension: roundedPtr(s.Comprehension)})
	}
	return nil
}

// classWeakConcepts đếm khái niệm học sinh trả lời sai trong quiz kiểm tra nhanh của các buổi live thuộc lớp.
func (w *OpenDesignWorkspace) classWeakConcepts(ctx context.Context, classID uuid.UUID, since time.Time) ([]DesignWeakConcept, error) {
	var rows []struct {
		UserID       uuid.UUID
		WeakConcepts []byte
	}
	err := w.db.WithContext(ctx).Raw(`SELECT qi.user_id, qi.weak_concepts FROM `+tableSessionInterventions+` qi
  JOIN livestream_sessions ls ON ls.id = qi.scope_id AND ls.deleted_at IS NULL
 WHERE qi.scope_type = 'live' AND qi.status = 'submitted' AND ls.class_id = ? AND qi.issued_at >= ?
 ORDER BY qi.issued_at DESC LIMIT 500`, classID, since).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	submitters := map[uuid.UUID]bool{}
	for _, r := range rows {
		submitters[r.UserID] = true
	}
	if len(submitters) < designMinGroup { // quá ít học sinh nộp: danh sách khái niệm yếu sẽ chỉ ra từng em
		return nil, nil
	}
	counts := map[string]int{}
	display := map[string]string{}
	for _, r := range rows {
		for _, concept := range jsonStrings(r.WeakConcepts) {
			concept = strings.TrimSpace(concept)
			key := strings.ToLower(concept)
			if key == "" {
				continue
			}
			counts[key]++
			if _, ok := display[key]; !ok {
				display[key] = clip(concept, 100)
			}
		}
	}
	out := make([]DesignWeakConcept, 0, len(counts))
	for key, n := range counts {
		out = append(out, DesignWeakConcept{Concept: display[key], Count: n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Concept < out[j].Concept
	})
	if len(out) > 10 {
		out = out[:10]
	}
	return out, nil
}

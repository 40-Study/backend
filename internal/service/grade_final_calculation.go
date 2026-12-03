package service

// grade_final_calculation.go: tính điểm tổng kết theo CỘT điểm.
//
// Quy tắc (cũng là cách trọng số và loại điểm tương tác):
//   - Mỗi học viên, mỗi cột tính ĐÚNG MỘT điểm: điểm gắn cột (column_id) mới nhất theo graded_at. Điểm trùng cũ
//     (do lỗi nối theo tên trước đây) không còn được cộng hai lần.
//   - Điểm gắn cột dùng max_score và weight HIỆN TẠI của cột; điểm gắn cột đã xoá không được tính.
//   - Điểm rời (column_id NULL) mà (title, grade_type) khớp đúng một cột còn sống thì vào CÙNG nhóm với cột đó
//     (không cộng thêm lần nữa cạnh điểm gắn cột), dùng weight của cột nhưng max_score của chính nó (điểm được
//     chấm theo thang lúc nhập). Điểm rời không khớp cột nào nhóm theo (grade_type, title), dùng max_score và
//     weight lưu trên dòng điểm (mặc định 1.0). Mọi nhóm đều lấy điểm mới nhất.
//   - grade_type chỉ là nhãn, không ảnh hưởng trọng số: hai cột cùng loại "midterm" vẫn mỗi cột một trọng số riêng.
//   - Trung bình = Σ(điểm/max × 10 × weight) / Σ weight trên các cột học viên đã có điểm; cột weight <= 0 bị bỏ qua.
//   - Học viên đang học mà chưa có điểm tính được: status "incomplete", không xếp hạng.

import (
	"context"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

type gradeContribution struct {
	grade  model.Grade
	max    decimal.Decimal
	weight decimal.Decimal
}

// latestContributionPerColumn chọn một điểm mỗi cột (hoặc mỗi nhóm điểm rời) kèm max/weight hiệu lực.
func latestContributionPerColumn(gs []model.Grade, liveCols map[uuid.UUID]model.GradeColumn) []gradeContribution {
	// (grade_type, title) -> cột còn sống duy nhất có cùng loại + tên; trùng nhiều cột thì không nối.
	byNameType := make(map[string]*model.GradeColumn, len(liveCols))
	ambiguous := make(map[string]bool)
	for id := range liveCols {
		col := liveCols[id]
		k := string(col.GradeType) + "\x00" + col.Name
		if byNameType[k] != nil {
			ambiguous[k] = true
		}
		byNameType[k] = &col
	}
	picked := make(map[string]gradeContribution)
	for _, g := range gs {
		var key string
		c := gradeContribution{grade: g, max: g.MaxScore, weight: g.Weight}
		if g.ColumnID != nil {
			col, ok := liveCols[*g.ColumnID]
			if !ok {
				continue // cột đã xoá: không còn thuộc cấu trúc điểm của lớp
			}
			key, c.max, c.weight = "col:"+g.ColumnID.String(), col.MaxScore, col.Weight
		} else if k := string(g.GradeType) + "\x00" + g.Title; byNameType[k] != nil && !ambiguous[k] {
			key, c.weight = "col:"+byNameType[k].ID.String(), byNameType[k].Weight
		} else {
			key = "legacy:" + k
		}
		prev, seen := picked[key]
		if !seen || g.GradedAt.After(prev.grade.GradedAt) ||
			(g.GradedAt.Equal(prev.grade.GradedAt) && g.CreatedAt.After(prev.grade.CreatedAt)) {
			picked[key] = c
		}
	}
	out := make([]gradeContribution, 0, len(picked))
	for _, c := range picked {
		out = append(out, c)
	}
	return out
}

// weightedAverageOn10 trả trung bình có trọng số thang 10 và số cột đã tính.
func weightedAverageOn10(contribs []gradeContribution) (decimal.Decimal, int) {
	ten := decimal.NewFromInt(10)
	totalWeight, weightedSum, counted := decimal.Zero, decimal.Zero, 0
	for _, c := range contribs {
		if !c.max.IsPositive() || !c.weight.IsPositive() {
			continue
		}
		weightedSum = weightedSum.Add(c.grade.Score.Div(c.max).Mul(ten).Mul(c.weight))
		totalWeight = totalWeight.Add(c.weight)
		counted++
	}
	if counted == 0 {
		return decimal.Zero, 0
	}
	return weightedSum.Div(totalWeight).Round(2), counted
}

func (s *GradeService) CalculateFinalGrades(ctx context.Context, classID, actorUserID uuid.UUID) ([]dto.FinalGradeResponseDTO, error) {
	if err := s.requireGradeWritable(ctx, classID, actorUserID); err != nil {
		return nil, err
	}
	columns, err := s.repo.GetGradeColumnsByClassID(ctx, classID)
	if err != nil {
		return nil, err
	}
	grades, err := s.repo.GetGradesByClassID(ctx, classID)
	if err != nil {
		return nil, err
	}
	members, err := s.repo.GetActiveClassStudents(ctx, classID)
	if err != nil {
		return nil, err
	}

	liveCols := make(map[uuid.UUID]model.GradeColumn, len(columns))
	for _, c := range columns {
		liveCols[c.ID] = c
	}
	studentGrades := make(map[uuid.UUID][]model.Grade)
	for _, m := range members {
		studentGrades[m.ID] = nil // học viên chưa có điểm vẫn có dòng tổng kết (incomplete)
	}
	for _, g := range grades {
		studentGrades[g.StudentID] = append(studentGrades[g.StudentID], g)
	}

	type studentAvg struct {
		studentID uuid.UUID
		avg       decimal.Decimal
		counted   int
	}
	avgs := make([]studentAvg, 0, len(studentGrades))
	for studentID, gs := range studentGrades {
		avg, counted := weightedAverageOn10(latestContributionPerColumn(gs, liveCols))
		avgs = append(avgs, studentAvg{studentID: studentID, avg: avg, counted: counted})
	}
	// Học viên có điểm xếp trước theo trung bình giảm dần; incomplete xếp sau. Hoà thì theo id cho ổn định.
	sort.Slice(avgs, func(i, j int) bool {
		if (avgs[i].counted > 0) != (avgs[j].counted > 0) {
			return avgs[i].counted > 0
		}
		if !avgs[i].avg.Equal(avgs[j].avg) {
			return avgs[i].avg.GreaterThan(avgs[j].avg)
		}
		return avgs[i].studentID.String() < avgs[j].studentID.String()
	})

	results := make([]dto.FinalGradeResponseDTO, 0, len(avgs))
	now := time.Now()
	for i, sa := range avgs {
		fg := &model.FinalGrade{StudentID: sa.studentID, ClassID: classID, WeightedAverage: sa.avg, Status: "incomplete", CalculatedAt: now}
		if sa.counted > 0 {
			letter, gpa, rank := s.calculateLetterGrade(sa.avg), s.calculateGPA(sa.avg), i+1
			fg.LetterGrade, fg.GPA, fg.Rank = &letter, &gpa, &rank
			fg.Status = "failed"
			if sa.avg.GreaterThanOrEqual(decimal.NewFromFloat(4.0)) {
				fg.Status = "passed"
			}
		}
		if err := s.repo.UpsertFinalGrade(ctx, fg); err != nil {
			return nil, err
		}
		if loaded, _ := s.repo.GetFinalGradeByStudentAndClass(ctx, sa.studentID, classID); loaded != nil {
			results = append(results, *s.mapFinalGradeToDTO(loaded))
		}
	}

	s.invalidateGradeCache(ctx, classID)
	return results, nil
}

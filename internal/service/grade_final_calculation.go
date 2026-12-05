package service

// grade_final_calculation.go: tính và chốt điểm tổng kết.
//
// Quy tắc tính (thang 10; mỗi "thành phần" là một cột hoặc nhóm "khác"):
//   - Mỗi học viên, mỗi cột tính ĐÚNG MỘT điểm: điểm mới nhất (graded_at) trong cột. Điểm gắn cột (column_id) dùng
//     max_score và weight HIỆN TẠI của cột. Điểm rời (column_id NULL) có (title, grade_type) khớp đúng một cột còn
//     sống thì thuộc cột đó (dùng weight của cột, max_score của chính nó vì được chấm theo thang lúc nhập).
//   - Lớp CÓ cột: điểm rời không khớp cột nào (vd điểm bài tập chấm từ web) gộp thành MỘT thành phần ngầm "khác":
//     trung bình đều của các điểm đó (mỗi (grade_type, title) lấy điểm mới nhất), trọng số
//     max(0, 1 − Σ weight các cột còn sống). Tổng weight cột >= 1 thì nhóm "khác" không được tính. Điểm gắn cột
//     đã bị xoá (dữ liệu cũ; giờ không xoá được cột còn điểm) cũng vào nhóm "khác".
//   - Lớp KHÔNG có cột: trung bình đều của mọi điểm (mỗi (grade_type, title) lấy điểm mới nhất); weight lưu trên
//     dòng điểm không dùng.
//   - Trung bình = Σ(điểm/max × 10 × weight) / Σ weight trên các thành phần học viên có điểm (weight > 0).
//   - grade_type chỉ là nhãn, không ảnh hưởng trọng số: hai cột cùng loại "midterm" vẫn mỗi cột một trọng số riêng.
//   - Học viên đang học mà không có thành phần nào tính được: status "incomplete", không xếp hạng.
//   - Chỉ học viên ĐANG học (student_classes active) có dòng tổng kết và hạng. Người đã rời lớp mà còn điểm: không
//     tạo/cập nhật dòng, không chiếm hạng; dòng cũ (nếu có) giữ nguyên dữ liệu, chỉ bỏ rank, và không bị chốt.
//   - letter_grade/gpa giảng viên sửa tay (cờ *_overridden) được giữ khi tính lại/chốt. Hạng và status vẫn theo
//     trung bình TÍNH từ điểm: điểm chữ/GPA sửa tay là kết luận của giảng viên, không phải số để so giữa học viên
//     (GPA thang 4 gom nhiều mức trung bình về cùng một số, xếp theo đó sẽ hoà hàng loạt).
//
// Tính và chốt đều chạy trong transaction khoá lớp (inGradeWriteTx); chốt TÍNH LẠI rồi đóng dấu trong cùng
// transaction nên không chốt số cũ, và học viên vào lớp sau lần tính trước cũng có dòng.

import (
	"context"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

var gradeScaleTen = decimal.NewFromInt(10)

type latestGrade struct {
	grade model.Grade
	max   decimal.Decimal
}

func keepLatest(m map[string]latestGrade, key string, g model.Grade, max decimal.Decimal) {
	prev, seen := m[key]
	if !seen || g.GradedAt.After(prev.grade.GradedAt) ||
		(g.GradedAt.Equal(prev.grade.GradedAt) && g.CreatedAt.After(prev.grade.CreatedAt)) {
		m[key] = latestGrade{grade: g, max: max}
	}
}

func normalizedOn10(l latestGrade) (decimal.Decimal, bool) {
	if !l.max.IsPositive() {
		return decimal.Zero, false
	}
	return l.grade.Score.Div(l.max).Mul(gradeScaleTen), true
}

// studentWeightedAverage trả trung bình thang 10 và số thành phần đã tính, theo quy tắc ở đầu file.
func studentWeightedAverage(gs []model.Grade, liveCols map[uuid.UUID]model.GradeColumn) (decimal.Decimal, int) {
	byNameType := make(map[string]uuid.UUID, len(liveCols))
	ambiguous := make(map[string]bool)
	colWeightSum := decimal.Zero
	for id, col := range liveCols {
		k := string(col.GradeType) + "\x00" + col.Name
		if _, dup := byNameType[k]; dup {
			ambiguous[k] = true
		}
		byNameType[k] = id
		if col.Weight.IsPositive() {
			colWeightSum = colWeightSum.Add(col.Weight)
		}
	}

	perColumn := make(map[string]latestGrade) // key = column id
	colWeight := make(map[string]decimal.Decimal)
	other := make(map[string]latestGrade) // key = grade_type + title
	for _, g := range gs {
		if g.ColumnID != nil {
			if col, ok := liveCols[*g.ColumnID]; ok {
				keepLatest(perColumn, g.ColumnID.String(), g, col.MaxScore)
				colWeight[g.ColumnID.String()] = col.Weight
				continue
			}
		}
		k := string(g.GradeType) + "\x00" + g.Title
		if id, ok := byNameType[k]; ok && !ambiguous[k] && g.ColumnID == nil {
			keepLatest(perColumn, id.String(), g, g.MaxScore)
			colWeight[id.String()] = liveCols[id].Weight
			continue
		}
		keepLatest(other, k, g, g.MaxScore)
	}

	weightedSum, totalWeight, counted := decimal.Zero, decimal.Zero, 0
	add := func(score, weight decimal.Decimal) {
		weightedSum = weightedSum.Add(score.Mul(weight))
		totalWeight = totalWeight.Add(weight)
		counted++
	}
	for key, l := range perColumn {
		w := colWeight[key]
		if score, ok := normalizedOn10(l); ok && w.IsPositive() {
			add(score, w)
		}
	}
	otherWeight := decimal.NewFromInt(1).Sub(colWeightSum)
	if len(liveCols) == 0 {
		otherWeight = decimal.NewFromInt(1)
	}
	if len(other) > 0 && otherWeight.IsPositive() {
		sum, n := decimal.Zero, 0
		for _, l := range other {
			if score, ok := normalizedOn10(l); ok {
				sum, n = sum.Add(score), n+1
			}
		}
		if n > 0 {
			add(sum.Div(decimal.NewFromInt(int64(n))), otherWeight)
		}
	}
	if counted == 0 || !totalWeight.IsPositive() {
		return decimal.Zero, 0
	}
	return weightedSum.Div(totalWeight).Round(2), counted
}

// recalculateFinalGrades tính và ghi (upsert) điểm tổng kết của cả lớp bằng repository r (đang trong transaction
// khoá lớp). Trả số học viên có điểm tính được.
func (s *GradeService) recalculateFinalGrades(ctx context.Context, r repository.GradeRepositoryInterface, classID uuid.UUID) ([]dto.FinalGradeResponseDTO, int, error) {
	columns, err := r.GetGradeColumnsByClassID(ctx, classID)
	if err != nil {
		return nil, 0, err
	}
	grades, err := r.GetGradesByClassID(ctx, classID)
	if err != nil {
		return nil, 0, err
	}
	members, err := r.GetActiveClassStudents(ctx, classID)
	if err != nil {
		return nil, 0, err
	}
	liveCols := make(map[uuid.UUID]model.GradeColumn, len(columns))
	for _, c := range columns {
		liveCols[c.ID] = c
	}
	existing, err := r.GetFinalGradesByClassID(ctx, classID)
	if err != nil {
		return nil, 0, err
	}
	existingByStudent := make(map[uuid.UUID]*model.FinalGrade, len(existing))
	for i := range existing {
		existingByStudent[existing[i].StudentID] = &existing[i]
	}
	studentGrades := make(map[uuid.UUID][]model.Grade, len(members))
	memberByID := make(map[uuid.UUID]model.User, len(members))
	for _, m := range members {
		studentGrades[m.ID] = nil // học viên chưa có điểm vẫn có dòng tổng kết (incomplete)
		memberByID[m.ID] = m
	}
	for _, g := range grades {
		// Điểm của người đã rời lớp không vào tổng kết: trước đây họ vẫn có dòng và chiếm hạng, đẩy hạng người khác.
		if _, isMember := studentGrades[g.StudentID]; isMember {
			studentGrades[g.StudentID] = append(studentGrades[g.StudentID], g)
		}
	}

	type studentAvg struct {
		studentID uuid.UUID
		avg       decimal.Decimal
		counted   int
	}
	avgs := make([]studentAvg, 0, len(studentGrades))
	for studentID, gs := range studentGrades {
		avg, counted := studentWeightedAverage(gs, liveCols)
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
	graded, now := 0, time.Now()
	for i, sa := range avgs {
		fg := &model.FinalGrade{StudentID: sa.studentID, ClassID: classID, WeightedAverage: sa.avg, Status: "incomplete", CalculatedAt: now}
		if sa.counted > 0 {
			graded++
			letter, gpa, rank := s.calculateLetterGrade(sa.avg), s.calculateGPA(sa.avg), i+1
			fg.LetterGrade, fg.GPA, fg.Rank = &letter, &gpa, &rank
			fg.Status = "failed"
			if sa.avg.GreaterThanOrEqual(decimal.NewFromFloat(4.0)) {
				fg.Status = "passed"
			}
		}
		// Giữ giá trị giảng viên sửa tay; trước đây chốt (tính lại rồi upsert) ghi đè mất.
		if prev := existingByStudent[sa.studentID]; prev != nil {
			if prev.LetterGradeOverridden {
				fg.LetterGrade = prev.LetterGrade
			}
			if prev.GPAOverridden {
				fg.GPA = prev.GPA
			}
		}
		if err := r.UpsertFinalGrade(ctx, fg); err != nil {
			return nil, 0, err
		}
		loaded, err := r.GetFinalGradeByStudentAndClass(ctx, sa.studentID, classID)
		if err != nil {
			return nil, 0, err
		}
		if loaded != nil {
			loaded.Student = memberByID[sa.studentID] // để student_name có giá trị như GET /final-grades
			results = append(results, *s.mapFinalGradeToDTO(loaded))
		}
	}
	if err := r.ClearFinalGradeRanksOfDepartedStudents(ctx, classID); err != nil {
		return nil, 0, err
	}
	return results, graded, nil
}

func (s *GradeService) CalculateFinalGrades(ctx context.Context, classID, actorUserID uuid.UUID) ([]dto.FinalGradeResponseDTO, error) {
	var results []dto.FinalGradeResponseDTO
	err := s.inGradeWriteTx(ctx, classID, actorUserID, func(r repository.GradeRepositoryInterface) error {
		var err error
		results, _, err = s.recalculateFinalGrades(ctx, r, classID)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.invalidateGradeCache(ctx, classID)
	return results, nil
}

// FinalizeFinalGrades tính lại rồi chốt trong cùng transaction khoá lớp. Lớp chưa học viên nào có điểm tính được thì
// từ chối (409 NO_GRADES_TO_FINALIZE). Không có đường mở khoá. Đóng sổ cũng chốt (is_final) mọi điểm còn nháp của học viên
// đang học lớp, rồi báo học viên/phụ huynh đúng một lần cho mỗi điểm vừa chốt.
func (s *GradeService) FinalizeFinalGrades(ctx context.Context, classID, userID uuid.UUID) error {
	var published []model.Grade
	err := s.inGradeWriteTx(ctx, classID, userID, func(r repository.GradeRepositoryInterface) error {
		_, graded, err := s.recalculateFinalGrades(ctx, r, classID)
		if err != nil {
			return err
		}
		if graded == 0 {
			return ErrNoGradesToFinalize
		}
		if err := r.FinalizeFinalGrades(ctx, classID, userID); err != nil {
			return err
		}
		published, err = r.FinalizeClassGrades(ctx, classID)
		return err
	})
	if err != nil {
		return err
	}
	s.invalidateGradeCache(ctx, classID)
	s.notifyGradesPublished(ctx, published)
	return nil
}

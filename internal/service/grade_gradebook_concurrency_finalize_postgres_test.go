package service

// Sổ điểm theo cột, phần chịu tải và chốt điểm (Postgres thật, schema tạm riêng):
//   - ghi song song cùng (học viên, cột) chỉ để lại MỘT dòng (khoá lớp + uq_grades_student_column);
//   - POST bulk ghi đè điểm đang có của cột thay vì tạo dòng thứ hai;
//   - chốt điểm tính lại trước khi đóng dấu, và từ chối khi chưa ai có điểm;
//   - điểm rời (vd điểm bài tập chấm từ web) không lấn trọng số của cột;
//   - không xoá được cột đang có điểm.

import (
	"errors"
	"sync"
	"testing"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func countGradesInColumn(t *testing.T, g *gradebookEnv, columnID string) int64 {
	t.Helper()
	var n int64
	if err := g.f.db.Model(&model.Grade{}).Where("column_id = ?", columnID).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

func TestGradeCreate_ParallelSameStudentColumnLeavesOneRow(t *testing.T) {
	g := newGradebookEnv(t)
	col := g.column(t, "Giữa kỳ", "midterm", 1, 10)

	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = g.gs.CreateGrade(g.ctx, g.class.ID, g.teacher, dto.CreateGradeDTO{StudentID: g.student.ID.String(), ColumnID: col.ID.String(), Score: gradeF64(float64(i))})
		}(i)
	}
	wg.Wait()
	ok, dup := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ErrGradeAlreadyInColumn):
			dup++
		default:
			t.Errorf("lỗi lạ: %v", err)
		}
	}
	if ok != 1 || dup != workers-1 {
		t.Fatalf("%d tạo thành công, %d bị 409; muốn 1 và %d", ok, dup, workers-1)
	}
	if n := countGradesInColumn(t, g, col.ID.String()); n != 1 {
		t.Fatalf("%d dòng điểm trong cột sau %d lần tạo song song, muốn 1", n, workers)
	}

	// Bulk song song cùng (học viên, cột): upsert, vẫn một dòng, điểm là của một trong các lần lưu.
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = g.gs.BulkCreateGrades(g.ctx, g.class.ID, g.teacher, dto.BulkCreateGradesDTO{Grades: []dto.CreateGradeDTO{{StudentID: g.student.ID.String(), ColumnID: col.ID.String(), Score: gradeF64(float64(i + 1))}}})
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("bulk %d: %v", i, err)
		}
	}
	if n := countGradesInColumn(t, g, col.ID.String()); n != 1 {
		t.Fatalf("%d dòng điểm trong cột sau %d lần lưu bulk song song, muốn 1", n, workers)
	}
}

func TestGradeBulk_UpsertsExistingColumnGrade(t *testing.T) {
	g := newGradebookEnv(t)
	col := g.column(t, "Giữa kỳ", "midterm", 1, 10)
	first, err := g.gs.CreateGrade(g.ctx, g.class.ID, g.teacher, dto.CreateGradeDTO{StudentID: g.student.ID.String(), ColumnID: col.ID.String(), Score: gradeF64(4), Feedback: "giữ lại"})
	if err != nil {
		t.Fatal(err)
	}
	// Client cũ lưu lại cả bảng theo title + grade_type: ghi đè điểm đang có.
	out, err := g.gs.BulkCreateGrades(g.ctx, g.class.ID, g.teacher, dto.BulkCreateGradesDTO{Grades: []dto.CreateGradeDTO{{StudentID: g.student.ID.String(), GradeType: "midterm", Title: "Giữa kỳ", Score: gradeF64(9), MaxScore: 10}}})
	if err != nil {
		t.Fatalf("bulk lưu lại: %v", err)
	}
	if len(out) != 1 || out[0].ID != first.ID || out[0].Score.String() != "9" || out[0].Feedback == nil || *out[0].Feedback != "giữ lại" {
		t.Fatalf("bulk phải ghi đè dòng %s (giữ feedback cũ khi không gửi): %+v", first.ID, out)
	}
	if n := countGradesInColumn(t, g, col.ID.String()); n != 1 {
		t.Fatalf("%d dòng sau khi lưu lại, muốn 1", n)
	}
	// Hai dòng cùng (học viên, cột) trong MỘT lô vẫn là lỗi.
	if _, err := g.gs.BulkCreateGrades(g.ctx, g.class.ID, g.teacher, dto.BulkCreateGradesDTO{Grades: []dto.CreateGradeDTO{
		{StudentID: g.student.ID.String(), ColumnID: col.ID.String(), Score: gradeF64(1)},
		{StudentID: g.student.ID.String(), ColumnID: col.ID.String(), Score: gradeF64(2)},
	}}); !errors.Is(err, ErrGradeAlreadyInColumn) {
		t.Fatalf("trùng trong lô: err=%v, muốn ErrGradeAlreadyInColumn", err)
	}
}

func TestGradeFinal_LooseGradesFormOtherBucketWeightedByRemainder(t *testing.T) {
	g := newGradebookEnv(t)
	mid := g.column(t, "Giữa kỳ", "midterm", 0.3, 10)
	fin := g.column(t, "Cuối kỳ", "final", 0.7, 10)
	for _, c := range []dto.GradeColumnResponseDTO{mid, fin} {
		if _, err := g.gs.CreateGrade(g.ctx, g.class.ID, g.teacher, dto.CreateGradeDTO{StudentID: g.student.ID.String(), ColumnID: c.ID.String(), Score: gradeF64(9)}); err != nil {
			t.Fatal(err)
		}
	}
	// Ba điểm bài tập chấm từ web (không cột, weight mặc định 1.0), 2/10.
	for _, title := range []string{"Bài tập: A", "Bài tập: B", "Bài tập: C"} {
		if _, err := g.gs.CreateGrade(g.ctx, g.class.ID, g.teacher, dto.CreateGradeDTO{StudentID: g.student.ID.String(), GradeType: "assignment", Title: title, Score: gradeF64(2), MaxScore: 10}); err != nil {
			t.Fatal(err)
		}
	}
	// Tổng weight cột = 1 -> nhóm "khác" weight 0: tổng kết = 9 (trước đây 3.75 "failed").
	if fg := g.finalOf(t, g.student.ID); fg.WeightedAverage.String() != "9" || fg.Status != "passed" {
		t.Fatalf("cột 0.3/0.7 điểm 9,9 + 3 bài 2/10: %s %s, muốn 9 passed", fg.WeightedAverage, fg.Status)
	}
	// Hạ cuối kỳ xuống 0.5 -> nhóm "khác" weight 0.2: (9*0.3 + 9*0.5 + 2*0.2) / 1 = 7.6.
	half := 0.5
	if _, err := g.gs.UpdateGradeColumn(g.ctx, g.class.ID, fin.ID, g.teacher, dto.UpdateGradeColumnDTO{Weight: &half}); err != nil {
		t.Fatal(err)
	}
	if fg := g.finalOf(t, g.student.ID); fg.WeightedAverage.String() != "7.6" {
		t.Fatalf("nhóm khác weight 0.2: %s, muốn 7.6", fg.WeightedAverage)
	}
}

func TestGradeFinal_ClassWithoutColumnsUsesEqualAverage(t *testing.T) {
	g := newGradebookEnv(t)
	for _, c := range []struct {
		title         string
		score, weight float64
	}{{"Bài 1", 8, 0.1}, {"Bài 2", 6, 0.5}} {
		if _, err := g.gs.CreateGrade(g.ctx, g.class.ID, g.teacher, dto.CreateGradeDTO{StudentID: g.student.ID.String(), GradeType: "assignment", Title: c.title, Score: gradeF64(c.score), MaxScore: 10, Weight: c.weight}); err != nil {
			t.Fatal(err)
		}
	}
	if fg := g.finalOf(t, g.student.ID); fg.WeightedAverage.String() != "7" {
		t.Fatalf("lớp không cột: %s, muốn 7 (trung bình đều)", fg.WeightedAverage)
	}
}

func TestGradeFinalize_RecalculatesAndRejectsEmptyClass(t *testing.T) {
	g := newGradebookEnv(t)
	col := g.column(t, "Giữa kỳ", "midterm", 1, 10)
	if err := g.gs.FinalizeFinalGrades(g.ctx, g.class.ID, g.teacher); !errors.Is(err, ErrNoGradesToFinalize) {
		t.Fatalf("chốt lớp chưa có điểm: err=%v, muốn ErrNoGradesToFinalize", err)
	}
	gr, err := g.gs.CreateGrade(g.ctx, g.class.ID, g.teacher, dto.CreateGradeDTO{StudentID: g.student.ID.String(), ColumnID: col.ID.String(), Score: gradeF64(3)})
	if err != nil {
		t.Fatalf("lớp chưa chốt phải còn ghi được: %v", err)
	}
	if _, err := g.gs.CalculateFinalGrades(g.ctx, g.class.ID, g.teacher); err != nil {
		t.Fatal(err)
	}
	// Sửa điểm SAU lần tính rồi chốt luôn: số chốt phải là số mới, không phải 3.
	eight := 8.0
	if _, err := g.gs.UpdateGrade(g.ctx, gr.ID, g.teacher, dto.UpdateGradeDTO{Score: &eight}); err != nil {
		t.Fatal(err)
	}
	late := g.enroll(t, "late", "active") // vào lớp sau lần tính
	if err := g.gs.FinalizeFinalGrades(g.ctx, g.class.ID, g.teacher); err != nil {
		t.Fatal(err)
	}
	fgs, err := g.gs.GetFinalGrades(g.ctx, g.class.ID, g.teacher)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for _, fg := range fgs {
		if fg.FinalizedAt == nil {
			t.Errorf("dòng %s chưa chốt", fg.StudentID)
		}
		seen[fg.StudentID.String()] = fg.WeightedAverage.String() + " " + fg.Status
	}
	if seen[g.student.ID.String()] != "8 passed" || seen[late.ID.String()] != "0 incomplete" {
		t.Fatalf("tổng kết đã chốt: %v, muốn học viên 8 passed và người vào sau incomplete", seen)
	}
}

func TestGradeColumnDelete_BlockedWhileColumnHasGrades(t *testing.T) {
	g := newGradebookEnv(t)
	col := g.column(t, "15 phút", "quiz", 0.2, 10)
	gr, err := g.gs.CreateGrade(g.ctx, g.class.ID, g.teacher, dto.CreateGradeDTO{StudentID: g.student.ID.String(), ColumnID: col.ID.String(), Score: gradeF64(7)})
	if err != nil {
		t.Fatal(err)
	}
	if err := g.gs.DeleteGradeColumn(g.ctx, g.class.ID, col.ID, g.teacher); !errors.Is(err, ErrGradeColumnDeleteHasGrades) {
		t.Fatalf("xoá cột còn điểm: err=%v, muốn ErrGradeColumnDeleteHasGrades", err)
	}
	if err := g.gs.DeleteGrade(g.ctx, gr.ID, g.teacher); err != nil {
		t.Fatal(err)
	}
	if err := g.gs.DeleteGradeColumn(g.ctx, g.class.ID, col.ID, g.teacher); err != nil {
		t.Fatalf("xoá cột đã hết điểm: %v", err)
	}
}

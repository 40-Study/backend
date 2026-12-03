package service

// Chốt điểm tổng kết (Postgres thật, schema tạm riêng):
//   - điểm chữ/GPA giảng viên sửa tay được giữ khi tính lại và chốt; trung bình, status, hạng vẫn theo điểm;
//   - gửi null bỏ sửa tay, quay về giá trị tính;
//   - người đã rời lớp không có dòng tổng kết mới, không chiếm hạng; dòng cũ giữ dữ liệu, bỏ hạng, không bị chốt.

import (
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func (g *gradebookEnv) finalRow(t *testing.T, studentID uuid.UUID) *model.FinalGrade {
	t.Helper()
	var rows []model.FinalGrade
	if err := g.f.db.Where("class_id = ? AND student_id = ?", g.class.ID, studentID).Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 {
		return nil
	}
	return &rows[0]
}

func (g *gradebookEnv) leaveClass(t *testing.T, studentID uuid.UUID) {
	t.Helper()
	if err := g.f.db.Model(&model.StudentClass{}).Where("student_id = ? AND class_id = ?", studentID, g.class.ID).Update("status", "dropped").Error; err != nil {
		t.Fatal(err)
	}
}

func TestGradeFinalize_GiuDiemChuVaGPASuaTay(t *testing.T) {
	g := newGradebookEnv(t)
	col := g.column(t, "Cuối kỳ", "final", 1, 10)
	gr, err := g.gs.CreateGrade(g.ctx, g.class.ID, g.teacher, dto.CreateGradeDTO{StudentID: g.student.ID.String(), ColumnID: col.ID.String(), Score: gradeF64(7)})
	if err != nil {
		t.Fatal(err)
	}
	before := g.finalOf(t, g.student.ID)
	if before.LetterGrade == nil || *before.LetterGrade != "B" || before.LetterGradeOverridden || before.GPAOverridden {
		t.Fatalf("tính từ 7: %+v, muốn B, chưa sửa tay", before)
	}

	letter := "A"
	out, err := g.gs.UpdateFinalGrade(g.ctx, g.class.ID, before.ID, g.teacher, dto.UpdateFinalGradeDTO{LetterGrade: &letter, GPA: gradeF64(3.5)})
	if err != nil {
		t.Fatal(err)
	}
	if !out.LetterGradeOverridden || !out.GPAOverridden || *out.LetterGrade != "A" || out.GPA.String() != "3.5" {
		t.Fatalf("PUT trả %+v, muốn A/3.5 và hai cờ sửa tay", out)
	}

	// Điểm đổi sau khi sửa tay: trung bình/hạng/status cập nhật, điểm chữ/GPA sửa tay giữ nguyên qua tính lại.
	eight := 8.0
	if _, err := g.gs.UpdateGrade(g.ctx, gr.ID, g.teacher, dto.UpdateGradeDTO{Score: &eight}); err != nil {
		t.Fatal(err)
	}
	if fg := g.finalOf(t, g.student.ID); fg.WeightedAverage.String() != "8" || *fg.LetterGrade != "A" || fg.GPA.String() != "3.5" || !fg.LetterGradeOverridden {
		t.Fatalf("tính lại sau sửa tay: avg=%s letter=%v gpa=%v, muốn 8 / A / 3.5", fg.WeightedAverage, *fg.LetterGrade, fg.GPA)
	}

	// Bỏ sửa tay điểm chữ (null): quay về giá trị tính từ 8 (B+); GPA vẫn sửa tay.
	out, err = g.gs.UpdateFinalGrade(g.ctx, g.class.ID, before.ID, g.teacher, dto.UpdateFinalGradeDTO{LetterGradeCleared: true})
	if err != nil {
		t.Fatal(err)
	}
	if out.LetterGradeOverridden || out.LetterGrade == nil || *out.LetterGrade != "B+" || !out.GPAOverridden || out.GPA.String() != "3.5" {
		t.Fatalf("bỏ sửa tay điểm chữ: %+v, muốn B+ (tính), GPA 3.5 vẫn sửa tay", out)
	}

	if err := g.gs.FinalizeFinalGrades(g.ctx, g.class.ID, g.teacher); err != nil {
		t.Fatal(err)
	}
	fgs, err := g.gs.GetFinalGrades(g.ctx, g.class.ID, g.teacher)
	if err != nil {
		t.Fatal(err)
	}
	if len(fgs) != 1 {
		t.Fatalf("%d dòng tổng kết, muốn 1", len(fgs))
	}
	fg := fgs[0]
	if fg.FinalizedAt == nil || *fg.LetterGrade != "B+" || fg.GPA.String() != "3.5" || !fg.GPAOverridden || fg.LetterGradeOverridden ||
		fg.Rank == nil || *fg.Rank != 1 || fg.Status != "passed" || fg.WeightedAverage.String() != "8" {
		t.Fatalf("sau chốt: %+v, muốn đã chốt, B+ (tính), GPA 3.5 (sửa tay), hạng 1, passed, 8", fg)
	}
}

func TestGradeFinalize_NguoiDaRoiLopKhongCoTongKetVaKhongChiemHang(t *testing.T) {
	g := newGradebookEnv(t)
	col := g.column(t, "Cuối kỳ", "final", 1, 10)
	leftEarly := g.enroll(t, "left-early", "active") // rời lớp trước lần tính đầu: chưa từng có dòng tổng kết
	leftLate := g.enroll(t, "left-late", "active")   // rời lớp sau khi đã có dòng tổng kết (hạng 1)
	for _, sc := range []struct {
		id    uuid.UUID
		score float64
	}{{g.student.ID, 7}, {leftEarly.ID, 10}, {leftLate.ID, 9}} {
		if _, err := g.gs.CreateGrade(g.ctx, g.class.ID, g.teacher, dto.CreateGradeDTO{StudentID: sc.id.String(), ColumnID: col.ID.String(), Score: gradeF64(sc.score)}); err != nil {
			t.Fatal(err)
		}
	}
	g.leaveClass(t, leftEarly.ID)

	late := g.finalOf(t, leftLate.ID)
	if late.Rank == nil || *late.Rank != 1 {
		t.Fatalf("người 9 điểm còn học: hạng %v, muốn 1 (người đã rời 10 điểm không chiếm hạng)", late.Rank)
	}
	note := "giữ ghi chú"
	if _, err := g.gs.UpdateFinalGrade(g.ctx, g.class.ID, late.ID, g.teacher, dto.UpdateFinalGradeDTO{Notes: &note}); err != nil {
		t.Fatal(err)
	}
	g.leaveClass(t, leftLate.ID)

	fgs, err := g.gs.CalculateFinalGrades(g.ctx, g.class.ID, g.teacher)
	if err != nil {
		t.Fatal(err)
	}
	if len(fgs) != 1 || fgs[0].StudentID != g.student.ID || fgs[0].Rank == nil || *fgs[0].Rank != 1 || fgs[0].StudentName == "" {
		t.Fatalf("tính lại sau khi hai người rời lớp: %+v, muốn chỉ học viên còn học, hạng 1, có tên", fgs)
	}
	if row := g.finalRow(t, leftEarly.ID); row != nil {
		t.Fatalf("người rời lớp trước lần tính đầu vẫn có dòng tổng kết: %+v", row)
	}

	if err := g.gs.FinalizeFinalGrades(g.ctx, g.class.ID, g.teacher); err != nil {
		t.Fatal(err)
	}
	// Dòng cũ của người rời lớp sau: không xoá, giữ điểm và ghi chú, bỏ hạng, không bị chốt.
	row := g.finalRow(t, leftLate.ID)
	if row == nil || row.Rank != nil || row.FinalizedAt != nil || row.Notes == nil || *row.Notes != note || row.WeightedAverage.String() != "9" {
		t.Fatalf("dòng cũ của người đã rời: %+v, muốn còn dòng, giữ 9 + ghi chú, rank NULL, chưa chốt", row)
	}
	fgs, err = g.gs.GetFinalGrades(g.ctx, g.class.ID, g.teacher)
	if err != nil {
		t.Fatal(err)
	}
	if len(fgs) != 1 || fgs[0].StudentID != g.student.ID || fgs[0].FinalizedAt == nil || *fgs[0].Rank != 1 {
		t.Fatalf("GET sau chốt: %+v, muốn chỉ học viên còn học, đã chốt, hạng 1", fgs)
	}
}

func TestGradeFinal_NguoiRoiLopRoiQuayLaiDuocXepHangLaiVaGiuSuaTay(t *testing.T) {
	g := newGradebookEnv(t)
	col := g.column(t, "Cuối kỳ", "final", 1, 10)
	back := g.enroll(t, "back", "active")
	for _, sc := range []struct {
		id    uuid.UUID
		score float64
	}{{g.student.ID, 7}, {back.ID, 9}} {
		if _, err := g.gs.CreateGrade(g.ctx, g.class.ID, g.teacher, dto.CreateGradeDTO{StudentID: sc.id.String(), ColumnID: col.ID.String(), Score: gradeF64(sc.score)}); err != nil {
			t.Fatal(err)
		}
	}
	fg := g.finalOf(t, back.ID)
	letter := "A+"
	if _, err := g.gs.UpdateFinalGrade(g.ctx, g.class.ID, fg.ID, g.teacher, dto.UpdateFinalGradeDTO{LetterGrade: &letter, GPA: gradeF64(4)}); err != nil {
		t.Fatal(err)
	}

	g.leaveClass(t, back.ID)
	if stay := g.finalOf(t, g.student.ID); stay.Rank == nil || *stay.Rank != 1 {
		t.Fatalf("khi người 9 điểm đã rời: hạng %v, muốn 1", stay.Rank)
	}
	if row := g.finalRow(t, back.ID); row == nil || row.Rank != nil || !row.LetterGradeOverridden {
		t.Fatalf("dòng của người đã rời: %+v, muốn còn dòng, rank NULL, giữ cờ sửa tay", row)
	}

	// Quay lại lớp: được tính và xếp hạng lại, vẫn giữ điểm chữ/GPA sửa tay; người kia lùi về hạng 2.
	if err := g.f.db.Model(&model.StudentClass{}).Where("student_id = ? AND class_id = ?", back.ID, g.class.ID).Update("status", "active").Error; err != nil {
		t.Fatal(err)
	}
	again := g.finalOf(t, back.ID)
	if again.ID != fg.ID || again.Rank == nil || *again.Rank != 1 || again.LetterGrade == nil || *again.LetterGrade != "A+" ||
		again.GPA == nil || again.GPA.String() != "4" || !again.LetterGradeOverridden || !again.GPAOverridden {
		t.Fatalf("quay lại lớp: %+v, muốn cùng dòng %s, hạng 1, A+/4 sửa tay", again, fg.ID)
	}
	if stay := g.finalOf(t, g.student.ID); stay.Rank == nil || *stay.Rank != 2 {
		t.Fatalf("người còn học sau khi bạn quay lại: hạng %v, muốn 2", stay.Rank)
	}
}

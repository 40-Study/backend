package service

// Sổ điểm theo cột (Postgres thật, schema tạm riêng). Bốn lỗi mobile báo:
//   - điểm không có column_id: đổi tên cột làm "mất" điểm, nhập lại tạo bộ thứ hai, tổng kết cộng cả hai;
//   - GET /classes/:id/grades chỉ trả học viên đã có điểm;
//   - PUT /grades/:id kiểm theo max lưu trên dòng điểm cũ, và weight của cột không có tác dụng (luôn 1.0);
//   - chốt điểm xong vẫn sửa được điểm và cột.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type gradebookEnv struct {
	*s4ClassEnv
	gs      *GradeService
	teacher uuid.UUID
	ctx     context.Context
}

func newGradebookEnv(t *testing.T) *gradebookEnv {
	e := newS4ClassEnv(t)
	gs := NewGradeService(repository.NewGradeRepository(e.f.db), repository.NewClassRepository(e.f.db), repository.NewCourseRepository(e.f.db), nil, nil)
	return &gradebookEnv{s4ClassEnv: e, gs: gs, teacher: e.coTeacher.ID, ctx: context.Background()}
}

func (g *gradebookEnv) column(t *testing.T, name, gradeType string, weight, max float64) dto.GradeColumnResponseDTO {
	t.Helper()
	col, err := g.gs.CreateGradeColumn(g.ctx, g.class.ID, g.teacher, dto.CreateGradeColumnDTO{Name: name, GradeType: gradeType, Weight: weight, MaxScore: max})
	if err != nil {
		t.Fatalf("tạo cột %s: %v", name, err)
	}
	return *col
}

func (g *gradebookEnv) enroll(t *testing.T, kind, status string) model.User {
	t.Helper()
	u := g.f.user(kind)
	if err := g.f.db.Create(&model.StudentClass{StudentID: u.ID, ClassID: g.class.ID, Status: status}).Error; err != nil {
		t.Fatal(err)
	}
	return u
}

func (g *gradebookEnv) finalOf(t *testing.T, studentID uuid.UUID) dto.FinalGradeResponseDTO {
	t.Helper()
	fgs, err := g.gs.CalculateFinalGrades(g.ctx, g.class.ID, g.teacher)
	if err != nil {
		t.Fatalf("tính tổng kết: %v", err)
	}
	for _, fg := range fgs {
		if fg.StudentID == studentID {
			return fg
		}
	}
	t.Fatalf("không có dòng tổng kết của %s", studentID)
	return dto.FinalGradeResponseDTO{}
}

func TestGradebook_ColumnIDSurvivesRenameAndFinalCountsOncePerColumn(t *testing.T) {
	g := newGradebookEnv(t)
	mid := g.column(t, "Giữa kỳ", "midterm", 0.3, 10)
	fin := g.column(t, "Cuối kỳ", "final", 0.7, 10)

	// Client cũ: chỉ title + grade_type -> vẫn nối vào cột.
	legacy, err := g.gs.CreateGrade(g.ctx, g.class.ID, g.teacher, dto.CreateGradeDTO{StudentID: g.student.ID.String(), GradeType: "midterm", Title: "Giữa kỳ", Score: gradeF64(8), MaxScore: 10})
	if err != nil {
		t.Fatalf("tạo điểm theo title: %v", err)
	}
	if legacy.ColumnID == nil || *legacy.ColumnID != mid.ID || legacy.Weight.String() != "0.3" {
		t.Fatalf("điểm client cũ không gắn cột/không lấy weight cột: column_id=%v weight=%s", legacy.ColumnID, legacy.Weight)
	}

	// Đổi tên cột: điểm vẫn gắn cột, title đồng bộ cho client cũ nối theo tên.
	newName := "Giữa kỳ 1"
	if _, err := g.gs.UpdateGradeColumn(g.ctx, g.class.ID, mid.ID, g.teacher, dto.UpdateGradeColumnDTO{Name: &newName}); err != nil {
		t.Fatalf("đổi tên cột: %v", err)
	}
	book, err := g.gs.GetGradesByClass(g.ctx, g.class.ID, g.teacher)
	if err != nil {
		t.Fatal(err)
	}
	if len(book.Students) != 1 || len(book.Students[0].Grades) != 1 {
		t.Fatalf("sổ điểm sau đổi tên: %+v", book.Students)
	}
	got := book.Students[0].Grades[0]
	if got.ColumnID == nil || *got.ColumnID != mid.ID || got.Title != newName {
		t.Fatalf("sau đổi tên: column_id=%v title=%q, muốn %s / %q", got.ColumnID, got.Title, mid.ID, newName)
	}

	// Nhập lại cùng cột (theo tên mới hoặc theo column_id) không tạo bộ điểm thứ hai.
	if _, err := g.gs.CreateGrade(g.ctx, g.class.ID, g.teacher, dto.CreateGradeDTO{StudentID: g.student.ID.String(), GradeType: "midterm", Title: newName, Score: gradeF64(9), MaxScore: 10}); !errors.Is(err, ErrGradeAlreadyInColumn) {
		t.Fatalf("nhập lại theo tên mới: err=%v, muốn ErrGradeAlreadyInColumn", err)
	}
	// Lưu lại cả bảng (bulk) theo column_id: ghi đè đúng dòng đang có, không tạo bộ thứ hai.
	if out, err := g.gs.BulkCreateGrades(g.ctx, g.class.ID, g.teacher, dto.BulkCreateGradesDTO{Grades: []dto.CreateGradeDTO{{StudentID: g.student.ID.String(), ColumnID: mid.ID.String(), Score: gradeF64(9)}}}); err != nil || len(out) != 1 || out[0].ID != legacy.ID {
		t.Fatalf("bulk lưu lại theo column_id: %+v err=%v, muốn ghi đè dòng %s", out, err, legacy.ID)
	}

	// Tổng kết theo trọng số cột: chỉ giữa kỳ 9 -> 9.00; thêm cuối kỳ 6 -> 9*0.3 + 6*0.7 = 6.90.
	if fg := g.finalOf(t, g.student.ID); fg.WeightedAverage.String() != "9" {
		t.Fatalf("tổng kết một cột: %s, muốn 9", fg.WeightedAverage)
	}
	if _, err := g.gs.BulkCreateGrades(g.ctx, g.class.ID, g.teacher, dto.BulkCreateGradesDTO{Grades: []dto.CreateGradeDTO{{StudentID: g.student.ID.String(), ColumnID: fin.ID.String(), Score: gradeF64(6)}}}); err != nil {
		t.Fatalf("nhập cuối kỳ theo column_id: %v", err)
	}
	if fg := g.finalOf(t, g.student.ID); fg.WeightedAverage.String() != "6.9" {
		t.Fatalf("tổng kết có trọng số: %s, muốn 6.9 (9*0.3 + 6*0.7)", fg.WeightedAverage)
	}

	// DB chặn hai điểm còn sống gắn cùng (học viên, cột): uq_grades_student_column.
	dbDup := model.Grade{StudentID: g.student.ID, ClassID: g.class.ID, ColumnID: &mid.ID, GradeType: "midterm", Title: newName,
		Score: decimal.NewFromInt(1), MaxScore: decimal.NewFromInt(10), Weight: decimal.NewFromFloat(0.3), GradedBy: g.teacher}
	if err := g.f.db.Create(&dbDup).Error; err == nil {
		t.Fatal("DB nhận điểm thứ hai gắn cùng (học viên, cột): thiếu unique index uq_grades_student_column")
	}

	// Dữ liệu cũ trùng (bộ điểm nhập lại trước bản sửa; backfill để NULL) cùng tên cột chỉ tính điểm mới nhất.
	dup := model.Grade{StudentID: g.student.ID, ClassID: g.class.ID, GradeType: "midterm", Title: newName,
		Score: decimal.NewFromInt(10), MaxScore: decimal.NewFromInt(10), Weight: decimal.NewFromFloat(0.3),
		GradedBy: g.teacher, GradedAt: legacy.GradedAt.Add(1e9)}
	if err := g.f.db.Create(&dup).Error; err != nil {
		t.Fatal(err)
	}
	// dup = 10/10 mới hơn: 10*0.3 + 6*0.7 = 7.2 (cộng cả hai bộ sẽ ra số khác).
	if fg := g.finalOf(t, g.student.ID); fg.WeightedAverage.String() != "7.2" {
		t.Fatalf("tổng kết khi có điểm trùng cột: %s, muốn 7.2", fg.WeightedAverage)
	}

	// Điểm rời cùng tên + loại với một cột (client cũ trước bản sửa) cũng vào nhóm của cột đó, không cộng thêm.
	loose := model.Grade{StudentID: g.student.ID, ClassID: g.class.ID, GradeType: "final", Title: "Cuối kỳ", Score: decimal.Zero,
		MaxScore: decimal.NewFromInt(10), Weight: decimal.NewFromInt(1), GradedBy: g.teacher, GradedAt: legacy.GradedAt.Add(-1e9)}
	if err := g.f.db.Create(&loose).Error; err != nil {
		t.Fatal(err)
	}
	if fg := g.finalOf(t, g.student.ID); fg.WeightedAverage.String() != "7.2" {
		t.Fatalf("điểm rời cũ hơn cùng tên cột bị cộng thêm: %s, muốn 7.2", fg.WeightedAverage)
	}
}

func TestGradebook_AmbiguousTitleAndForeignColumnRejected(t *testing.T) {
	g := newGradebookEnv(t)
	g.column(t, "Kiểm tra", "quiz", 0.2, 10)
	g.column(t, "Kiểm tra", "quiz", 0.2, 10)
	if _, err := g.gs.CreateGrade(g.ctx, g.class.ID, g.teacher, dto.CreateGradeDTO{StudentID: g.student.ID.String(), GradeType: "quiz", Title: "Kiểm tra", Score: gradeF64(5), MaxScore: 10}); !errors.Is(err, ErrGradeColumnAmbiguous) {
		t.Fatalf("title khớp hai cột: err=%v, muốn ErrGradeColumnAmbiguous", err)
	}
	if _, err := g.gs.CreateGrade(g.ctx, g.class.ID, g.teacher, dto.CreateGradeDTO{StudentID: g.student.ID.String(), ColumnID: uuid.NewString(), Score: gradeF64(5)}); !errors.Is(err, ErrGradeColumnNotFound) {
		t.Fatalf("column_id lạ: err=%v, muốn ErrGradeColumnNotFound", err)
	}
	// Không có cột nào khớp: điểm rời như trước (lớp không dùng cột vẫn chấm được).
	loose, err := g.gs.CreateGrade(g.ctx, g.class.ID, g.teacher, dto.CreateGradeDTO{StudentID: g.student.ID.String(), GradeType: "assignment", Title: "Bài 1", Score: gradeF64(7), MaxScore: 10})
	if err != nil || loose.ColumnID != nil {
		t.Fatalf("điểm rời: %+v err=%v", loose, err)
	}
}

func TestGradeUpdate_ValidatesAgainstCurrentColumnMax(t *testing.T) {
	g := newGradebookEnv(t)
	col := g.column(t, "Giữa kỳ", "midterm", 1, 10)
	gr, err := g.gs.CreateGrade(g.ctx, g.class.ID, g.teacher, dto.CreateGradeDTO{StudentID: g.student.ID.String(), ColumnID: col.ID.String(), Score: gradeF64(8)})
	if err != nil {
		t.Fatal(err)
	}
	twenty := 20.0
	// Cột đã có điểm: đổi max phải xác nhận (điểm đã nhập giữ nguyên số).
	if _, err := g.gs.UpdateGradeColumn(g.ctx, g.class.ID, col.ID, g.teacher, dto.UpdateGradeColumnDTO{MaxScore: &twenty}); !errors.Is(err, ErrGradeColumnMaxChangeHasGrades) {
		t.Fatalf("đổi max cột đã có điểm không force: err=%v, muốn ErrGradeColumnMaxChangeHasGrades", err)
	}
	if _, err := g.gs.UpdateGradeColumn(g.ctx, g.class.ID, col.ID, g.teacher, dto.UpdateGradeColumnDTO{MaxScore: &twenty, Force: true}); err != nil {
		t.Fatalf("tăng max cột lên 20 với force: %v", err)
	}
	zero := 0.0
	if _, err := g.gs.UpdateGradeColumn(g.ctx, g.class.ID, col.ID, g.teacher, dto.UpdateGradeColumnDTO{Weight: &zero}); !errors.Is(err, ErrGradeColumnWeightOutOfRange) {
		t.Fatalf("weight 0: err=%v, muốn ErrGradeColumnWeightOutOfRange", err)
	}
	thirty := 30.0 // phần trăm thay vì phân số: trước đây tràn decimal(5,4) thành 500
	if _, err := g.gs.UpdateGradeColumn(g.ctx, g.class.ID, col.ID, g.teacher, dto.UpdateGradeColumnDTO{Weight: &thirty}); !errors.Is(err, ErrGradeColumnWeightOutOfRange) {
		t.Fatalf("weight 30: err=%v, muốn ErrGradeColumnWeightOutOfRange", err)
	}
	if _, err := g.gs.CreateGradeColumn(g.ctx, g.class.ID, g.teacher, dto.CreateGradeColumnDTO{Name: "Cuối kỳ", GradeType: "final", Weight: 70}); !errors.Is(err, ErrGradeColumnWeightOutOfRange) {
		t.Fatalf("tạo cột weight 70: err=%v, muốn ErrGradeColumnWeightOutOfRange", err)
	}
	fifteen := 15.0
	up, err := g.gs.UpdateGrade(g.ctx, gr.ID, g.teacher, dto.UpdateGradeDTO{Score: &fifteen})
	if err != nil {
		t.Fatalf("sửa 8 -> 15 sau khi max cột thành 20: %v (trước bản sửa bị chặn theo max 10 trên dòng điểm)", err)
	}
	if up.MaxScore.String() != "20" {
		t.Fatalf("max của điểm sau sửa: %s, muốn 20 theo cột", up.MaxScore)
	}
	// Max gửi kèm cho điểm gắn cột bị bỏ qua: cột là nguồn duy nhất.
	five := 5.0
	if up, err = g.gs.UpdateGrade(g.ctx, gr.ID, g.teacher, dto.UpdateGradeDTO{MaxScore: &five}); err != nil || up.MaxScore.String() != "20" {
		t.Fatalf("max gửi kèm cho điểm gắn cột: %+v err=%v", up, err)
	}
	over := 21.0
	if _, err := g.gs.UpdateGrade(g.ctx, gr.ID, g.teacher, dto.UpdateGradeDTO{Score: &over}); !errors.Is(err, ErrGradeScoreOutOfRange) {
		t.Fatalf("21/20: err=%v, muốn ErrGradeScoreOutOfRange", err)
	}
	ten := 10.0
	if _, err := g.gs.UpdateGradeColumn(g.ctx, g.class.ID, col.ID, g.teacher, dto.UpdateGradeColumnDTO{MaxScore: &ten, Force: true}); !errors.Is(err, ErrGradeColumnMaxBelowScores) {
		t.Fatalf("hạ max cột xuống 10 khi có điểm 15: err=%v, muốn ErrGradeColumnMaxBelowScores", err)
	}
	// Tổng kết chuẩn hoá theo max hiện tại của cột: 15/20 -> 7.5.
	if fg := g.finalOf(t, g.student.ID); fg.WeightedAverage.String() != "7.5" {
		t.Fatalf("tổng kết: %s, muốn 7.5", fg.WeightedAverage)
	}

	// Điểm rời được gắn vào cột bằng PUT column_id, lấy max/weight theo cột.
	other := g.column(t, "Chuyên cần", "attendance", 0.5, 10)
	loose, err := g.gs.CreateGrade(g.ctx, g.class.ID, g.teacher, dto.CreateGradeDTO{StudentID: g.student.ID.String(), GradeType: "other", Title: "Điểm cộng", Score: gradeF64(9), MaxScore: 10})
	if err != nil {
		t.Fatal(err)
	}
	cid := other.ID.String()
	linked, err := g.gs.UpdateGrade(g.ctx, loose.ID, g.teacher, dto.UpdateGradeDTO{ColumnID: &cid})
	if err != nil || linked.ColumnID == nil || *linked.ColumnID != other.ID || linked.Title != "Chuyên cần" || linked.Weight.String() != "0.5" {
		t.Fatalf("gắn điểm rời vào cột: %+v err=%v", linked, err)
	}
	midID := col.ID.String()
	if _, err := g.gs.UpdateGrade(g.ctx, loose.ID, g.teacher, dto.UpdateGradeDTO{ColumnID: &midID}); !errors.Is(err, ErrGradeAlreadyInColumn) {
		t.Fatalf("chuyển sang cột đã có điểm: err=%v, muốn ErrGradeAlreadyInColumn", err)
	}
}

func TestGradebook_ListsEveryActiveMemberWithEmptyGrades(t *testing.T) {
	g := newGradebookEnv(t)
	col := g.column(t, "Giữa kỳ", "midterm", 1, 10)

	// Lớp có học viên nhưng chưa có điểm nào: trước đây students rỗng/null.
	book, err := g.gs.GetGradesByClass(g.ctx, g.class.ID, g.teacher)
	if err != nil {
		t.Fatal(err)
	}
	if len(book.Students) != 1 || book.Students[0].StudentID != g.student.ID || book.Students[0].Grades == nil {
		t.Fatalf("lớp chưa có điểm: %+v", book.Students)
	}
	raw, _ := json.Marshal(book)
	if !strings.Contains(string(raw), `"grades":[]`) {
		t.Fatalf("học viên chưa có điểm phải có grades: [], JSON: %s", raw)
	}

	second := g.enroll(t, "second", "active")
	dropped := g.enroll(t, "dropped", "active")
	if _, err := g.gs.CreateGrade(g.ctx, g.class.ID, g.teacher, dto.CreateGradeDTO{StudentID: dropped.ID.String(), ColumnID: col.ID.String(), Score: gradeF64(9)}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.gs.CreateGrade(g.ctx, g.class.ID, g.teacher, dto.CreateGradeDTO{StudentID: g.student.ID.String(), ColumnID: col.ID.String(), Score: gradeF64(7)}); err != nil {
		t.Fatal(err)
	}
	if err := g.f.db.Model(&model.StudentClass{}).Where("student_id = ? AND class_id = ?", dropped.ID, g.class.ID).Update("status", "dropped").Error; err != nil {
		t.Fatal(err)
	}

	book, err = g.gs.GetGradesByClass(g.ctx, g.class.ID, g.teacher)
	if err != nil {
		t.Fatal(err)
	}
	rows := map[uuid.UUID]string{}
	for _, r := range book.Students {
		rows[r.StudentID] = r.MembershipStatus + "/" + string(rune('0'+len(r.Grades)))
	}
	want := map[uuid.UUID]string{g.student.ID: "active/1", second.ID: "active/0", dropped.ID: "dropped/1"}
	if len(rows) != 3 || rows[g.student.ID] != want[g.student.ID] || rows[second.ID] != want[second.ID] || rows[dropped.ID] != want[dropped.ID] {
		t.Fatalf("dòng sổ điểm: %v, muốn %v (người đã nghỉ còn điểm vẫn hiện, gắn membership_status)", rows, want)
	}
	if last := book.Students[len(book.Students)-1]; last.StudentID != dropped.ID {
		t.Fatalf("người đã nghỉ phải xếp sau học viên đang học, dòng cuối là %s", last.StudentID)
	}

	// Tổng kết: học viên chưa có điểm là incomplete, không xếp hạng; người có điểm vẫn xếp hạng.
	fgs, err := g.gs.CalculateFinalGrades(g.ctx, g.class.ID, g.teacher)
	if err != nil {
		t.Fatal(err)
	}
	for _, fg := range fgs {
		if fg.StudentID == second.ID && (fg.Status != "incomplete" || fg.Rank != nil) {
			t.Fatalf("học viên chưa có điểm: status=%s rank=%v, muốn incomplete, không hạng", fg.Status, fg.Rank)
		}
		if fg.StudentID == g.student.ID && (fg.Rank == nil || fg.Status != "passed") {
			t.Fatalf("học viên có điểm: %+v", fg)
		}
	}
	// Bug 04/12/2026: người đã nghỉ (dù còn điểm) không có tổng kết/xếp hạng: sổ điểm vẫn hiện họ ở trên, còn tổng
	// kết chỉ gồm học viên đang học.
	for _, fg := range fgs {
		if fg.StudentID == dropped.ID {
			t.Fatalf("người đã nghỉ vẫn có dòng tổng kết: %+v", fg)
		}
	}
	if len(fgs) != 2 {
		t.Fatalf("số dòng tổng kết %d, muốn 2 (chỉ học viên đang học)", len(fgs))
	}
}

func TestGradesFinalized_BlocksEveryGradeAndColumnMutation(t *testing.T) {
	g := newGradebookEnv(t)
	col := g.column(t, "Giữa kỳ", "midterm", 1, 10)
	weak := g.enroll(t, "weak", "active")
	gr, err := g.gs.CreateGrade(g.ctx, g.class.ID, g.teacher, dto.CreateGradeDTO{StudentID: g.student.ID.String(), ColumnID: col.ID.String(), Score: gradeF64(8)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.gs.CreateGrade(g.ctx, g.class.ID, g.teacher, dto.CreateGradeDTO{StudentID: weak.ID.String(), ColumnID: col.ID.String(), Score: gradeF64(2)}); err != nil {
		t.Fatal(err)
	}
	fgs, err := g.gs.CalculateFinalGrades(g.ctx, g.class.ID, g.teacher)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.gs.FinalizeFinalGrades(g.ctx, g.class.ID, g.teacher); err != nil {
		t.Fatal(err)
	}

	name, score := "Đổi tên", 9.0
	cid := col.ID.String()
	mutations := map[string]func() error{
		"tạo cột": func() error {
			_, err := g.gs.CreateGradeColumn(g.ctx, g.class.ID, g.teacher, dto.CreateGradeColumnDTO{Name: "Mới", GradeType: "quiz", Weight: 1})
			return err
		},
		"sửa cột": func() error {
			_, err := g.gs.UpdateGradeColumn(g.ctx, g.class.ID, col.ID, g.teacher, dto.UpdateGradeColumnDTO{Name: &name})
			return err
		},
		"xoá cột": func() error { return g.gs.DeleteGradeColumn(g.ctx, g.class.ID, col.ID, g.teacher) },
		"sắp xếp cột": func() error {
			return g.gs.ReorderGradeColumns(g.ctx, g.class.ID, g.teacher, dto.ReorderGradeColumnsDTO{ColumnIDs: []string{cid}})
		},
		"tạo điểm": func() error {
			_, err := g.gs.CreateGrade(g.ctx, g.class.ID, g.teacher, dto.CreateGradeDTO{StudentID: g.student.ID.String(), GradeType: "other", Title: "x", Score: &score, MaxScore: 10})
			return err
		},
		"tạo điểm lô": func() error {
			_, err := g.gs.BulkCreateGrades(g.ctx, g.class.ID, g.teacher, dto.BulkCreateGradesDTO{Grades: []dto.CreateGradeDTO{{StudentID: g.student.ID.String(), GradeType: "other", Title: "x", Score: &score, MaxScore: 10}}})
			return err
		},
		"sửa điểm": func() error {
			_, err := g.gs.UpdateGrade(g.ctx, gr.ID, g.teacher, dto.UpdateGradeDTO{Score: &score})
			return err
		},
		"xoá điểm":      func() error { return g.gs.DeleteGrade(g.ctx, gr.ID, g.teacher) },
		"tính tổng kết": func() error { _, err := g.gs.CalculateFinalGrades(g.ctx, g.class.ID, g.teacher); return err },
		"sửa tổng kết": func() error {
			n := "x"
			_, err := g.gs.UpdateFinalGrade(g.ctx, g.class.ID, fgs[0].ID, g.teacher, dto.UpdateFinalGradeDTO{Notes: &n})
			return err
		},
		"chốt lần nữa": func() error { return g.gs.FinalizeFinalGrades(g.ctx, g.class.ID, g.teacher) },
	}
	for what, run := range mutations {
		if err := run(); !errors.Is(err, ErrGradesFinalized) {
			t.Errorf("%s sau khi chốt: err=%v, muốn ErrGradesFinalized", what, err)
		}
	}
	book, err := g.gs.GetGradesByClass(g.ctx, g.class.ID, g.teacher)
	if err != nil || !book.IsFinalized || len(book.Columns) != 1 || book.Columns[0].Name != "Giữa kỳ" {
		t.Fatalf("sổ điểm sau chốt: finalized=%v cột=%+v err=%v", book != nil && book.IsFinalized, book, err)
	}
	// Chốt không ghi đè kết quả: người trượt vẫn "failed" (trước đây chốt đặt mọi người thành "passed").
	final, err := g.gs.GetFinalGrades(g.ctx, g.class.ID, g.teacher)
	if err != nil {
		t.Fatal(err)
	}
	for _, fg := range final {
		if fg.FinalizedAt == nil {
			t.Errorf("dòng tổng kết %s chưa có finalized_at", fg.StudentID)
		}
		if fg.StudentID == weak.ID && fg.Status != "failed" {
			t.Errorf("học viên 2/10 sau chốt: status=%s, muốn failed", fg.Status)
		}
	}
}

package database

// Nối grades.column_id cho điểm cũ (Postgres thật, schema tạm). Dữ liệu dựng đúng như trước bản sửa: điểm chỉ có
// title + grade_type, không column_id. Kiểm từng nhóm: nối được, mơ hồ, khác max, mồ côi (cột đã đổi tên / đã
// xoá), điểm đã xoá mềm, điểm đã gắn sẵn, trùng cột; và chạy lại không nối thêm.

import (
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
	"study.com/v1/internal/testutil/pgtest"
)

func TestGradeColumnIDBackfill_LinksUniqueMatchesOnly_RunsOnce(t *testing.T) {
	db := pgtest.IsolatedSchema(t, Migrate)
	teacher := backfillUser(t, db, "grade-teacher")
	student := backfillUser(t, db, "grade-student")
	other := backfillUser(t, db, "grade-student2")

	newClass := func(name string) uuid.UUID {
		c := model.Class{Name: name, Status: "active"}
		if err := db.Create(&c).Error; err != nil {
			t.Fatalf("tạo lớp: %v", err)
		}
		return c.ID
	}
	classA, classB := newClass("QA-grade-bf-A"), newClass("QA-grade-bf-B")
	column := func(class uuid.UUID, name string, gt model.GradeType, max int64, deleted bool) uuid.UUID {
		c := model.GradeColumn{ClassID: class, Name: name, GradeType: gt, Weight: decimal.NewFromFloat(0.5), MaxScore: decimal.NewFromInt(max)}
		if err := db.Create(&c).Error; err != nil {
			t.Fatalf("tạo cột: %v", err)
		}
		if deleted {
			if err := db.Delete(&model.GradeColumn{}, "id = ?", c.ID).Error; err != nil {
				t.Fatal(err)
			}
		}
		return c.ID
	}
	grade := func(class, stu uuid.UUID, title string, gt model.GradeType, max int64, col *uuid.UUID, deleted bool) uuid.UUID {
		g := model.Grade{StudentID: stu, ClassID: class, Title: title, GradeType: gt, Score: decimal.NewFromInt(5),
			MaxScore: decimal.NewFromInt(max), Weight: decimal.NewFromInt(1), GradedBy: teacher, ColumnID: col}
		if err := db.Create(&g).Error; err != nil {
			t.Fatalf("tạo điểm: %v", err)
		}
		if deleted {
			if err := db.Delete(&model.Grade{}, "id = ?", g.ID).Error; err != nil {
				t.Fatal(err)
			}
		}
		return g.ID
	}

	mid := column(classA, "Giữa kỳ", model.GradeMidterm, 10, false)
	column(classA, "Kiểm tra", model.GradeQuiz, 10, false)
	column(classA, "Kiểm tra", model.GradeQuiz, 10, false) // hai cột trùng tên + loại
	column(classA, "Cuối kỳ", model.GradeFinal, 20, false) // max khác điểm cũ
	column(classA, "Chuyên cần", model.GradeAttendance, 10, true)
	columnB := column(classB, "Giữa kỳ", model.GradeMidterm, 10, false)

	linkedA := grade(classA, student, "Giữa kỳ", model.GradeMidterm, 10, nil, false)
	linkedDup := grade(classA, student, "Giữa kỳ", model.GradeMidterm, 10, nil, false) // nhập lại trước bản sửa
	linkedOther := grade(classA, other, "Giữa kỳ", model.GradeMidterm, 10, nil, false)
	linkedB := grade(classB, student, "Giữa kỳ", model.GradeMidterm, 10, nil, false) // cùng tên, lớp khác
	ambiguous := grade(classA, student, "Kiểm tra", model.GradeQuiz, 10, nil, false)
	maxMismatch := grade(classA, student, "Cuối kỳ", model.GradeFinal, 10, nil, false)
	renamed := grade(classA, other, "Giữa kỳ cũ", model.GradeMidterm, 10, nil, false) // cột đã đổi tên
	wrongType := grade(classA, other, "Giữa kỳ", model.GradeFinal, 10, nil, false)
	deletedCol := grade(classA, student, "Chuyên cần", model.GradeAttendance, 10, nil, false)
	softDeleted := grade(classA, other, "Giữa kỳ", model.GradeMidterm, 10, nil, true)
	preLinked := grade(classB, other, "Tên bất kỳ", model.GradeMidterm, 10, &columnB, false)
	blockedByLinked := grade(classB, other, "Giữa kỳ", model.GradeMidterm, 10, nil, false) // học viên đã có điểm gắn cột này

	// Migrate đã ghi dấu trên DB trống: xoá dấu để mô phỏng DB cũ khởi động lần đầu với bản mới.
	if err := db.Exec("DELETE FROM data_migrations WHERE name = ?", gradeColumnIDBackfillName).Error; err != nil {
		t.Fatal(err)
	}
	var counts gradeColumnBackfillCounts
	if err := db.Transaction(func(tx *gorm.DB) error {
		var err error
		counts, err = backfillGradeColumnIDs(tx)
		return err
	}); err != nil {
		t.Fatalf("backfill: %v", err)
	}
	want := gradeColumnBackfillCounts{Linked: 3, DuplicatesUnlinked: 2, Ambiguous: 1, MaxMismatch: 1, Orphan: 3}
	if counts != want {
		t.Fatalf("số đếm %+v, muốn %+v", counts, want)
	}

	colOf := func(id uuid.UUID) *uuid.UUID {
		var g model.Grade
		if err := db.Unscoped().First(&g, "id = ?", id).Error; err != nil {
			t.Fatal(err)
		}
		return g.ColumnID
	}
	for name, c := range map[string]struct {
		id   uuid.UUID
		want *uuid.UUID
	}{
		"trùng cột, cũ hơn": {linkedA, nil}, "trùng cột, mới nhất": {linkedDup, &mid}, "học viên khác": {linkedOther, &mid},
		"lớp khác": {linkedB, &columnB}, "đã gắn sẵn": {preLinked, &columnB}, "đã có điểm gắn cột": {blockedByLinked, nil},
		"mơ hồ": {ambiguous, nil}, "khác max": {maxMismatch, nil}, "cột đổi tên": {renamed, nil},
		"sai loại": {wrongType, nil}, "cột đã xoá": {deletedCol, nil}, "điểm đã xoá mềm": {softDeleted, nil},
	} {
		got := colOf(c.id)
		if (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
			t.Errorf("%s: column_id=%v, muốn %v", name, got, c.want)
		}
	}

	// Chạy qua runDataMigrationOnce (đã có dấu sau lần đầu) và chạy lại trực tiếp: không nối thêm dòng nào.
	if err := runGradeColumnIDBackfill(db); err != nil {
		t.Fatalf("backfill qua runner: %v", err)
	}
	if err := runGradeColumnIDBackfill(db); err != nil {
		t.Fatalf("backfill lần hai: %v", err)
	}
	again, err := backfillGradeColumnIDs(db)
	if err != nil || again.Linked != 0 {
		t.Fatalf("chạy lại nối thêm %d dòng (err=%v), muốn 0", again.Linked, err)
	}
	var marks int64
	db.Raw("SELECT count(*) FROM data_migrations WHERE name = ?", gradeColumnIDBackfillName).Scan(&marks)
	if marks != 1 {
		t.Fatalf("dấu data_migrations: %d, muốn 1", marks)
	}

	// FK thật tới grade_columns: column_id lạ bị DB từ chối.
	bogus := uuid.New()
	if err := db.Model(&model.Grade{}).Where("id = ?", linkedA).Update("column_id", bogus).Error; err == nil {
		t.Fatal("column_id không tồn tại vẫn ghi được: thiếu khoá ngoại grades.column_id -> grade_columns")
	}
}

// Index một điểm mỗi (học viên, cột): DB từng có điểm trùng đã gắn cột (vd chạy bản backfill cũ) thì bỏ gắn cột của
// điểm cũ hơn, giữ điểm mới nhất, rồi mới tạo index; chạy lại là no-op.
func TestEnsureGradeStudentColumnUnique_UnlinksOlderDuplicatesThenIndexes(t *testing.T) {
	db := pgtest.IsolatedSchema(t, Migrate)
	teacher := backfillUser(t, db, "uq-teacher")
	student := backfillUser(t, db, "uq-student")
	c := model.Class{Name: "QA-grade-uq", Status: "active"}
	if err := db.Create(&c).Error; err != nil {
		t.Fatal(err)
	}
	col := model.GradeColumn{ClassID: c.ID, Name: "Giữa kỳ", GradeType: model.GradeMidterm, Weight: decimal.NewFromInt(1), MaxScore: decimal.NewFromInt(10)}
	if err := db.Create(&col).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("DROP INDEX " + gradeStudentColumnUniqueIndex).Error; err != nil {
		t.Fatalf("bỏ index để mô phỏng DB cũ: %v", err)
	}
	var ids []uuid.UUID
	for i := 0; i < 3; i++ {
		g := model.Grade{StudentID: student, ClassID: c.ID, ColumnID: &col.ID, Title: col.Name, GradeType: col.GradeType,
			Score: decimal.NewFromInt(int64(i + 1)), MaxScore: col.MaxScore, Weight: col.Weight, GradedBy: teacher}
		if err := db.Create(&g).Error; err != nil {
			t.Fatal(err)
		}
		ids = append(ids, g.ID)
	}
	for run := 0; run < 2; run++ {
		if err := ensureGradeStudentColumnUnique(db); err != nil {
			t.Fatalf("lần %d: %v", run+1, err)
		}
	}
	var linked []uuid.UUID
	db.Model(&model.Grade{}).Where("column_id = ?", col.ID).Pluck("id", &linked)
	if len(linked) != 1 || linked[0] != ids[2] {
		t.Fatalf("còn gắn cột: %v, muốn đúng điểm mới nhất %s", linked, ids[2])
	}
	dup := model.Grade{StudentID: student, ClassID: c.ID, ColumnID: &col.ID, Title: col.Name, GradeType: col.GradeType,
		Score: decimal.NewFromInt(5), MaxScore: col.MaxScore, Weight: col.Weight, GradedBy: teacher}
	if err := db.Create(&dup).Error; err == nil {
		t.Fatal("index không chặn điểm thứ hai gắn cùng (học viên, cột)")
	}
}

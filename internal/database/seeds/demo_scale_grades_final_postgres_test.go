package seeds

// Điểm seed quy mô lớn phải ở trạng thái đã chốt: DB đã seed từ trước khi học viên/phụ huynh chỉ thấy điểm đã chốt có điểm
// nháp, chạy lại seed phải chốt lại đúng các dòng seed sở hữu và không đụng điểm khác. Postgres thật, schema tạm.

import (
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/database"
	"study.com/v1/internal/model"
	"study.com/v1/internal/testutil/pgtest"
)

func TestFinalizeScaleGrades_OnlyOwnedRowsAndIdempotent(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	teacher := model.User{Email: "t-" + uuid.NewString()[:8] + "@40study.test", PasswordHash: "x", UserName: "t-" + uuid.NewString()[:8]}
	student := model.User{Email: "s-" + uuid.NewString()[:8] + "@40study.test", PasswordHash: "x", UserName: "s-" + uuid.NewString()[:8]}
	class := model.Class{Name: "Lớp seed", Status: "active"}
	for _, v := range []any{&teacher, &student, &class} {
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	mk := func(title string) model.Grade {
		return model.Grade{StudentID: student.ID, ClassID: class.ID, GradeType: model.GradeOther, Title: title, GradedBy: teacher.ID,
			Score: decimal.NewFromInt(8), MaxScore: decimal.NewFromInt(10), Weight: decimal.NewFromInt(1)}
	}
	owned, foreign := mk("seed"), mk("giảng viên nhập")
	if err := db.Create(&owned).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&foreign).Error; err != nil {
		t.Fatal(err)
	}

	tx := &scaleTx{db: db, stats: scaleStats{}}
	for i := 0; i < 2; i++ { // chạy lại là no-op
		if err := finalizeScaleGrades(tx, []model.Grade{owned}); err != nil {
			t.Fatal(err)
		}
	}
	var got model.Grade
	db.First(&got, "id = ?", owned.ID)
	if !got.IsFinal {
		t.Fatal("điểm seed phải được chốt lại")
	}
	var other model.Grade
	db.First(&other, "id = ?", foreign.ID)
	if other.IsFinal {
		t.Fatal("điểm không thuộc seed không được đụng tới")
	}
	if n := tx.stats["finalize_scale_grades"]; n != 1 {
		t.Fatalf("chỉ 1 dòng thực sự đổi, stats=%d", n)
	}
}

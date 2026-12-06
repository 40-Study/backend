package seeds

// SeedDemoCodePractice trên Postgres THẬT (schema tạm). Không có Postgres: Skip ở local, FAIL khi CI=true.

import (
	"encoding/json"
	"testing"
	"time"

	"study.com/v1/internal/database"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/testutil/pgtest"
)

func TestSeedDemoCodePractice_Postgres_CuocThiVaBaiVeNhaIdempotent(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	s := NewSeeder(db)
	users := laneADemoUsers(t, db, "admin@demo.com", "teacher1@demo.com", "teacher2@demo.com")
	active := model.Class{Name: "Lớp code đang học", Status: "active"}
	draft := model.Class{Name: "Lớp nháp", Status: "draft"}
	for _, c := range []*model.Class{&active, &draft} {
		if err := db.Create(c).Error; err != nil {
			t.Fatalf("tạo lớp: %v", err)
		}
	}

	if err := s.SeedDemoCodePractice(users); err != nil {
		t.Fatalf("seed lần 1: %v", err)
	}
	// Giáo viên sửa đề một bài về nhà: chạy seed lại không được đè.
	edited := "Đề giáo viên tự sửa"
	if err := db.Model(&model.Assignment{}).Where("class_id = ? AND title = ?", active.ID, "Luyện code: FizzBuzz").
		Update("description", edited).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.SeedDemoCodePractice(users); err != nil {
		t.Fatalf("seed lần 2: %v", err)
	}

	now := time.Now()
	for _, spec := range demoCodeContestSpecs {
		var c model.Contest
		if err := db.Where("slug = ?", spec.Slug).First(&c).Error; err != nil {
			t.Fatalf("thiếu cuộc thi %s: %v", spec.Slug, err)
		}
		wantPhase := model.ContestPhaseActive
		if spec.StartOffset > 0 {
			wantPhase = model.ContestPhaseUpcoming
		}
		if got := model.ContestPhaseAt(c.Status, c.StartTime, c.EndTime, c.FinalizedAt, now); c.Type != model.ContestTypeCoding || !c.IsPublic || got != wantPhase {
			t.Errorf("%s: type=%s public=%v phase=%s, muốn CODING công khai phase %s", spec.Slug, c.Type, c.IsPublic, got, wantPhase)
		}
		var problems []model.ContestProblem
		db.Where("contest_id = ?", c.ID).Order("display_order").Find(&problems)
		if len(problems) != len(spec.Problems) {
			t.Fatalf("%s: %d bài sau 2 lần seed, muốn %d", spec.Slug, len(problems), len(spec.Problems))
		}
		bank, _ := demoCodeProblemBySlug(spec.Problems[0])
		var tests []dto.ContestCodeTest
		if err := json.Unmarshal(problems[0].TestCases, &tests); err != nil || len(tests) != len(bank.Tests) {
			t.Errorf("%s bài 1: test_cases không đọc được hoặc lệch số test (%v)", spec.Slug, err)
		}
		if problems[0].Type != model.ContestProblemTypeCode || problems[0].TimeLimit == nil {
			t.Errorf("%s bài 1: phải là bài CODE có giới hạn thời gian", spec.Slug)
		}
	}

	var homework []model.Assignment
	db.Where("class_id = ?", active.ID).Find(&homework)
	if len(homework) != len(demoCodeHomeworkPlan) {
		t.Fatalf("lớp active có %d bài code sau 2 lần seed, muốn %d", len(homework), len(demoCodeHomeworkPlan))
	}
	var draftCount int64
	db.Model(&model.Assignment{}).Where("class_id = ?", draft.ID).Count(&draftCount)
	if draftCount != 0 {
		t.Errorf("lớp nháp không được nhận bài code, có %d", draftCount)
	}
	published := 0
	for _, a := range homework {
		var n int64
		db.Model(&model.TestCase{}).Where("assignment_id = ?", a.ID).Count(&n)
		if n == 0 || a.Type != "homework" || a.EndTime == nil {
			t.Errorf("%q: %d test, type=%s, end_time=%v", a.Title, n, a.Type, a.EndTime)
		}
		if a.Title == "Luyện code: FizzBuzz" && a.Description != edited {
			t.Errorf("seed lại đã đè đề giáo viên sửa: %q", a.Description)
		}
		if a.IsPublished {
			published++
		}
	}
	if published != len(demoCodeHomeworkPlan)-1 {
		t.Errorf("%d bài đã công bố, muốn %d (một bài hẹn giờ)", published, len(demoCodeHomeworkPlan)-1)
	}
}

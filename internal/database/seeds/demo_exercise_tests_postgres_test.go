package seeds

// Bài tập demo phải chấm được trên Judge0: test case là stdin/stdout thật (không phải mô tả như "6 sản phẩm" -> "5 dòng"),
// không phụ thuộc pandas, và DB đã seed từ bản cũ được sửa khi seed lại.

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"study.com/v1/internal/database"
	"study.com/v1/internal/model"
	"study.com/v1/internal/testutil/pgtest"
)

// judgeableDemoLanguages: ngôn ngữ của bài demo mà máy chấm chạy được (khớp CodeLanguageID ở service).
var judgeableDemoLanguages = map[string]bool{"javascript": true, "python": true}

func TestDemoExercises_JudgeableHaveTestsAndNoPandas(t *testing.T) {
	check := func(where, title, lang, desc, starter, solution string, tests [][2]string) {
		t.Helper()
		for _, code := range []string{starter, solution} {
			if strings.Contains(code, "pandas") {
				t.Errorf("%s %q: code dùng pandas, máy chấm không cài", where, title)
			}
		}
		if !judgeableDemoLanguages[lang] {
			if !strings.Contains(desc, "chấm thủ công") {
				t.Errorf("%s %q: ngôn ngữ %s không chấm tự động được, đề phải ghi rõ chấm thủ công", where, title, lang)
			}
			return
		}
		if len(tests) < 2 {
			t.Errorf("%s %q: cần ít nhất 1 test mẫu và 1 test ẩn, có %d", where, title, len(tests))
		}
		if !strings.Contains(desc, "stdin") {
			t.Errorf("%s %q: đề phải mô tả định dạng đầu vào stdin", where, title)
		}
	}
	for _, spec := range demoClassSpecs() {
		for _, as := range spec.Assignments {
			check(spec.Name, as.Title, spec.Language, as.Description, as.StarterCode, as.Solution, as.TestCases)
		}
	}
	for cat, tasks := range scaleTasks {
		for _, task := range tasks {
			check(cat, task.Title, task.Lang, task.Desc, task.Starter, task.Solution, task.Tests)
		}
	}
}

// TestSeedDemoClasses_Postgres_ResyncsOldExerciseContent: DB seed từ bản cũ (test mô tả, test thừa, đề pandas) được ghi
// lại đúng spec hiện tại khi seed lại, và seed thêm lần nữa không đổi gì.
func TestSeedDemoClasses_Postgres_ResyncsOldExerciseContent(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	s := NewSeeder(db)

	users := map[string]model.User{}
	for _, email := range []string{"teacher1@demo.com", "teacher2@demo.com", "student1@demo.com", "student2@demo.com"} {
		u := model.User{Email: email, PasswordHash: "x", UserName: "qa-seed-" + uuid.NewString()[:8]}
		if err := db.Create(&u).Error; err != nil {
			t.Fatalf("tạo user %s: %v", email, err)
		}
		users[email] = u
	}
	courses := seedDemoCoursesOnce(t, s, users)
	if err := s.SeedDemoClasses(users, courses); err != nil {
		t.Fatalf("seed lần 1: %v", err)
	}

	const title = "Top 5 sản phẩm bán chạy"
	var a model.Assignment
	if err := db.Where("title = ?", title).First(&a).Error; err != nil {
		t.Fatalf("đọc bài %q: %v", title, err)
	}
	// Giả lập DB seed từ bản cũ.
	if err := db.Model(&model.Assignment{}).Where("id = ?", a.ID).
		Updates(map[string]interface{}{"description": "Từ file doanh_thu.csv ...", "starter_code": "import pandas as pd\n"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.TestCase{}).Where("assignment_id = ? AND display_order = 1", a.ID).
		Updates(map[string]interface{}{"input": "6 sản phẩm", "expected_output": "5 dòng"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.TestCase{AssignmentID: a.ID, Input: "thừa", ExpectedOutput: "thừa", DisplayOrder: 99}).Error; err != nil {
		t.Fatal(err)
	}
	var sub model.Submission
	if err := db.Where("assignment_id = ?", a.ID).First(&sub).Error; err != nil {
		t.Fatalf("bài nộp demo của %q: %v", title, err)
	}
	if err := db.Model(&model.Submission{}).Where("id = ?", sub.ID).
		Updates(map[string]interface{}{"code": "import pandas as pd\n", "total_test_cases": 3}).Error; err != nil {
		t.Fatal(err)
	}
	// Bài giao diện Flutter cũ có 3 test mô tả; spec mới không có test nào.
	var screen model.Assignment
	if err := db.Where("title = ?", "Màn hình danh sách khoá học").First(&screen).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.TestCase{AssignmentID: screen.ID, Input: "3 khoá", ExpectedOutput: "hiển thị 3 item", DisplayOrder: 1}).Error; err != nil {
		t.Fatal(err)
	}

	for run := 2; run <= 3; run++ {
		if err := s.SeedDemoClasses(users, courses); err != nil {
			t.Fatalf("seed lần %d: %v", run, err)
		}
	}

	var spec assignmentSpec
	for _, as := range pythonClassSpec().Assignments {
		if as.Title == title {
			spec = as
		}
	}
	if err := db.First(&a, "id = ?", a.ID).Error; err != nil {
		t.Fatal(err)
	}
	if a.Description != spec.Description || a.StarterCode != spec.StarterCode {
		t.Errorf("đề/code mẫu chưa được ghi lại theo spec: %q", a.Description)
	}
	var tests []model.TestCase
	if err := db.Where("assignment_id = ?", a.ID).Order("display_order").Find(&tests).Error; err != nil {
		t.Fatal(err)
	}
	if len(tests) != len(spec.TestCases) {
		t.Fatalf("số test %d, muốn %d (test thừa phải bị xoá)", len(tests), len(spec.TestCases))
	}
	for i, tc := range tests {
		if tc.Input != spec.TestCases[i][0] || tc.ExpectedOutput != spec.TestCases[i][1] || tc.IsHidden != (i == len(tests)-1) {
			t.Errorf("test %d = (%q, %q, ẩn=%v), muốn spec", i+1, tc.Input, tc.ExpectedOutput, tc.IsHidden)
		}
	}
	if err := db.First(&sub, "id = ?", sub.ID).Error; err != nil {
		t.Fatal(err)
	}
	if sub.Code != spec.Solution || sub.TotalTestCases != len(spec.TestCases) {
		t.Errorf("bài nộp demo: code/tổng test chưa theo spec (tổng %d)", sub.TotalTestCases)
	}
	var left int64
	if err := db.Model(&model.TestCase{}).Where("assignment_id = ?", screen.ID).Count(&left).Error; err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Errorf("bài giao diện chấm thủ công còn %d test mô tả", left)
	}
}

// TestSyncScaleAssignmentContent_Postgres: dòng do seed quy mô lớn sinh (theo UUID) được ghi lại theo ngân hàng bài hiện
// tại; chạy lại là no-op; dòng không thuộc seed không bị đụng.
func TestSyncScaleAssignmentContent_Postgres(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	user := model.User{Email: "scale-sync@demo.com", PasswordHash: "x", UserName: "qa-seed-" + uuid.NewString()[:8]}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	task := scaleTasks["devops-cloud"][0]
	stale := func(a *model.Assignment) {
		a.Title, a.Description, a.Language, a.StarterCode, a.Type = task.Title, "đề cũ", pq.StringArray{"bash"}, "cũ", "homework"
	}
	var seeded, other model.Assignment
	stale(&seeded)
	stale(&other)
	for _, a := range []*model.Assignment{&seeded, &other} {
		if err := db.Create(a).Error; err != nil {
			t.Fatal(err)
		}
	}
	tc := model.TestCase{AssignmentID: seeded.ID, Input: "app.log", ExpectedOutput: "3", DisplayOrder: 1}
	sub := model.Submission{AssignmentID: seeded.ID, UserID: user.ID, Language: "bash", Code: "cũ", Verdict: model.VerdictAccepted}
	if err := db.Create(&tc).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&sub).Error; err != nil {
		t.Fatal(err)
	}

	want := seeded
	want.Description, want.Language, want.StarterCode = task.Desc, pq.StringArray{task.Lang}, task.Starter
	wantTC := tc
	wantTC.Input, wantTC.ExpectedOutput = task.Tests[0][0], task.Tests[0][1]
	wantSub := sub
	wantSub.Code = task.Solution
	rows := &scaleAssignmentRows{assignments: []model.Assignment{want}, tests: []model.TestCase{wantTC}, submissions: []model.Submission{wantSub}}

	stats := scaleStats{}
	if err := syncScaleAssignmentContent(&scaleTx{db: db, stats: stats}, rows); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if stats["sync_assignment_content"] != 1 || stats["sync_test_case_content"] != 1 || stats["sync_submission_code"] != 1 {
		t.Fatalf("lần 1 phải ghi đúng 1 dòng mỗi bảng: %v", stats)
	}
	var got model.Assignment
	if err := db.First(&got, "id = ?", seeded.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.Description != task.Desc || got.StarterCode != task.Starter || len(got.Language) != 1 || got.Language[0] != task.Lang {
		t.Errorf("bài seed chưa được ghi lại: %q %v", got.Description, got.Language)
	}
	var gotTC model.TestCase
	if err := db.First(&gotTC, "id = ?", tc.ID).Error; err != nil {
		t.Fatal(err)
	}
	if gotTC.Input != task.Tests[0][0] || gotTC.ExpectedOutput != task.Tests[0][1] {
		t.Errorf("test case chưa được ghi lại: %q -> %q", gotTC.Input, gotTC.ExpectedOutput)
	}
	var gotSub model.Submission
	if err := db.First(&gotSub, "id = ?", sub.ID).Error; err != nil {
		t.Fatal(err)
	}
	if gotSub.Code != task.Solution {
		t.Errorf("code bài nộp seed chưa được ghi lại: %q", gotSub.Code)
	}
	var untouched model.Assignment
	if err := db.First(&untouched, "id = ?", other.ID).Error; err != nil {
		t.Fatal(err)
	}
	if untouched.Description != "đề cũ" {
		t.Errorf("bài không do seed sinh bị ghi đè: %q", untouched.Description)
	}

	again := scaleStats{}
	if err := syncScaleAssignmentContent(&scaleTx{db: db, stats: again}, rows); err != nil {
		t.Fatalf("sync lần 2: %v", err)
	}
	for k, v := range again {
		if v != 0 {
			t.Errorf("chạy lại phải là no-op, %s ghi %d dòng", k, v)
		}
	}
}

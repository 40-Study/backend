package seeds

// Bài tập demo phải chấm được trên Judge0: test case là stdin/stdout thật (không phải mô tả như "6 sản phẩm" -> "5 dòng"),
// không phụ thuộc pandas, và DB đã seed từ bản cũ được sửa khi seed lại.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

// judge0Strip: cách Judge0 1.13 so đầu ra (isolate_job.rb#strip): bỏ khoảng trắng cuối mỗi dòng và cuối chuỗi.
func judge0Strip(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t\r\f\v")
	}
	return strings.TrimRight(strings.Join(lines, "\n"), " \t\r\n\f\v")
}

// TestDemoExercises_ReferenceSolutionsPassTests chạy lời giải tham khảo (cũng là code bài nộp demo) của mọi bài có test case
// trên từng input và so với expected_output như Judge0. Ngôn ngữ không có trình thông dịch trên máy thì Skip phần đó.
func TestDemoExercises_ReferenceSolutionsPassTests(t *testing.T) {
	runners := map[string]struct {
		bin  string
		args []string
		ext  string
	}{
		"python":     {"python3", []string{"-I"}, ".py"},
		"javascript": {"node", nil, ".js"},
		"bash":       {"bash", nil, ".sh"},
		"dart":       {"dart", []string{"run"}, ".dart"},
	}
	type exercise struct {
		where, title, lang, solution string
		tests                        [][2]string
	}
	var all []exercise
	for _, spec := range demoClassSpecs() {
		for _, as := range spec.Assignments {
			all = append(all, exercise{spec.Name, as.Title, spec.Language, as.Solution, as.TestCases})
		}
	}
	for cat, tasks := range scaleTasks {
		for _, task := range tasks {
			all = append(all, exercise{cat, task.Title, task.Lang, task.Solution, task.Tests})
		}
	}
	dir := t.TempDir()
	for n, ex := range all {
		if len(ex.tests) == 0 {
			continue
		}
		ex := ex
		path := filepath.Join(dir, "main"+string(rune('a'+n%26))+strings.Repeat("x", n/26)+runners[ex.lang].ext)
		t.Run(ex.where+"/"+ex.title, func(t *testing.T) {
			r, ok := runners[ex.lang]
			if !ok {
				t.Fatalf("không biết chạy ngôn ngữ %s", ex.lang)
			}
			bin, err := exec.LookPath(r.bin)
			if err != nil {
				// Không dùng t.Skip: CI coi mọi "--- SKIP" là mất kết nối Postgres và báo fail (be-ci.yaml).
				// Máy CI không có Dart/Bash cũng không sao: các bài đó là bài chấm thủ công.
				t.Logf("bỏ qua: không có %s trên máy", r.bin)
				return
			}
			if err := os.WriteFile(path, []byte(ex.solution), 0o600); err != nil {
				t.Fatal(err)
			}
			for i, tc := range ex.tests {
				ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
				cmd := exec.CommandContext(ctx, bin, append(append([]string{}, r.args...), path)...)
				cmd.Stdin = strings.NewReader(tc[0])
				var stderr strings.Builder
				cmd.Stderr = &stderr
				out, err := cmd.Output()
				cancel()
				if err != nil {
					t.Errorf("test %d: lời giải lỗi khi chạy (Judge0 tính là runtime error): %v %s", i+1, err, stderr.String())
					continue
				}
				if judge0Strip(string(out)) != judge0Strip(tc[1]) {
					t.Errorf("test %d: input %q\n got %q\nwant %q", i+1, tc[0], out, tc[1])
				}
			}
		})
	}
}

func createDemoClassUsers(t *testing.T, s *Seeder) map[string]model.User {
	t.Helper()
	users := map[string]model.User{}
	for _, email := range []string{"teacher1@demo.com", "teacher2@demo.com", "student1@demo.com", "student2@demo.com"} {
		u := model.User{Email: email, PasswordHash: "x", UserName: "qa-seed-" + uuid.NewString()[:8]}
		if err := s.db.Create(&u).Error; err != nil {
			t.Fatalf("tạo user %s: %v", email, err)
		}
		users[email] = u
	}
	return users
}

func demoAssignmentByTitle(t *testing.T, s *Seeder, title string) model.Assignment {
	t.Helper()
	var a model.Assignment
	if err := s.db.Where("title = ?", title).First(&a).Error; err != nil {
		t.Fatalf("đọc bài %q: %v", title, err)
	}
	return a
}

func demoSpecByTitle(t *testing.T, title string) assignmentSpec {
	t.Helper()
	for _, c := range demoClassSpecs() {
		for _, as := range c.Assignments {
			if as.Title == title {
				return as
			}
		}
	}
	t.Fatalf("không có spec %q", title)
	return assignmentSpec{}
}

// putLegacyContent đưa bài về đúng trạng thái của bản seed cũ (đề, code mẫu, test case 1..n cũ).
func putLegacyContent(t *testing.T, s *Seeder, a model.Assignment) {
	t.Helper()
	old := legacyDemoClassExercises[a.Title]
	if err := s.db.Model(&model.Assignment{}).Where("id = ?", a.ID).
		Updates(map[string]interface{}{"description": old.Description, "starter_code": old.StarterCode}).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.db.Unscoped().Where("assignment_id = ?", a.ID).Delete(&model.TestCase{}).Error; err != nil {
		t.Fatal(err)
	}
	for i, tc := range old.Tests {
		row := model.TestCase{AssignmentID: a.ID, Input: tc[0], ExpectedOutput: tc[1], IsHidden: i == len(old.Tests)-1, DisplayOrder: i + 1}
		if err := s.db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func activeTestCases(t *testing.T, s *Seeder, assignmentID uuid.UUID) []model.TestCase {
	t.Helper()
	var tests []model.TestCase
	if err := s.db.Where("assignment_id = ?", assignmentID).Order("display_order").Find(&tests).Error; err != nil {
		t.Fatal(err)
	}
	return tests
}

// TestSeedDemoClasses_Postgres_MigratesOnlyUntouchedLegacyContent: DB seed từ bản cũ được nâng lên đề chấm được khi seed lại,
// nhưng chỉ phần còn y nguyên seed cũ. Đề giáo viên đã sửa, test case họ thêm và code bài nộp không bị đụng; seed lại lần nữa
// không đổi gì.
func TestSeedDemoClasses_Postgres_MigratesOnlyUntouchedLegacyContent(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	s := NewSeeder(db)
	users := createDemoClassUsers(t, s)
	courses := seedDemoCoursesOnce(t, s, users)
	if err := s.SeedDemoClasses(users, courses); err != nil {
		t.Fatalf("seed lần 1: %v", err)
	}

	// Top 5: nguyên trạng seed cũ (pandas, test mô tả) + một test giáo viên tự thêm.
	top5 := demoAssignmentByTitle(t, s, "Top 5 sản phẩm bán chạy")
	putLegacyContent(t, s, top5)
	teacherTest := model.TestCase{AssignmentID: top5.ID, Input: "giáo viên thêm", ExpectedOutput: "giữ nguyên", DisplayOrder: 9}
	if err := db.Create(&teacherTest).Error; err != nil {
		t.Fatal(err)
	}
	var sub model.Submission
	if err := db.Where("assignment_id = ?", top5.ID).First(&sub).Error; err != nil {
		t.Fatalf("bài nộp demo: %v", err)
	}
	const studentCode = "print('bài làm thật của học viên')\n"
	if err := db.Model(&model.Submission{}).Where("id = ?", sub.ID).Update("code", studentCode).Error; err != nil {
		t.Fatal(err)
	}
	// Màn hình Flutter: 3 test mô tả cũ + test giáo viên thêm; spec mới không có test.
	screen := demoAssignmentByTitle(t, s, "Màn hình danh sách khoá học")
	putLegacyContent(t, s, screen)
	screenTeacher := model.TestCase{AssignmentID: screen.ID, Input: "tiêu chí riêng", ExpectedOutput: "của giáo viên", DisplayOrder: 4}
	if err := db.Create(&screenTeacher).Error; err != nil {
		t.Fatal(err)
	}
	// Dự án nhỏ: seed cũ nhưng giáo viên đã sửa đề và một test.
	report := demoAssignmentByTitle(t, s, "Dự án nhỏ: Báo cáo doanh thu theo tháng")
	putLegacyContent(t, s, report)
	const editedDesc = "Đề giáo viên tự viết lại"
	if err := db.Model(&model.Assignment{}).Where("id = ?", report.ID).Update("description", editedDesc).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.TestCase{}).Where("assignment_id = ? AND display_order = 1", report.ID).
		Update("expected_output", "giáo viên sửa").Error; err != nil {
		t.Fatal(err)
	}

	for run := 2; run <= 3; run++ {
		if err := s.SeedDemoClasses(users, courses); err != nil {
			t.Fatalf("seed lần %d: %v", run, err)
		}
	}

	spec := demoSpecByTitle(t, top5.Title)
	got := demoAssignmentByTitle(t, s, top5.Title)
	if got.Description != spec.Description || got.StarterCode != spec.StarterCode {
		t.Errorf("Top 5: đề/code mẫu seed cũ chưa được nâng: %q", got.Description)
	}
	tests := activeTestCases(t, s, top5.ID)
	if len(tests) != len(spec.TestCases)+1 {
		t.Fatalf("Top 5: %d test, muốn %d test spec + 1 test giáo viên", len(tests), len(spec.TestCases))
	}
	for i, want := range spec.TestCases {
		tc := tests[i]
		if tc.DisplayOrder != i+1 || tc.Input != want[0] || tc.ExpectedOutput != want[1] || tc.IsHidden != (i == len(spec.TestCases)-1) {
			t.Errorf("Top 5 test %d = (%d, %q, %q, ẩn=%v), muốn spec", i+1, tc.DisplayOrder, tc.Input, tc.ExpectedOutput, tc.IsHidden)
		}
	}
	if last := tests[len(tests)-1]; last.ID != teacherTest.ID || last.Input != teacherTest.Input {
		t.Errorf("test giáo viên thêm bị đổi: %+v", last)
	}
	if err := db.First(&sub, "id = ?", sub.ID).Error; err != nil {
		t.Fatal(err)
	}
	if sub.Code != studentCode {
		t.Errorf("code bài nộp bị ghi đè: %q", sub.Code)
	}

	screenTests := activeTestCases(t, s, screen.ID)
	if len(screenTests) != 1 || screenTests[0].ID != screenTeacher.ID {
		t.Errorf("Màn hình Flutter: phải chỉ còn test giáo viên thêm, còn %d test", len(screenTests))
	}
	if got := demoAssignmentByTitle(t, s, screen.Title); got.Description != demoCourseListScreenDescription {
		t.Errorf("Màn hình Flutter: đề seed cũ chưa được nâng")
	}

	got = demoAssignmentByTitle(t, s, report.Title)
	if got.Description != editedDesc {
		t.Errorf("đề giáo viên đã sửa bị ghi đè: %q", got.Description)
	}
	reportTests := activeTestCases(t, s, report.ID)
	if len(reportTests) == 0 || reportTests[0].ExpectedOutput != "giáo viên sửa" {
		t.Errorf("test giáo viên đã sửa bị ghi đè")
	}
	reportSpec := demoSpecByTitle(t, report.Title)
	for i := 1; i < len(reportTests) && i < len(reportSpec.TestCases); i++ {
		if reportTests[i].Input != reportSpec.TestCases[i][0] {
			t.Errorf("test %d còn nguyên seed cũ của Dự án nhỏ phải được nâng", i+1)
		}
	}
}

// TestSyncScaleAssignmentContent_Postgres: dòng do seed quy mô lớn sinh (theo UUID) còn y nguyên seed cũ được nâng lên ngân
// hàng bài hiện tại; dòng đã bị sửa hoặc không thuộc seed giữ nguyên; chạy lại là no-op.
func TestSyncScaleAssignmentContent_Postgres(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	user := model.User{Email: "scale-sync@demo.com", PasswordHash: "x", UserName: "qa-seed-" + uuid.NewString()[:8]}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	task := scaleTasks["devops-cloud"][0]
	old := legacyScaleExercises[task.Title]
	legacyRow := func(desc string) model.Assignment {
		return model.Assignment{Title: task.Title, Description: desc, Language: pq.StringArray{task.Lang}, StarterCode: old.StarterCode, Type: "homework"}
	}
	seeded, edited, other := legacyRow(old.Description), legacyRow("giáo viên sửa đề"), legacyRow(old.Description)
	for _, a := range []*model.Assignment{&seeded, &edited, &other} {
		if err := db.Create(a).Error; err != nil {
			t.Fatal(err)
		}
	}
	tc := model.TestCase{AssignmentID: seeded.ID, Input: old.Tests[0][0], ExpectedOutput: old.Tests[0][1], DisplayOrder: 1}
	sub := model.Submission{AssignmentID: seeded.ID, UserID: user.ID, Language: task.Lang, Code: old.Solution, Verdict: model.VerdictAccepted}
	if err := db.Create(&tc).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&sub).Error; err != nil {
		t.Fatal(err)
	}

	// Hàng do seed sinh: seeded + edited (other không nằm trong rows nên không thuộc seed).
	newRow := func(a model.Assignment) model.Assignment {
		a.Description, a.StarterCode = task.Desc, task.Starter
		return a
	}
	wantTC := tc
	wantTC.Input, wantTC.ExpectedOutput, wantTC.IsHidden = task.Tests[0][0], task.Tests[0][1], false
	wantSub := sub
	wantSub.Code = task.Solution
	rows := &scaleAssignmentRows{assignments: []model.Assignment{newRow(seeded), newRow(edited)},
		tests: []model.TestCase{wantTC}, submissions: []model.Submission{wantSub}}

	stats := scaleStats{}
	if err := syncScaleAssignmentContent(&scaleTx{db: db, stats: stats}, rows); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if stats["sync_assignment_content"] != 1 || stats["sync_test_case_content"] != 1 || stats["sync_submission_code"] != 1 {
		t.Fatalf("lần 1 phải nâng đúng 1 dòng mỗi bảng: %v", stats)
	}
	read := func(id uuid.UUID) model.Assignment {
		var a model.Assignment
		if err := db.First(&a, "id = ?", id).Error; err != nil {
			t.Fatal(err)
		}
		return a
	}
	if a := read(seeded.ID); a.Description != task.Desc || a.StarterCode != task.Starter {
		t.Errorf("bài seed còn nguyên chưa được nâng: %q", a.Description)
	}
	if a := read(edited.ID); a.Description != "giáo viên sửa đề" {
		t.Errorf("bài giáo viên đã sửa bị ghi đè: %q", a.Description)
	}
	if a := read(other.ID); a.Description != old.Description {
		t.Errorf("bài không do seed sinh bị ghi đè: %q", a.Description)
	}
	var gotTC model.TestCase
	if err := db.First(&gotTC, "id = ?", tc.ID).Error; err != nil {
		t.Fatal(err)
	}
	if gotTC.Input != task.Tests[0][0] || gotTC.ExpectedOutput != task.Tests[0][1] {
		t.Errorf("test case chưa được nâng: %q -> %q", gotTC.Input, gotTC.ExpectedOutput)
	}
	var gotSub model.Submission
	if err := db.First(&gotSub, "id = ?", sub.ID).Error; err != nil {
		t.Fatal(err)
	}
	if gotSub.Code != task.Solution {
		t.Errorf("code bài nộp do seed sinh chưa được nâng: %q", gotSub.Code)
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

package seeds

// Ngân hàng đề code (demo_code_bank_data.go) và các spec dùng nó phải hợp lệ theo đúng luật máy chấm/cuộc thi, nếu không
// seed sẽ tạo bài mà editor không nộp được hoặc test không bao giờ qua. Không cần DB.

import (
	"testing"
	"unicode/utf8"

	"github.com/google/uuid"
	"study.com/v1/internal/service"
)

func TestDemoCodeBank_DeHopLeTheoLuatCuocThi(t *testing.T) {
	if len(demoCodeBank) < 25 {
		t.Fatalf("ngân hàng đề chỉ có %d bài, cần đa dạng (≥ 25)", len(demoCodeBank))
	}
	seen := map[string]bool{}
	byDifficulty := map[string]int{}
	for _, p := range demoCodeBank {
		if seen[p.Slug] {
			t.Errorf("slug trùng %q", p.Slug)
		}
		seen[p.Slug] = true
		byDifficulty[p.Difficulty]++
		if n := utf8.RuneCountInString(p.Title); n < 2 || n > 255 {
			t.Errorf("%s: tiêu đề dài %d ký tự", p.Slug, n)
		}
		if p.Points < 1 || p.Points > 1000 || p.Statement == "" || p.Solution == "" {
			t.Errorf("%s: thiếu đề/lời giải hoặc điểm ngoài 1-1000", p.Slug)
		}
		if len(p.Tests) < 1 || len(p.Tests) > 10 {
			t.Errorf("%s: %d test, cần 1-10", p.Slug, len(p.Tests))
			continue
		}
		if p.Tests[0].Hidden {
			t.Errorf("%s: test đầu phải công khai (web lấy làm ví dụ và stdin mặc định)", p.Slug)
		}
		hidden := 0
		for i, tc := range p.Tests {
			if tc.Output == "" || len(tc.Input) > 16000 || len(tc.Output) > 16000 {
				t.Errorf("%s test %d: output rỗng hoặc vượt 16000 ký tự", p.Slug, i+1)
			}
			if tc.Hidden {
				hidden++
			}
		}
		if hidden == 0 {
			t.Errorf("%s: cần ít nhất một test ẩn", p.Slug)
		}
	}
	for _, d := range []string{"EASY", "MEDIUM", "HARD"} {
		if byDifficulty[d] < 5 {
			t.Errorf("chỉ có %d đề %s, cần ≥ 5 mỗi mức", byDifficulty[d], d)
		}
	}
}

func TestDemoCodePractice_SpecTroDungDeVaNgonNguChamDuoc(t *testing.T) {
	for _, c := range demoCodeContestSpecs {
		if len(c.Problems) < 1 || len(c.Problems) > 10 {
			t.Errorf("cuộc thi %s có %d bài, cần 1-10", c.Slug, len(c.Problems))
		}
		if c.EndOffset <= c.StartOffset || c.DurationMinutes < 1 {
			t.Errorf("cuộc thi %s: lịch hoặc thời lượng sai", c.Slug)
		}
		for _, slug := range c.Problems {
			if _, err := demoCodeProblemBySlug(slug); err != nil {
				t.Error(err)
			}
		}
	}
	for _, lang := range demoCodeHomeworkLanguages {
		if _, ok := service.CodeLanguageID(lang); !ok {
			t.Errorf("ngôn ngữ %q của bài về nhà không chấm được", lang)
		}
	}
}

// Bộ bài code về nhà theo lớp: 8 đề khác nhau mỗi lớp, cố định theo id lớp, các lớp lệch nhau, và chỉ một phần số lớp có bài
// quá hạn / hẹn giờ (trước đây mọi lớp cùng 8 đề, học viên học 7 lớp thấy 7 bài "Quá hạn" giống hệt nhau).
func TestDemoCodeHomeworkFor_MoiLopBoDeKhacNhauVaOnDinh(t *testing.T) {
	const classes = 300
	sets := map[string]bool{}
	overdue, scheduled := 0, 0
	for i := 0; i < classes; i++ {
		id := uuid.New()
		slots := demoCodeHomeworkFor(id)
		if len(slots) != demoCodeHomeworkPerClass {
			t.Fatalf("lớp %s có %d bài, muốn %d", id, len(slots), demoCodeHomeworkPerClass)
		}
		seen, key := map[string]bool{}, ""
		for j, s := range slots {
			if seen[s.Problem.Slug] {
				t.Fatalf("lớp %s trùng đề %s", id, s.Problem.Slug)
			}
			seen[s.Problem.Slug] = true
			key += s.Problem.Slug + ","
			if again := demoCodeHomeworkFor(id)[j]; again.Problem.Slug != s.Problem.Slug || again.DueDays != s.DueDays || again.Scheduled != s.Scheduled {
				t.Fatalf("lớp %s: bộ bài không ổn định giữa hai lần gọi", id)
			}
			if s.DueDays < 0 {
				overdue++
			}
			if s.Scheduled {
				scheduled++
			}
		}
		sets[key] = true
	}
	if len(sets) < 20 {
		t.Errorf("chỉ có %d bộ đề khác nhau cho %d lớp, các lớp phải lệch nhau", len(sets), classes)
	}
	if overdue == 0 || overdue > classes/2 {
		t.Errorf("%d/%d lớp có bài quá hạn, muốn có nhưng không quá nửa", overdue, classes)
	}
	if scheduled == 0 || scheduled > classes*3/4 {
		t.Errorf("%d/%d lớp có bài hẹn giờ, muốn có nhưng không phải mọi lớp", scheduled, classes)
	}
}

package seeds

import (
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"gorm.io/datatypes"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// demoCodeProblem: một đề stdin/stdout của ngân hàng đề (demo_code_bank_data.go, sinh bởi
// scripts/seed_code_bank/gen_code_bank.py). Đầu ra mong đợi được sinh bằng cách chạy Solution và đã chạy lại trên Judge0.
type demoCodeProblem struct {
	Slug, Title, Difficulty              string
	Points                               int
	Statement, InputFormat, OutputFormat string
	Solution                             string
	Tests                                []demoCodeTest
}

type demoCodeTest struct {
	Input, Output string
	Hidden        bool
}

// fullStatement: web chỉ hiện description (và test công khai làm ví dụ) nên định dạng vào/ra nằm luôn trong đề.
func (p demoCodeProblem) fullStatement() string {
	return p.Statement + "\n\nĐầu vào: " + p.InputFormat + "\nĐầu ra: " + p.OutputFormat
}

// demoCodeProblemBySlug tra đề trong ngân hàng; slug sai là lỗi lập trình nên trả lỗi để seed dừng sớm.
func demoCodeProblemBySlug(slug string) (demoCodeProblem, error) {
	for _, p := range demoCodeBank {
		if p.Slug == slug {
			return p, nil
		}
	}
	return demoCodeProblem{}, fmt.Errorf("code bank: không có đề %q", slug)
}

type demoCodeContestSpec struct {
	Slug, Title, Description, Teacher string
	StartOffset, EndOffset            time.Duration // so với lúc seed; ghi lại mỗi lần chạy để phase luôn đúng
	DurationMinutes                   int
	Problems                          []string // slug trong ngân hàng đề, tối đa 10 bài
}

const demoCodeDay = 24 * time.Hour

var demoCodeContestSpecs = []demoCodeContestSpec{
	{Slug: "luyen-code-co-ban", Title: "Luyện code mỗi ngày · Cơ bản", Teacher: "teacher1@demo.com",
		Description: "8 bài nhập môn: điều kiện, vòng lặp, chuỗi, số học. Làm bằng Python, JavaScript, C++, Java… tuỳ thích.",
		StartOffset: -2 * demoCodeDay, EndOffset: 30 * demoCodeDay, DurationMinutes: 240,
		Problems: []string{"chan-le", "max-cua-day", "dem-nguyen-am", "dao-chuoi", "fizzbuzz", "so-nguyen-to", "xep-loai-hoc-luc", "doi-giay"}},
	{Slug: "thu-thach-chuoi-mang", Title: "Thử thách Chuỗi & Mảng", Teacher: "teacher2@demo.com",
		Description: "7 bài mức trung bình về chuỗi, mảng, ngăn xếp, hai con trỏ. Có test ẩn kiểm tra biên và dữ liệu lớn.",
		StartOffset: -1 * demoCodeDay, EndOffset: 14 * demoCodeDay, DurationMinutes: 180,
		Problems: []string{"chuoi-doi-xung", "ngoac-hop-le", "tan-suat-tu", "so-lon-thu-hai", "tong-day-con-lon-nhat", "hai-so-co-tong", "gop-khoang"}},
	{Slug: "giai-thuat-nang-cao", Title: "Giải thuật Nâng cao · Quy hoạch động & Đồ thị", Teacher: "teacher1@demo.com",
		Description: "6 bài khó: dãy con tăng, cái túi, Dijkstra, BFS mê cung, sắp xếp tô-pô, khoảng cách sửa chuỗi.",
		StartOffset: -3 * time.Hour, EndOffset: 14 * demoCodeDay, DurationMinutes: 240,
		Problems: []string{"day-con-tang-dai-nhat", "cai-tui", "duong-di-ngan-nhat", "me-cung-bfs", "thu-tu-mon-hoc", "khoang-cach-sua"}},
	{Slug: "sprint-code-60-phut", Title: "Sprint code 60 phút", Teacher: "teacher2@demo.com",
		Description: "4 bài từ dễ đến khó trong 60 phút kể từ lúc bấm bắt đầu. Dùng để thử đồng hồ đếm ngược và nộp sát giờ.",
		StartOffset: -1 * time.Hour, EndOffset: 7 * demoCodeDay, DurationMinutes: 60,
		Problems: []string{"nam-nhuan", "sang-nguyen-to", "xoay-ma-tran", "chia-go"}},
	{Slug: "dau-truong-code-mua-4", Title: "Đấu trường Code Mùa 4 (sắp mở)", Teacher: "teacher1@demo.com",
		Description: "Vòng loại mùa 4, mở sau 3 ngày. Đăng ký trước để nhận nhắc lịch.",
		StartOffset: 3 * demoCodeDay, EndOffset: 4 * demoCodeDay, DurationMinutes: 120,
		Problems: []string{"tong-chu-so", "chuan-hoa-ho-ten", "thanh-phan-lien-thong", "leo-cau-thang", "ngoac-hop-le"}},
}

// SeedDemoCodePractice seed bài code thật để thử editor và máy chấm: các cuộc thi CODING đang mở / sắp mở và bài tập
// code về nhà cho các lớp demo đang hoạt động. Idempotent: cuộc thi theo slug, bài thi theo (cuộc thi, thứ tự), bài tập
// theo (lớp, tiêu đề), test case theo (bài tập, thứ tự). Đề, test và bài nộp chỉ tạo một lần, không bị ghi đè; riêng lịch
// (hạn nộp, giờ công bố, giờ mở cuộc thi) tính lại theo hôm nay mỗi lần seed như các bài demo khác.
func (s *Seeder) SeedDemoCodePractice(users map[string]model.User) error {
	admin := users["admin@demo.com"]
	now := time.Now()
	for _, spec := range demoCodeContestSpecs {
		teacher := users[spec.Teacher]
		if teacher.ID == uuid.Nil || admin.ID == uuid.Nil {
			return fmt.Errorf("code contest %s: thiếu tài khoản %s hoặc admin", spec.Slug, spec.Teacher)
		}
		if err := s.upsertDemoCodeContest(spec, teacher.ID, admin.ID, now); err != nil {
			return err
		}
	}
	n, err := s.seedDemoCodeHomework(now)
	if err != nil {
		return err
	}
	log.Printf("Seeded %d code contests and %d code homework assignments\n", len(demoCodeContestSpecs), n)
	return nil
}

func (s *Seeder) upsertDemoCodeContest(spec demoCodeContestSpec, teacherID, adminID uuid.UUID, now time.Time) error {
	start, end := now.Add(spec.StartOffset), now.Add(spec.EndOffset)
	reviewed := now.Add(-3 * demoCodeDay)
	c := model.Contest{Slug: spec.Slug, Title: spec.Title, Description: ptr(spec.Description), Type: model.ContestTypeCoding,
		Status: model.ContestStatusPublished, StartTime: start, EndTime: end, DurationMinutes: ptr(spec.DurationMinutes),
		IsPublic: true, CreatedBy: teacherID, ReviewedBy: &adminID, ReviewedAt: &reviewed}
	if err := s.db.Where("slug = ?", spec.Slug).Assign(map[string]interface{}{"start_time": start, "end_time": end}).
		Attrs(c).FirstOrCreate(&c).Error; err != nil {
		return fmt.Errorf("seed code contest %s: %w", spec.Slug, err)
	}
	for i, slug := range spec.Problems {
		p, err := demoCodeProblemBySlug(slug)
		if err != nil {
			return err
		}
		tests := make([]dto.ContestCodeTest, len(p.Tests))
		for j, t := range p.Tests {
			tests[j] = dto.ContestCodeTest{Input: t.Input, ExpectedOutput: t.Output, Hidden: t.Hidden}
		}
		raw, err := json.Marshal(tests)
		if err != nil {
			return err
		}
		row := model.ContestProblem{ContestID: c.ID, Title: p.Title, Description: p.fullStatement(), Type: model.ContestProblemTypeCode,
			Difficulty: model.ContestProblemDifficulty(p.Difficulty), Points: p.Points, DisplayOrder: i, TimeLimit: ptr(2),
			MemoryLimit: ptr(256), InputFormat: ptr(p.InputFormat), OutputFormat: ptr(p.OutputFormat),
			SampleInput: ptr(p.Tests[0].Input), SampleOutput: ptr(p.Tests[0].Output), TestCases: datatypes.JSON(raw)}
		if err := s.db.Where("contest_id = ? AND display_order = ?", c.ID, i).Attrs(row).FirstOrCreate(&row).Error; err != nil {
			return fmt.Errorf("seed code contest %s problem %s: %w", spec.Slug, slug, err)
		}
	}
	return nil
}

// demoCodeHomeworkPlan: đề và hạn nộp (ngày so với hôm nay) của bài code về nhà. Có đủ trạng thái để thử: còn hạn, sắp
// hết hạn, đã quá hạn nhưng cho nộp muộn, và một bài hẹn giờ công bố (is_published + start_time tương lai: cách app biểu
// diễn trạng thái "scheduled").
var demoCodeHomeworkPlan = []struct {
	Slug      string
	DueDays   int
	Scheduled bool
}{
	{"fizzbuzz", 7, false}, {"so-nguyen-to", 3, false}, {"chuoi-doi-xung", 10, false}, {"ngoac-hop-le", 1, false},
	{"tong-day-con-lon-nhat", 14, false}, {"gop-khoang", -2, false}, {"day-con-tang-dai-nhat", 21, false}, {"me-cung-bfs", 30, true},
}

// demoCodeHomeworkLanguages: mọi ngôn ngữ đều có trong CodeLanguageID nên máy chấm chạy được; học viên chọn trong editor.
// Python đứng đầu vì editor nạp starter_code (viết bằng Python) làm code ban đầu.
var demoCodeHomeworkLanguages = pq.StringArray{"python", "javascript", "cpp", "java", "go"}

const demoCodeStarter = "import sys\n\ndata = sys.stdin.read().split()\n# TODO: đọc dữ liệu từ data và in kết quả ra màn hình\n"

// seedDemoCodeHomework gắn bộ bài code về nhà vào lớp active do tài khoản @demo.com tạo (gồm lớp của seed scale) và đã
// khai giảng. Không đụng lớp của người thật hay bộ dữ liệu khác trên DB dùng chung; lớp chưa khai giảng không nhận bài đã
// quá hạn (bài quá hạn còn kích hoạt thông báo cho phụ huynh).
func (s *Seeder) seedDemoCodeHomework(now time.Time) (int, error) {
	var classes []model.Class
	if err := s.db.Joins("JOIN users ON users.id = classes.created_by").
		Where("classes.status = ? AND users.email LIKE ? AND (classes.start_date IS NULL OR classes.start_date <= ?)",
			"active", "%@demo.com", demoToday()).
		Find(&classes).Error; err != nil {
		return 0, fmt.Errorf("list demo classes: %w", err)
	}
	count := 0
	for _, class := range classes {
		for _, plan := range demoCodeHomeworkPlan {
			p, err := demoCodeProblemBySlug(plan.Slug)
			if err != nil {
				return count, err
			}
			if err := s.upsertDemoCodeHomework(class, p, plan.DueDays, plan.Scheduled, now); err != nil {
				return count, err
			}
			count++
		}
	}
	return count, nil
}

func (s *Seeder) upsertDemoCodeHomework(class model.Class, p demoCodeProblem, dueDays int, scheduled bool, now time.Time) error {
	title := "Luyện code: " + p.Title
	due := demoWallClock(demoToday(), dueDays, 23, 59)
	difficulty := map[string]model.AssignmentDifficulty{"EASY": "easy", "MEDIUM": "medium", "HARD": "hard"}[p.Difficulty]
	a := model.Assignment{ClassID: &class.ID, Title: title, Description: p.fullStatement(), Difficulty: difficulty,
		Language: demoCodeHomeworkLanguages, StarterCode: demoCodeStarter, TimeLimit: 2, MemoryLimit: 256,
		IsPublished: true, EndTime: &due, AllowLateSubmission: true, Type: "homework"}
	if scheduled {
		a.StartTime = ptr(now.Add(2 * demoCodeDay)) // hẹn giờ công bố sau 2 ngày
	} else {
		a.PublishedAt = ptr(now.Add(-7 * demoCodeDay))
	}
	schedule := map[string]interface{}{"end_time": due, "published_at": a.PublishedAt, "start_time": a.StartTime, "is_published": true}
	if err := s.db.Where("class_id = ? AND title = ?", class.ID, title).Attrs(a).Assign(schedule).FirstOrCreate(&a).Error; err != nil {
		return fmt.Errorf("seed code homework %q for class %s: %w", title, class.ID, err)
	}
	for i, t := range p.Tests {
		row := model.TestCase{AssignmentID: a.ID, Input: t.Input, ExpectedOutput: t.Output, IsHidden: t.Hidden, DisplayOrder: i + 1}
		if err := s.db.Where("assignment_id = ? AND display_order = ?", a.ID, i+1).Attrs(row).FirstOrCreate(&row).Error; err != nil {
			return fmt.Errorf("seed test case %d of %q: %w", i+1, title, err)
		}
	}
	return nil
}

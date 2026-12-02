package seeds

import (
	"fmt"
	"math/rand"
	"strings"
	"time"

	"github.com/lib/pq"
	"study.com/v1/internal/model"
)

// demo_scale_courses.go — dựng 40 khoá học mới (chương, bài học, nội dung) từ scaleCourseSpec.
// Khoá chỉ có video mẫu (cùng URL/độ dài như khoá demo cũ) và bài đọc; không có quiz/bài tập code trong bài học.

type scaleCurriculum struct {
	sections []model.Section
	lessons  []model.Lesson
	contents []model.LessonContent
	tags     []map[string]interface{}
}

var scaleAudienceByCategory = map[string][]string{
	"lap-trinh-web":    {"Sinh viên CNTT muốn đi làm frontend/backend", "Người chuyển ngành sang lập trình web"},
	"lap-trinh-mobile": {"Lập trình viên muốn làm ứng dụng di động", "Sinh viên làm đồ án ứng dụng mobile"},
	"khoa-hoc-du-lieu": {"Người muốn làm Data Analyst/Data Scientist", "Nhân sự văn phòng cần xử lý dữ liệu hiệu quả hơn"},
	"devops-cloud":     {"Lập trình viên backend muốn hiểu vận hành", "Kỹ sư hệ thống chuyển sang DevOps"},
	"thiet-ke-ui-ux":   {"Người mới học thiết kế giao diện", "Lập trình viên frontend muốn thiết kế tốt hơn"},
	"lap-trinh-game":   {"Người mê game muốn tự làm game", "Sinh viên CNTT quan tâm ngành game"},
}

var scaleReqByLevel = map[string]string{
	"beginner":     "Không yêu cầu kiến thức nền, chỉ cần máy tính có kết nối Internet",
	"intermediate": "Đã nắm kiến thức lập trình cơ bản (biến, hàm, vòng lặp)",
	"advanced":     "Đã có kinh nghiệm làm dự án thực tế trong lĩnh vực này",
}

// buildScaleCourses dựng khoá học mới, gán giáo viên cùng lĩnh vực và ngày xuất bản rải đều trong 6 tháng qua.
func (w *scaleWorld) buildScaleCourses() ([]model.Course, *scaleCurriculum) {
	r := scaleRand("courses")
	specs := append(append([]scaleCourseSpec{}, scaleCourseSpecsWebMobile...), scaleCourseSpecsDataOpsDesign...)
	byCat := map[int][]*scaleUser{}
	for _, t := range w.teachers {
		byCat[t.Interest] = append(byCat[t.Interest], t)
	}
	used := map[int]int{}
	var rows []model.Course
	cur := &scaleCurriculum{}
	for _, sp := range specs {
		cat := scaleCategoryIndex(sp.Cat)
		pool := byCat[cat]
		teacher := pool[used[cat]%len(pool)]
		used[cat]++
		created := scaleUniformTime(r, teacher.User.CreatedAt.AddDate(0, 0, 3), w.now.AddDate(0, 0, -16))
		pub := scaleLater(created, time.Duration(scaleBetween(r, 2, 20))*24*time.Hour, w.now.AddDate(0, 0, -12))
		row, sc := w.newScaleCourse(r, sp, teacher, created, pub)
		w.addScaleCurriculum(r, cur, sp, sc)
		row.TotalLessons = len(sc.Lessons)
		for _, l := range sc.Lessons {
			row.TotalDurationMins += l.Mins
		}
		rows = append(rows, row)
		w.courses = append(w.courses, sc)
	}
	return rows, cur
}

func scaleCategoryIndex(slug string) int {
	for i, s := range scaleCategorySlugs {
		if s == slug {
			return i
		}
	}
	return 0
}

func (w *scaleWorld) newScaleCourse(r *rand.Rand, sp scaleCourseSpec, t *scaleUser, created, pub time.Time) (model.Course, *scaleCourse) {
	topics := strings.Split(sp.Topics, "|")
	objectives := []string{}
	for _, tp := range topics[:3] {
		objectives = append(objectives, "Thành thạo: "+tp)
	}
	objectives = append(objectives, "Hoàn thành dự án thực tế: "+sp.Project)
	catID := w.base.categories[sp.Cat]
	c := model.Course{
		InstructorID: t.User.ID, CategoryID: &catID, Title: sp.Title, Slug: sp.Slug,
		ShortDescription: ptr(sp.Short), Description: ptr(sp.Desc),
		ThumbnailURL: ptr(fmt.Sprintf("https://picsum.photos/seed/%s/800/450", sp.Slug)),
		Level:        sp.Level, Language: "vi", Price: money(sp.Price), Status: model.CourseStatusPublished,
		PublishedAt: &pub, IsFree: sp.Price == 0, DeliveryMode: model.CourseDeliveryModeSelfPaced,
		Requirements: pq.StringArray{scaleReqByLevel[sp.Level]}, Objectives: pq.StringArray(objectives),
		TargetAudience: pq.StringArray(scaleAudienceByCategory[sp.Cat]),
	}
	if sp.Cohort {
		c.DeliveryMode = model.CourseDeliveryModeCohort
	}
	price := sp.Price
	if sp.Discount > 0 {
		d := money(sp.Discount)
		exp := w.now.AddDate(0, 0, scaleBetween(r, 14, 60))
		c.DiscountPrice, c.DiscountExpiresAt = &d, &exp
		price = sp.Discount
	}
	c.ID, c.CreatedAt, c.UpdatedAt = scaleID("course", sp.Slug), created, pub
	pop := (0.6 + r.Float64()) * (map[bool]float64{true: 1.0, false: 1.35}[sp.Cohort])
	if sp.Price == 0 {
		pop *= 8
	} else if sp.Price <= 450000 {
		pop *= 1.4
	}
	sc := &scaleCourse{ID: c.ID, InstructorID: t.User.ID, Teacher: t, Slug: sp.Slug, Title: sp.Title, CategorySlug: sp.Cat,
		Price: price, Free: sp.Price == 0, Cohort: sp.Cohort, PublishedAt: pub, Popularity: pop, Topics: topics, Project: sp.Project}
	return c, sc
}

// addScaleCurriculum sinh chương/bài học: Giới thiệu -> Nền tảng -> Chuyên sâu -> Dự án cuối khoá.
func (w *scaleWorld) addScaleCurriculum(r *rand.Rand, cur *scaleCurriculum, sp scaleCourseSpec, sc *scaleCourse) {
	topics := strings.Split(sp.Topics, "|")
	half := (len(topics) + 1) / 2
	type item struct{ title, kind string }
	groups := []struct {
		title string
		items []item
	}{
		{"Giới thiệu và chuẩn bị", []item{{"Giới thiệu khoá học", "video"}, {"Cài đặt môi trường và công cụ", "video"}}},
		{"Kiến thức nền tảng", nil},
		{"Thực hành chuyên sâu", nil},
		{"Dự án cuối khoá", []item{{"Dự án: " + sp.Project, "video"}, {"Bài đọc: Tổng kết và hướng đi tiếp theo", "article"}}},
	}
	for i, tp := range topics {
		kind := "video"
		if scaleChance(r, 0.28) {
			kind, tp = "article", "Bài đọc: "+tp
		}
		g := 1
		if i >= half {
			g = 2
		}
		groups[g].items = append(groups[g].items, item{tp, kind})
	}
	for si, g := range groups {
		sec := model.Section{BaseModel: model.BaseModel{ID: scaleID("section", sc.Slug, fmt.Sprint(si)), CreatedAt: sc.PublishedAt, UpdatedAt: sc.PublishedAt},
			CourseID: sc.ID, Title: g.title, DisplayOrder: si + 1}
		cur.sections = append(cur.sections, sec)
		for li, it := range g.items {
			mins := scaleBetween(r, 8, 28)
			if it.kind == "article" {
				mins = scaleBetween(r, 4, 12)
			}
			l := model.Lesson{ID: scaleID("lesson", sc.Slug, fmt.Sprint(si), fmt.Sprint(li)), SectionID: sec.ID, Title: it.title,
				DisplayOrder: li + 1, DurationMins: mins, IsPreview: si == 0 && li == 0, IsMandatory: true}
			l.CreatedAt, l.UpdatedAt = sc.PublishedAt, sc.PublishedAt
			content := model.LessonContent{ID: scaleID("content", l.ID.String()), LessonID: l.ID, Type: it.kind, Title: ptr(it.title),
				Duration: mins * 60, IsMandatory: true, DisplayOrder: 1}
			content.CreatedAt, content.UpdatedAt = sc.PublishedAt, sc.PublishedAt
			if it.kind == "video" {
				content.VideoURL, content.Duration = ptr(demoVideoURL), demoVideoDurationSeconds
			} else {
				content.ArticleBody = ptr(scaleArticleBody(r, sp.Title, strings.TrimPrefix(it.title, "Bài đọc: ")))
			}
			cur.lessons = append(cur.lessons, l)
			cur.contents = append(cur.contents, content)
			sc.Lessons = append(sc.Lessons, scaleLesson{ID: l.ID, Title: it.title, Mins: mins, Type: it.kind, Mandatory: true, Section: si + 1})
		}
	}
	for _, name := range strings.Split(sp.Tags, ",") {
		if id, ok := w.base.tags[strings.TrimSpace(name)]; ok && name != "" {
			cur.tags = append(cur.tags, map[string]interface{}{"course_id": sc.ID, "tag_id": id})
		}
	}
}

// scaleArticleBody: nội dung Markdown của bài đọc, ba khuôn khác nhau để các bài không giống hệt nhau.
func scaleArticleBody(r *rand.Rand, course, topic string) string {
	switch r.Intn(3) {
	case 0:
		return fmt.Sprintf("## %s\n\nTrong bài này chúng ta tìm hiểu **%s** trong khoá \"%s\".\n\n### Ý chính cần nhớ\n\n- Hiểu khái niệm trước khi học cú pháp hay công cụ.\n- Tự gõ lại ví dụ thay vì sao chép.\n- Ghi lại những chỗ chưa rõ để hỏi ở mục Hỏi đáp của bài học.\n\n### Bài tập nhỏ\n\nHãy áp dụng nội dung bài vào dự án của bạn và ghi lại kết quả, chia sẻ trong phần thảo luận để giảng viên góp ý.", topic, topic, course)
	case 1:
		return fmt.Sprintf("# %s\n\n> Bài đọc bổ trợ cho khoá \"%s\".\n\nKhi mới học, nhiều bạn thường bỏ qua phần **%s** vì thấy nó \"chưa dùng ngay\". Thực tế đây là phần giúp bạn tránh lỗi khi dự án lớn dần.\n\n1. Đọc lướt toàn bài để nắm bức tranh chung.\n2. Làm ví dụ đi kèm và thay đổi từng tham số để quan sát kết quả.\n3. Tóm tắt lại bằng lời của bạn trong 3-5 câu.\n\n**Lưu ý:** nếu gặp lỗi, hãy đọc kỹ thông báo lỗi trước khi tìm kiếm trên mạng.", topic, course, topic)
	default:
		return fmt.Sprintf("## Tóm tắt: %s\n\n**%s** là một trong những nội dung quan trọng của khoá \"%s\". Phần này gom lại các điểm chính để bạn ôn tập nhanh.\n\n- Khái niệm cốt lõi và khi nào nên dùng\n- Sai lầm thường gặp và cách tránh\n- Gợi ý luyện tập thêm sau giờ học\n\nThời gian đọc khoảng vài phút. Hãy quay lại bài này trước khi làm dự án cuối khoá.", topic, topic, course)
	}
}

// insertScaleCatalog ghi khoá học, thẻ, chương, bài học và nội dung bài học.
func (w *scaleWorld) insertScaleCatalog(t *scaleTx) error {
	rows, cur := w.courseRows, w.curriculum
	steps := []func() error{
		func() error { return scaleInsert(t, "courses", rows) },
		func() error { return scaleInsert(t, "sections", cur.sections) },
		func() error { return scaleInsert(t, "lessons", cur.lessons) },
		func() error { return scaleInsert(t, "lesson_contents", cur.contents) },
		func() error {
			if len(cur.tags) == 0 {
				return nil
			}
			res := t.db.Table("course_tags").Clauses(onConflictDoNothing()).CreateInBatches(cur.tags, scaleBatchSize)
			t.stats["course_tags"] += res.RowsAffected
			return res.Error
		},
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

package seeds

import (
	"fmt"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/utils"
)

// demo_scale_world.go — trạng thái dựng trong bộ nhớ của SeedDemoScale: dữ liệu sinh ra trước, ghi xuống DB sau theo
// từng phần (mỗi phần một transaction), nên số lượt gọi DB chỉ phụ thuộc số lô chứ không phụ thuộc số dòng.

// scaleUser: một tài khoản sinh ra cùng các hệ số hành vi dùng để dựng ghi danh/tiến độ.
type scaleUser struct {
	User      model.User
	Person    scalePerson
	Role      string  // STUDENT | TEACHER | PARENT
	Diligence float64 // 0..1: mức chăm học, quyết định tốc độ hoàn thành bài
	Interest  int     // chỉ số danh mục quan tâm (scaleCategorySlugs)
	Org       int     // chỉ số tổ chức, -1 nếu không thuộc tổ chức nào
	Prof      int     // giáo viên: chỉ số mẫu hồ sơ trong scaleTeacherProfiles[Interest]
	Years     int     // giáo viên: số năm kinh nghiệm
}

// scaleLesson: một bài học của khoá (dùng để dựng tiến độ).
type scaleLesson struct {
	ID        uuid.UUID
	Title     string
	Mins      int
	Type      string // video | article | livestream | exercise
	Mandatory bool
	Section   int
}

// scaleCourse: một khoá học trong danh mục (khoá demo có sẵn hoặc khoá mới sinh).
type scaleCourse struct {
	ID           uuid.UUID
	InstructorID uuid.UUID
	Teacher      *scaleUser // nil với khoá demo có sẵn
	Slug, Title  string
	CategorySlug string
	Price        int64 // giá hiệu lực (đã trừ khuyến mãi)
	Free, Cohort bool
	PublishedAt  time.Time
	Popularity   float64
	Lessons      []scaleLesson
	Project      string
	Topics       []string // chủ đề bài học, dùng làm chủ đề buổi học của lớp
	Existing     bool
	Classes      []*scaleClass
}

// scaleBase: dữ liệu tra cứu nạp một lần từ DB (không có truy vấn từng dòng).
type scaleBase struct {
	categories   map[string]uuid.UUID
	tags         map[string]uuid.UUID
	sysRoles     map[string]uuid.UUID
	achievements map[string]uuid.UUID
	adminID      uuid.UUID
	passwordHash string
	existing     []*scaleCourse
}

type scaleWorld struct {
	// now: 00:00 hôm nay (giờ Việt Nam) — mốc tựa của MỌI dữ liệu sinh ra, nên cấu trúc dữ liệu chỉ phụ thuộc vào
	// khoảng cách tới mốc này chứ không phụ thuộc giờ chạy; live: giờ thật, chỉ dùng cho vài mốc "vừa xong".
	now, start, live time.Time
	base             *scaleBase
	students         []*scaleUser
	teachers         []*scaleUser
	parents          []*scaleUser
	kids             []*scaleUser // học sinh nhỏ tuổi, được liên kết phụ huynh
	orgs             []model.Organization
	courses          []*scaleCourse // khoá có sẵn + khoá mới
	plan             *scalePlan
	rels             []model.ParentStudentRelation
	courseRows       []model.Course
	curriculum       *scaleCurriculum
	classes          []*scaleClass
	sessions         []model.ClassSession
	attendance       []model.SessionAttendance
	lives            []model.LivestreamSession
	assigns          *scaleAssignmentRows
	payouts          []model.InstructorPayout
	reviews          *scaleReviewRows
	engage           *scaleEngagement
	notices          []model.Notification
	talk             *scaleDiscussionRows
	orders           *scaleOrders
	learn            *scaleLearning
}

// demoScaleExistingCourseSlugs: 5 khoá của SeedDemoCourses, cũng được học viên quy mô lớn ghi danh.
var demoScaleExistingCourseSlugs = []string{
	"react-nextjs-tu-co-ban-den-nang-cao", "python-cho-khoa-hoc-du-lieu", "flutter-mobile-development",
	"docker-kubernetes-thuc-chien", "git-github-cho-nguoi-moi-bat-dau",
}

func (s *Seeder) loadScaleBase() (*scaleBase, error) {
	b := &scaleBase{categories: map[string]uuid.UUID{}, tags: map[string]uuid.UUID{}, sysRoles: map[string]uuid.UUID{}, achievements: map[string]uuid.UUID{}}
	var cats []model.Category
	if err := s.db.Find(&cats).Error; err != nil {
		return nil, fmt.Errorf("scale base categories: %w", err)
	}
	catSlugByID := map[uuid.UUID]string{}
	for _, c := range cats {
		b.categories[c.Slug] = c.ID
		catSlugByID[c.ID] = c.Slug
	}
	var tags []model.Tag
	if err := s.db.Find(&tags).Error; err != nil {
		return nil, fmt.Errorf("scale base tags: %w", err)
	}
	for _, t := range tags {
		b.tags[t.Name] = t.ID
	}
	var roles []model.SystemRole
	if err := s.db.Find(&roles).Error; err != nil {
		return nil, fmt.Errorf("scale base roles: %w", err)
	}
	for _, r := range roles {
		b.sysRoles[r.Name] = r.ID
	}
	var achs []model.Achievement
	if err := s.db.Find(&achs).Error; err != nil {
		return nil, fmt.Errorf("scale base achievements: %w", err)
	}
	for _, a := range achs {
		b.achievements[a.Slug] = a.ID
	}
	var admin model.User
	if err := s.db.Where("email = ?", "admin@demo.com").First(&admin).Error; err != nil {
		return nil, fmt.Errorf("scale base admin (chạy SeedDemoData trước): %w", err)
	}
	b.adminID = admin.ID
	hash, err := utils.HashPassword(DemoPassword)
	if err != nil {
		return nil, fmt.Errorf("scale base password hash: %w", err)
	}
	b.passwordHash = hash
	if err := s.loadScaleExistingCourses(b, catSlugByID); err != nil {
		return nil, err
	}
	return b, nil
}

func (s *Seeder) loadScaleExistingCourses(b *scaleBase, catSlugByID map[uuid.UUID]string) error {
	var courses []model.Course
	if err := s.db.Where("slug IN ?", demoScaleExistingCourseSlugs).Order("slug").Find(&courses).Error; err != nil {
		return fmt.Errorf("scale base courses: %w", err)
	}
	byID := map[uuid.UUID]*scaleCourse{}
	for i := range courses {
		c := &courses[i]
		sc := &scaleCourse{ID: c.ID, InstructorID: c.InstructorID, Slug: c.Slug, Title: c.Title, Existing: true,
			Price: c.EffectivePrice().IntPart(), Free: c.IsFree, Cohort: c.DeliveryMode == model.CourseDeliveryModeCohort,
			PublishedAt: time.Now().AddDate(0, 0, -40), Popularity: 2.2, Project: "dự án cuối khoá"}
		if c.PublishedAt != nil {
			sc.PublishedAt = *c.PublishedAt
		}
		if c.CategoryID != nil {
			sc.CategorySlug = catSlugByID[*c.CategoryID]
		}
		byID[c.ID] = sc
		b.existing = append(b.existing, sc)
	}
	type row struct {
		CourseID  uuid.UUID
		LessonID  uuid.UUID
		Mins      int
		Mandatory bool
		Type      string
		Sec       int
		Title     string
	}
	var rows []row
	err := s.db.Raw(`SELECT s.course_id, l.id AS lesson_id, l.title, l.duration_minutes AS mins, l.is_mandatory AS mandatory,
			COALESCE((SELECT lc.type FROM lesson_contents lc WHERE lc.lesson_id = l.id ORDER BY lc.display_order LIMIT 1), 'video') AS type,
			s.display_order AS sec
		FROM lessons l JOIN sections s ON s.id = l.section_id
		WHERE s.course_id IN ? AND s.deleted_at IS NULL
		ORDER BY s.course_id, s.display_order, l.display_order`, demoScaleCourseIDs(b.existing)).Scan(&rows).Error
	if err != nil {
		return fmt.Errorf("scale base lessons: %w", err)
	}
	for _, r := range rows {
		c := byID[r.CourseID]
		c.Lessons = append(c.Lessons, scaleLesson{ID: r.LessonID, Title: r.Title, Mins: r.Mins, Type: r.Type, Mandatory: r.Mandatory, Section: r.Sec})
		c.Topics = append(c.Topics, r.Title)
	}
	return nil
}

func demoScaleCourseIDs(cs []*scaleCourse) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(cs))
	for _, c := range cs {
		ids = append(ids, c.ID)
	}
	return ids
}

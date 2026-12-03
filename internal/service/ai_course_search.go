package service

// search_courses: tìm khoá học cho trợ lý AI. Lọc quyền và bộ lọc có cấu trúc nằm trong SQL (chỉ khoá đã xuất bản, chưa
// xoá, không thuộc giảng viên đang bị khoá phí sàn — đúng các cổng của cửa hàng công khai), sau đó mới chấm điểm khớp từ
// khoá không dấu và (tuỳ chọn) xếp hạng ngữ nghĩa. Khoá nháp/chờ duyệt/ngừng bán không bao giờ vào tập ứng viên.

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

const (
	aiCourseCandidateLimit = 400 // số khoá tối đa đọc từ SQL sau khi lọc
	aiCourseRerankTop      = 50  // số ứng viên đầu được xếp hạng ngữ nghĩa
)

type aiCourseRow struct {
	ID                uuid.UUID
	Slug              string
	Title             string
	ShortDescription  *string
	Description       *string
	Level             string
	DeliveryMode      string
	Price             decimal.Decimal
	DiscountPrice     *decimal.Decimal
	DiscountExpiresAt *time.Time
	IsFree            bool
	AverageRating     decimal.Decimal
	TotalReviews      int
	TotalStudents     int
	TotalLessons      int
	TotalDurationMins int            `gorm:"column:total_duration_minutes"`
	Objectives        pq.StringArray `gorm:"type:text[]"`
	TargetAudience    pq.StringArray `gorm:"type:text[]"`
	UpdatedAt         time.Time
	InstructorID      uuid.UUID
	InstructorName    string
	CategoryName      *string
	Tags              *string

	lexical  float64
	semantic float64
	score    float64
}

type aiCourseFilter struct {
	query, level, format, category string
	minPrice, maxPrice, minRating  *float64
	isFree                         *bool
	limit                          int
}

func aiCourseFilterFromArgs(args aiToolArgs) (aiCourseFilter, error) {
	f := aiCourseFilter{query: aiClip(args.str("query"), 300), level: strings.ToLower(args.str("level")), format: strings.ToLower(args.str("format")),
		category: args.str("category"), minPrice: args.float("min_price"), maxPrice: args.float("max_price"), minRating: args.float("min_rating"),
		isFree: args.boolean("is_free"), limit: args.intIn("limit", 5, 1, 10)}
	switch f.level {
	case "", "beginner", "intermediate", "advanced", "all_levels":
	default:
		return f, aiToolErr(AIToolInvalidArgs, "Trình độ phải là beginner, intermediate, advanced hoặc all_levels.")
	}
	switch f.format {
	case "", "any":
		f.format = "any"
	case "self_paced", "class":
	default:
		return f, aiToolErr(AIToolInvalidArgs, "Hình thức phải là self_paced, class hoặc any.")
	}
	return f, nil
}

// publicCourseRows: tập ứng viên sau các cổng công khai + bộ lọc có cấu trúc. Mọi giá trị người dùng đi qua tham số ràng buộc.
func (s *AIPlatformToolService) publicCourseRows(ctx context.Context, f aiCourseFilter) ([]aiCourseRow, error) {
	q := s.d.DB.WithContext(ctx).Table("courses").
		Select(`courses.id, courses.slug, courses.title, courses.short_description, courses.description, courses.level, courses.delivery_mode,
			courses.price, courses.discount_price, courses.discount_expires_at, courses.is_free, courses.average_rating, courses.total_reviews,
			courses.total_students, courses.total_lessons, courses.total_duration_minutes, courses.objectives, courses.target_audience,
			courses.updated_at, courses.instructor_id, COALESCE(NULLIF(u.full_name, ''), u.user_name) AS instructor_name,
			cat.name AS category_name,
			(SELECT string_agg(t.name, ' ') FROM course_tags ct JOIN tags t ON t.id = ct.tag_id WHERE ct.course_id = courses.id) AS tags`).
		Joins("JOIN users u ON u.id = courses.instructor_id AND u.deleted_at IS NULL").
		Joins("LEFT JOIN categories cat ON cat.id = courses.category_id").
		Where("courses.deleted_at IS NULL AND courses.status = ?", model.CourseStatusPublished).
		Where("NOT " + repository.CourseOfLockedPartnerSQL)
	if f.level != "" {
		q = q.Where("courses.level IN ?", []string{f.level, "all_levels"})
	}
	if f.isFree != nil {
		q = q.Where("courses.is_free = ?", *f.isFree)
	}
	if f.minPrice != nil {
		q = q.Where("courses.price >= ?", *f.minPrice)
	}
	if f.maxPrice != nil {
		q = q.Where("courses.price <= ?", *f.maxPrice)
	}
	if f.minRating != nil {
		q = q.Where("courses.average_rating >= ?", *f.minRating)
	}
	switch f.format {
	case "self_paced":
		q = q.Where("courses.delivery_mode = 'self_paced'")
	case "class":
		// Học theo lớp: phải còn lớp đang mở chưa kết thúc (chỗ trống được kiểm lại bằng ClassSelectionService).
		q = q.Where(`courses.delivery_mode = 'cohort' AND EXISTS (SELECT 1 FROM classes cl WHERE cl.course_id = courses.id
			AND cl.deleted_at IS NULL AND cl.status = 'active' AND (cl.end_date IS NULL OR cl.end_date >= ?))`, s.today().Format(aiToolDateLayout))
	}
	var rows []aiCourseRow
	err := q.Order("courses.average_rating DESC, courses.total_students DESC, courses.created_at DESC").Limit(aiCourseCandidateLimit).Scan(&rows).Error
	return rows, err
}

func (r *aiCourseRow) searchText() string {
	return strings.Join([]string{r.Title, aiStrPtr(r.ShortDescription), aiStrPtr(r.CategoryName), aiStrPtr(r.Tags),
		strings.Join(r.Objectives, ". "), strings.Join(r.TargetAudience, ". "), aiClip(aiPlainText(aiStrPtr(r.Description)), 600)}, "\n")
}

// aiWordText chuẩn hoá văn bản thành các từ không dấu cách nhau một dấu cách, có dấu cách đầu để so khớp theo đầu từ.
func aiWordText(parts ...string) string {
	return " " + strings.Join(aiFoldTokens(strings.Join(parts, " ")), " ")
}

// lexicalScore: điểm khớp từ khoá không dấu theo ĐẦU TỪ ("lap" khớp "lap trinh", không khớp "tap"), tiêu đề nặng nhất;
// khớp nguyên cụm trong tiêu đề được cộng thêm.
func (r *aiCourseRow) lexicalScore(tokens []string, phrase string) float64 {
	if len(tokens) == 0 {
		return 0
	}
	fields := []struct {
		text   string
		weight float64
	}{
		{aiWordText(r.Title), 5},
		{aiWordText(aiStrPtr(r.CategoryName), aiStrPtr(r.Tags)), 3},
		{aiWordText(aiStrPtr(r.ShortDescription)), 2},
		{aiWordText(strings.Join(r.Objectives, " "), strings.Join(r.TargetAudience, " ")), 2},
		{aiWordText(r.InstructorName), 2},
		{aiWordText(aiPlainText(aiStrPtr(r.Description))), 1},
	}
	score := 0.0
	for _, tok := range tokens {
		for _, f := range fields {
			if strings.Contains(f.text, " "+tok) {
				score += f.weight
				break // mỗi từ chỉ tính ở trường nặng nhất nó xuất hiện
			}
		}
	}
	if phrase != "" && len(tokens) > 1 && strings.Contains(fields[0].text, " "+phrase) {
		score += 6
	}
	return score / float64(len(tokens))
}

// toolSearchCourses: xem chú thích đầu tệp. for_child_id chỉ nhận con đang liên kết của phụ huynh gọi tool.
func (s *AIPlatformToolService) toolSearchCourses(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	if s.d.DB == nil {
		return nil, errAIToolDependency
	}
	f, err := aiCourseFilterFromArgs(args)
	if err != nil {
		return nil, err
	}
	out := map[string]interface{}{}
	learner := actor.UserID
	youngLearner, showEnrolled := false, true
	if args.str("for_child_id") != "" {
		child, canViewProgress, err := s.linkedChild(ctx, actor, args)
		if err != nil {
			return nil, err
		}
		// Khoá con đã ghi danh là tiến độ học của con: chỉ đánh dấu khi liên kết có can_view_progress.
		learner, showEnrolled = child.ID, canViewProgress
		forChild := map[string]interface{}{"child_id": child.ID, "name": aiChildName(child)}
		if child.DateOfBirth != nil {
			age := aiAgeYears(*child.DateOfBirth, s.now())
			forChild["age"] = age
			youngLearner = age > 0 && age <= 12
		}
		out["for_child"] = forChild
	}

	rows, err := s.publicCourseRows(ctx, f)
	if err != nil {
		return nil, err
	}
	if cat := utils.FoldVietnamese(f.category); cat != "" {
		kept := rows[:0]
		for _, r := range rows {
			if strings.Contains(utils.FoldVietnamese(aiStrPtr(r.CategoryName)+" "+aiStrPtr(r.Tags)), cat) {
				kept = append(kept, r)
			}
		}
		rows = kept
	}

	tokens := aiFoldTokens(f.query)
	matched := len(tokens) == 0
	for i := range rows {
		rows[i].lexical = rows[i].lexicalScore(tokens, strings.Join(tokens, " "))
		rows[i].score = rows[i].lexical
		if youngLearner && f.level == "" && (rows[i].Level == "beginner" || rows[i].Level == "all_levels") {
			rows[i].score += 0.5 // trẻ nhỏ: ưu tiên nhẹ khoá nhập môn khi phụ huynh không chọn trình độ
		}
		matched = matched || rows[i].lexical > 0
	}
	// Ổn định: SQL đã xếp theo đánh giá rồi số học viên, nên điểm bằng nhau giữ thứ tự đó.
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].score > rows[j].score })
	ranking := "lexical"
	if len(tokens) > 0 && s.semanticRerank(ctx, f.query, rows) {
		ranking, matched = "semantic", true
	} else if len(tokens) > 0 {
		// Không có ngữ nghĩa: chỉ giữ khoá thật sự khớp từ khoá; không khớp gì thì trả khoá nổi bật và nói rõ.
		if matched {
			kept := rows[:0]
			for _, r := range rows {
				if r.lexical > 0 {
					kept = append(kept, r)
				}
			}
			rows = kept
		}
	}

	enrolled := map[uuid.UUID]bool{}
	if showEnrolled {
		enrolled = s.enrolledCourseIDs(ctx, learner)
	}
	results := make([]map[string]interface{}, 0, f.limit)
	for i := range rows {
		if len(results) == f.limit {
			break
		}
		r := &rows[i]
		if f.format == "class" && s.d.ClassSelection != nil {
			if open, err := s.d.ClassSelection.HasOpenClassWithSeat(ctx, r.ID); err != nil || !open {
				continue
			}
		}
		results = append(results, r.card(enrolled[r.ID], s.now()))
	}
	out["results"], out["ranking"], out["total_candidates"] = results, ranking, len(rows)
	if !matched {
		out["no_keyword_match"] = true // kết quả là khoá nổi bật theo bộ lọc, không khớp từ khoá đã hỏi
	}
	return out, nil
}

func (r *aiCourseRow) card(enrolled bool, now time.Time) map[string]interface{} {
	price, _ := r.Price.Float64()
	rating, _ := r.AverageRating.Float64()
	card := map[string]interface{}{
		"course_id": r.ID, "slug": r.Slug, "title": r.Title, "level": r.Level, "format": aiCourseFormat(r.DeliveryMode),
		"price": price, "is_free": r.IsFree, "rating": rating, "total_reviews": r.TotalReviews, "total_students": r.TotalStudents,
		"total_lessons": r.TotalLessons, "total_duration_minutes": r.TotalDurationMins,
		"teacher": map[string]interface{}{"teacher_id": r.InstructorID, "name": r.InstructorName},
	}
	if r.DiscountPrice != nil && (r.DiscountExpiresAt == nil || r.DiscountExpiresAt.After(now)) {
		card["discount_price"], _ = r.DiscountPrice.Float64()
	}
	if short := aiStrPtr(r.ShortDescription); short != "" {
		card["short_description"] = aiClip(short, 300)
	}
	if cat := aiStrPtr(r.CategoryName); cat != "" {
		card["category"] = cat
	}
	if len(r.Objectives) > 0 {
		card["objectives"] = aiCompact([]string(r.Objectives[:min(len(r.Objectives), 4)]))
	}
	if len(r.TargetAudience) > 0 {
		card["target_audience"] = aiCompact([]string(r.TargetAudience[:min(len(r.TargetAudience), 3)]))
	}
	if enrolled {
		card["already_enrolled"] = true
	}
	return card
}

// linkedChild: con đang liên kết (active) của phụ huynh gọi tool, kèm cờ can_view_progress của liên kết; vai trò khác
// hoặc chưa liên kết -> not_linked.
func (s *AIPlatformToolService) linkedChild(ctx context.Context, actor AIActor, args aiToolArgs) (*model.User, bool, error) {
	childID, err := args.id("for_child_id", "học sinh")
	if err != nil {
		return nil, false, err
	}
	if actor.Role != "PARENT" || s.d.ParentStudents == nil {
		return nil, false, aiToolErr(AIToolNotLinked, "Chỉ phụ huynh đã liên kết mới tìm khoá học cho học sinh này.")
	}
	link, err := verifyParentChildRelation(ctx, s.d.ParentStudents, actor.UserID, childID)
	if err != nil {
		return nil, false, err
	}
	var child model.User
	if err := s.d.DB.WithContext(ctx).First(&child, "id = ?", childID).Error; err != nil {
		return nil, false, err
	}
	return &child, link.CanViewProgress, nil
}

func (s *AIPlatformToolService) enrolledCourseIDs(ctx context.Context, userID uuid.UUID) map[uuid.UUID]bool {
	var ids []uuid.UUID
	out := map[uuid.UUID]bool{}
	if err := s.d.DB.WithContext(ctx).Model(&model.Enrollment{}).Where("user_id = ?", userID).Pluck("course_id", &ids).Error; err != nil {
		return out
	}
	for _, id := range ids {
		out[id] = true
	}
	return out
}

func aiAgeYears(birth, now time.Time) int {
	age := now.Year() - birth.Year()
	if now.YearDay() < birth.YearDay() {
		age--
	}
	return age
}

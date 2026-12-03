package service

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/utils"
)

// Tool khám phá công khai: tổng quan khoá học và hồ sơ giảng viên. Chỉ dữ liệu mà trang công khai đã hiện.

// courseDetail tải chi tiết khoá theo id hoặc slug qua CourseService (nơi quyết định ai xem được khoá chưa xuất bản).
// Khoá ẩn với người gọi, khoá của đối tác đang tạm khoá và khoá không tồn tại đều thành not_found.
func (s *AIPlatformToolService) courseDetail(ctx context.Context, actor AIActor, ref string) (*dto.CourseDetailDTO, error) {
	if s.d.Course == nil {
		return nil, errAIToolDependency
	}
	if ref == "" {
		return nil, aiToolErr(AIToolInvalidArgs, "Thiếu mã hoặc đường dẫn (slug) của khoá học.")
	}
	var (
		detail *dto.CourseDetailDTO
		err    error
	)
	if id, parseErr := uuid.Parse(ref); parseErr == nil {
		detail, err = s.d.Course.GetCourseByID(ctx, id, actor.UserID, actor.IsAdmin())
	} else {
		detail, err = s.d.Course.GetCourseBySlug(ctx, ref, actor.UserID, actor.IsAdmin())
	}
	if errors.Is(err, ErrPartnerLocked) {
		return nil, aiToolErr(AIToolNotFound, "Không tìm thấy khoá học.")
	}
	return detail, err
}

func aiCourseFormat(deliveryMode string) string {
	if deliveryMode == "cohort" {
		return "class"
	}
	return "self_paced"
}

// aiCourseCard: thông tin công khai của một khoá (dùng chung cho tổng quan và kết quả tìm kiếm).
func aiCourseCard(c *dto.CourseResponseDTO) map[string]interface{} {
	price, _ := c.Price.Float64()
	rating, _ := c.AverageRating.Float64()
	card := map[string]interface{}{
		"course_id": c.ID, "slug": c.Slug, "title": c.Title, "level": c.Level, "format": aiCourseFormat(c.DeliveryMode),
		"price": price, "is_free": c.IsFree, "rating": rating, "total_reviews": c.TotalReviews, "total_students": c.TotalStudents,
		"total_lessons": c.TotalLessons, "total_duration_minutes": c.TotalDurationMins,
	}
	if c.DiscountPrice != nil {
		card["discount_price"], _ = c.DiscountPrice.Float64()
	}
	if short := aiStrPtr(c.ShortDescription); short != "" {
		card["short_description"] = aiClip(short, 300)
	}
	if c.Instructor != nil {
		card["teacher"] = map[string]interface{}{"teacher_id": c.Instructor.ID, "name": c.Instructor.Name}
	}
	if c.Category != nil {
		card["category"] = c.Category.Name
	}
	return card
}

// toolCourseOverview: mô tả, mục tiêu, học phí, đánh giá, giảng viên và đề cương (chỉ tiêu đề + cờ học thử).
// Không có nội dung bài, video, tài liệu hay câu hỏi.
func (s *AIPlatformToolService) toolCourseOverview(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	detail, err := s.courseDetail(ctx, actor, args.str("course"))
	if err != nil {
		return nil, err
	}
	out := aiCourseCard(&detail.CourseResponseDTO)
	out["language"], out["status"], out["viewer_enrolled"] = detail.Language, detail.Status, detail.IsEnrolled
	if desc := aiStrPtr(detail.Description); desc != "" {
		out["description"] = aiClip(aiPlainText(desc), 1500)
	}
	for key, list := range map[string][]string{"objectives": detail.Objectives, "requirements": detail.Requirements, "target_audience": detail.TargetAudience} {
		if len(list) > 0 {
			out[key] = aiCompact(list)
		}
	}
	outline := make([]map[string]interface{}, 0, len(detail.Sections))
	for _, sec := range detail.Sections {
		lessons := make([]map[string]interface{}, 0, len(sec.Lessons))
		for _, l := range sec.Lessons {
			lessons = append(lessons, map[string]interface{}{"lesson_id": l.ID, "title": l.Title, "is_free_preview": l.IsPreview,
				"duration_minutes": l.DurationMins})
		}
		outline = append(outline, map[string]interface{}{"section": sec.Title, "lessons": lessons})
	}
	out["outline"] = outline
	if detail.DeliveryMode == "cohort" && s.d.ClassSelection != nil {
		// Lớp đang mở là thông tin công khai của khoá đã xuất bản; lỗi (khoá chưa xuất bản) thì bỏ qua mục này.
		if classes, err := s.d.ClassSelection.OpenClasses(ctx, detail.ID, actor.UserID); err == nil {
			out["open_classes"] = aiOpenClassRows(classes)
		}
	}
	return out, nil
}

func aiOpenClassRows(classes []dto.OpenClassDTO) []map[string]interface{} {
	rows := make([]map[string]interface{}, 0, len(classes))
	for _, c := range classes {
		row := map[string]interface{}{"class_id": c.ID, "name": c.Name, "is_full": c.IsFull, "student_count": c.StudentCount}
		if c.StartDate != nil {
			row["start_date"] = *c.StartDate
		}
		if c.EndDate != nil {
			row["end_date"] = *c.EndDate
		}
		if c.SeatsLeft != nil {
			row["seats_left"] = *c.SeatsLeft
		}
		if len(c.Schedules) > 0 {
			row["schedules"] = aiCompact(c.Schedules)
		}
		teachers := make([]string, 0, len(c.Teachers))
		for _, t := range c.Teachers {
			teachers = append(teachers, t.FullName)
		}
		if len(teachers) > 0 {
			row["teachers"] = teachers
		}
		rows = append(rows, row)
	}
	return rows
}

// ---------------------------------------------------------------------------------------------
// Hồ sơ giảng viên
// ---------------------------------------------------------------------------------------------

func aiTeacherProfileView(p *dto.PublicTeacherPageDTO) map[string]interface{} {
	name := aiStrPtr(p.FullName)
	if name == "" {
		name = p.UserName
	}
	out := map[string]interface{}{"teacher_id": p.ID, "name": name, "is_verified": p.IsVerified}
	if p.ProfileHidden {
		out["profile_hidden"] = true // giảng viên không công khai hồ sơ: chỉ còn tên và khoá đã xuất bản
	}
	for key, v := range map[string]*string{"bio": p.Bio, "specialization": p.Specialization, "education": p.Education, "department": p.Department} {
		if text := aiStrPtr(v); text != "" {
			out[key] = aiClip(aiPlainText(text), 800)
		}
	}
	if p.ExperienceYears != nil {
		out["experience_years"] = *p.ExperienceYears
	}
	if p.Stats != nil {
		out["stats"] = aiCompact(p.Stats)
	}
	courses := make([]map[string]interface{}, 0, len(p.Courses))
	for _, c := range p.Courses {
		courses = append(courses, aiRename(aiCompactMap(c, "published_at"), "id", "course_id"))
	}
	out["courses"] = aiCapRows(courses, 12)
	return out
}

type aiTeacherCandidate struct {
	ID       uuid.UUID
	FullName *string
	UserName string
}

// teacherIDsByName tìm giảng viên theo tên (không dấu, không phân biệt hoa thường) trong những người đang có khoá đã
// xuất bản hoặc đang được gán dạy lớp. Chỉ trả id; hồ sơ luôn đọc qua PublicTeacherProfileService.
func (s *AIPlatformToolService) teacherIDsByName(ctx context.Context, name string) ([]uuid.UUID, error) {
	tokens := aiFoldTokens(name)
	if s.d.DB == nil || len(tokens) == 0 {
		return nil, nil
	}
	var candidates []aiTeacherCandidate
	err := s.d.DB.WithContext(ctx).Raw(`
		SELECT u.id, u.full_name, u.user_name FROM users u
		WHERE u.deleted_at IS NULL AND (
			EXISTS (SELECT 1 FROM courses c WHERE c.instructor_id = u.id AND c.status = 'published' AND c.deleted_at IS NULL)
			OR EXISTS (SELECT 1 FROM teacher_classes tc JOIN classes cl ON cl.id = tc.class_id AND cl.deleted_at IS NULL WHERE tc.teacher_id = u.id))
		ORDER BY u.created_at LIMIT 2000`).Scan(&candidates).Error
	if err != nil {
		return nil, err
	}
	type scored struct {
		id    uuid.UUID
		score int
	}
	var hits []scored
	for _, c := range candidates {
		folded := " " + utils.FoldVietnamese(aiStrPtr(c.FullName)+" "+c.UserName) + " "
		score := 0
		for _, tok := range tokens {
			if strings.Contains(folded, " "+tok+" ") {
				score += 2
			} else if strings.Contains(folded, tok) {
				score++
			}
		}
		// Phải khớp mọi từ của tên được hỏi (ít nhất theo chuỗi con) để không trả nhầm người.
		if score >= len(tokens) && aiContainsAll(folded, tokens) {
			hits = append(hits, scored{c.ID, score})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	ids := make([]uuid.UUID, 0, 3)
	for _, h := range hits {
		if len(ids) == 3 {
			break
		}
		ids = append(ids, h.id)
	}
	return ids, nil
}

func aiContainsAll(folded string, tokens []string) bool {
	for _, tok := range tokens {
		if !strings.Contains(folded, tok) {
			return false
		}
	}
	return true
}

// toolTeacherProfile: hồ sơ CÔNG KHAI của giảng viên theo id hoặc tên (cùng dữ liệu trang giảng viên công khai).
func (s *AIPlatformToolService) toolTeacherProfile(ctx context.Context, _ AIActor, args aiToolArgs) (interface{}, error) {
	if s.d.TeacherProfile == nil {
		return nil, errAIToolDependency
	}
	ref := args.str("teacher")
	if ref == "" {
		return nil, aiToolErr(AIToolInvalidArgs, "Thiếu mã hoặc tên giảng viên.")
	}
	if id, err := uuid.Parse(ref); err == nil {
		page, err := s.d.TeacherProfile.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		return aiTeacherProfileView(page), nil
	}
	ids, err := s.teacherIDsByName(ctx, ref)
	if err != nil {
		return nil, err
	}
	matches := make([]map[string]interface{}, 0, len(ids))
	for _, id := range ids {
		if page, err := s.d.TeacherProfile.Get(ctx, id); err == nil && page != nil {
			matches = append(matches, aiTeacherProfileView(page))
		}
	}
	switch len(matches) {
	case 0:
		return nil, aiToolErr(AIToolNotFound, "Không tìm thấy giảng viên phù hợp với tên này.")
	case 1:
		return matches[0], nil
	}
	return map[string]interface{}{"matches": matches}, nil
}

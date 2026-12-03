package service

// Số liệu tổng hợp theo khoá học cho giảng viên (sĩ số ghi danh, ghi danh mới, tỉ lệ hoàn thành, doanh thu), dùng
// chung cho tool get_my_course_stats của AI trợ lý và payload Studio. Chỉ số tổng hợp: không tên, email hay thanh
// toán của từng học viên.
//
// Phạm vi khoá do CHÍNH hàm này quyết theo danh tính, không theo tham số của model: giảng viên chỉ thấy khoá mình
// sở hữu (courses.instructor_id) hoặc dạy ở lớp được phân công (teacher_classes). Doanh thu chỉ cho khoá MÌNH SỞ
// HỮU và dùng đúng công thức ví giảng viên (phần sau phí nền tảng, bỏ đơn hoàn tiền), nên khớp trang Ví.
// Quản trị hệ thống (admin) xem được mọi khoá nhưng phải chỉ rõ khoá.

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/repository"
)

const (
	courseStatsLimit     = 30
	courseStatsPeriod30  = "30d"
	courseStatsPeriod90  = "90d"
	courseStatsPeriodAll = "all"
)

// CourseStatsEarnings: doanh thu của một khoá, tiền VND (phần giảng viên nhận sau phí nền tảng).
type CourseStatsEarnings struct {
	Total         float64 `json:"total"`
	InPeriod      float64 `json:"in_period"`
	PaidOrders    int64   `json:"paid_orders"`
	PaidInPeriod  int64   `json:"paid_orders_in_period"`
	Currency      string  `json:"currency"`
	AfterPlatform bool    `json:"after_platform_fee"`
}

// CourseStat: số liệu một khoá. Earnings nil = người hỏi không phải chủ khoá (không được xem doanh thu).
type CourseStat struct {
	CourseID          string               `json:"course_id"`
	Title             string               `json:"title"`
	Status            string               `json:"status"`
	Role              string               `json:"role"` // owner | assigned
	EnrolledStudents  int64                `json:"enrolled_students"`
	NewEnrollments    int64                `json:"new_enrollments"`
	CompletedStudents int64                `json:"completed_students"`
	CompletionRatePct *float64             `json:"completion_rate_percentage,omitempty"`
	Earnings          *CourseStatsEarnings `json:"earnings,omitempty"`
}

type CourseStatsResult struct {
	Period       string       `json:"period"`
	PeriodLabel  string       `json:"period_label"`
	Since        string       `json:"since,omitempty"`
	GeneratedOn  string       `json:"generated_on"`
	Courses      []CourseStat `json:"courses"`
	EarningsNote string       `json:"earnings_note,omitempty"`
}

type courseStatsRow struct {
	ID           uuid.UUID
	Title        string
	Slug         string
	Status       string
	InstructorID uuid.UUID
}

// TeacherCourseStatsReader đọc số liệu qua DB và kho ví (công thức doanh thu SSOT).
type TeacherCourseStatsReader struct {
	db     *gorm.DB
	wallet *repository.WalletRepository
	now    func() time.Time
}

func NewTeacherCourseStatsReader(db *gorm.DB) *TeacherCourseStatsReader {
	return &TeacherCourseStatsReader{db: db, wallet: repository.NewWalletRepository(db), now: time.Now}
}

// ParseCourseStatsPeriod đổi 30d|90d|all (rỗng = 30d) sang mốc bắt đầu; ok=false khi giá trị không hợp lệ.
func ParseCourseStatsPeriod(raw string, now time.Time) (period string, since *time.Time, ok bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", courseStatsPeriod30:
		t := now.AddDate(0, 0, -30)
		return courseStatsPeriod30, &t, true
	case courseStatsPeriod90:
		t := now.AddDate(0, 0, -90)
		return courseStatsPeriod90, &t, true
	case courseStatsPeriodAll:
		return courseStatsPeriodAll, nil, true
	}
	return "", nil, false
}

func courseStatsPeriodLabel(period string) string {
	switch period {
	case courseStatsPeriod90:
		return "90 ngày gần nhất"
	case courseStatsPeriodAll:
		return "toàn thời gian"
	}
	return "30 ngày gần nhất"
}

// TeacherCourses: khoá giảng viên sở hữu hoặc dạy ở lớp được phân công, mới cập nhật trước. ref (id hoặc slug, có thể
// rỗng) được lọc ngay trong SQL trước LIMIT để khoá cũ vẫn tìm ra khi giảng viên có hơn courseStatsLimit khoá.
func (r *TeacherCourseStatsReader) TeacherCourses(ctx context.Context, teacherID uuid.UUID, ref string) ([]courseStatsRow, error) {
	ref = strings.TrimSpace(ref)
	var rows []courseStatsRow
	err := r.db.WithContext(ctx).Raw(`
SELECT co.id, co.title, co.slug, co.status, co.instructor_id
  FROM courses co
 WHERE co.deleted_at IS NULL
   AND (@ref = '' OR co.slug = @ref OR co.id::text = lower(@ref))
   AND (co.instructor_id = @teacher
        OR EXISTS (SELECT 1 FROM classes cl JOIN teacher_classes tc ON tc.class_id = cl.id
                    WHERE cl.course_id = co.id AND cl.deleted_at IS NULL AND tc.teacher_id = @teacher))
 ORDER BY co.updated_at DESC
 LIMIT @limit`, map[string]interface{}{"teacher": teacherID, "ref": ref, "limit": courseStatsLimit}).Scan(&rows).Error
	return rows, err
}

// CoursesByIDs: khoá theo id, không lọc quyền (chỉ dùng cho admin hoặc id đã qua bộ lọc quyền).
func (r *TeacherCourseStatsReader) CoursesByIDs(ctx context.Context, ids []uuid.UUID) ([]courseStatsRow, error) {
	var rows []courseStatsRow
	if len(ids) == 0 {
		return rows, nil
	}
	err := r.db.WithContext(ctx).Raw(`SELECT id, title, slug, status, instructor_id FROM courses WHERE deleted_at IS NULL AND id IN ? ORDER BY updated_at DESC LIMIT ?`,
		ids, courseStatsLimit).Scan(&rows).Error
	return rows, err
}

// CourseByRef: một khoá theo id hoặc slug, không lọc quyền (chỉ cho admin hoặc để đối chiếu với tập khoá của giảng viên).
func (r *TeacherCourseStatsReader) CourseByRef(ctx context.Context, ref string) (*courseStatsRow, error) {
	ref = strings.TrimSpace(ref)
	var rows []courseStatsRow
	query := r.db.WithContext(ctx).Table("courses").Select("id, title, slug, status, instructor_id").Where("deleted_at IS NULL")
	if id, err := uuid.Parse(ref); err == nil {
		query = query.Where("id = ?", id)
	} else {
		query = query.Where("slug = ?", ref)
	}
	if err := query.Limit(1).Scan(&rows).Error; err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

// Build tính số liệu cho `courses` (đã qua bộ lọc quyền). viewer là người xem; admin được xem doanh thu mọi khoá.
func (r *TeacherCourseStatsReader) Build(ctx context.Context, viewer uuid.UUID, admin bool, courses []courseStatsRow, period string, since *time.Time) (*CourseStatsResult, error) {
	now := r.now().In(vnZone)
	out := &CourseStatsResult{Period: period, PeriodLabel: courseStatsPeriodLabel(period), GeneratedOn: now.Format("2006-01-02"), Courses: []CourseStat{}}
	if since != nil {
		out.Since = since.In(vnZone).Format("2006-01-02")
	}
	if len(courses) == 0 {
		return out, nil
	}
	ids := make([]uuid.UUID, len(courses))
	for i, c := range courses {
		ids[i] = c.ID
	}
	counts, err := r.enrollmentCounts(ctx, ids, since)
	if err != nil {
		return nil, err
	}
	earnings, err := r.earningsFor(ctx, viewer, admin, courses, since)
	if err != nil {
		return nil, err
	}
	for _, c := range courses {
		stat := CourseStat{CourseID: c.ID.String(), Title: c.Title, Status: c.Status, Role: "assigned"}
		if c.InstructorID == viewer {
			stat.Role = "owner"
		}
		if n, ok := counts[c.ID]; ok {
			stat.EnrolledStudents, stat.NewEnrollments, stat.CompletedStudents = n.enrolled, n.newInPeriod, n.completed
		}
		if stat.EnrolledStudents > 0 {
			pct := aiRound1(float64(stat.CompletedStudents) / float64(stat.EnrolledStudents) * 100)
			stat.CompletionRatePct = &pct
		}
		stat.Earnings = earnings[c.ID]
		out.Courses = append(out.Courses, stat)
	}
	out.EarningsNote = "Doanh thu là phần giảng viên nhận sau phí nền tảng (đơn đã thanh toán, trừ đơn hoàn tiền), khớp trang Ví; chỉ có ở khoá do chính giảng viên sở hữu."
	return out, nil
}

type courseEnrollmentCounts struct{ enrolled, newInPeriod, completed int64 }

// enrollmentCounts: ghi danh còn hiệu lực = chưa bị huỷ (soft-delete), cùng luật viewerEnrollment.
func (r *TeacherCourseStatsReader) enrollmentCounts(ctx context.Context, ids []uuid.UUID, since *time.Time) (map[uuid.UUID]courseEnrollmentCounts, error) {
	var rows []struct {
		CourseID    uuid.UUID
		Enrolled    int64
		NewInPeriod int64
		Completed   int64
	}
	sinceArg := time.Time{} // since == nil (toàn thời gian): mọi ghi danh đều tính là mới
	if since != nil {
		sinceArg = *since
	}
	err := r.db.WithContext(ctx).Raw(`
SELECT course_id, COUNT(*) AS enrolled, COUNT(*) FILTER (WHERE enrolled_at >= ?) AS new_in_period,
       COUNT(*) FILTER (WHERE completed_at IS NOT NULL) AS completed
  FROM enrollments WHERE deleted_at IS NULL AND course_id IN ? GROUP BY course_id`, sinceArg, ids).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]courseEnrollmentCounts, len(rows))
	for _, row := range rows {
		out[row.CourseID] = courseEnrollmentCounts{enrolled: row.Enrolled, newInPeriod: row.NewInPeriod, completed: row.Completed}
	}
	return out, nil
}

// earningsFor: doanh thu theo khoá. Chủ khoá xem khoá của mình; admin xem doanh thu của chủ từng khoá. Khoá chỉ
// được phân công dạy không có doanh thu (nil).
func (r *TeacherCourseStatsReader) earningsFor(ctx context.Context, viewer uuid.UUID, admin bool, courses []courseStatsRow, since *time.Time) (map[uuid.UUID]*CourseStatsEarnings, error) {
	byOwner := map[uuid.UUID][]uuid.UUID{}
	for _, c := range courses {
		if admin || c.InstructorID == viewer {
			byOwner[c.InstructorID] = append(byOwner[c.InstructorID], c.ID)
		}
	}
	out := map[uuid.UUID]*CourseStatsEarnings{}
	for owner, ids := range byOwner {
		total, err := r.wallet.GetTeacherEarningsByCourse(owner, ids, nil)
		if err != nil {
			return nil, err
		}
		window := total
		if since != nil {
			if window, err = r.wallet.GetTeacherEarningsByCourse(owner, ids, since); err != nil {
				return nil, err
			}
		}
		for _, id := range ids {
			t, w := total[id], window[id]
			totalVND, _ := t.Earnings.Float64()
			windowVND, _ := w.Earnings.Float64()
			out[id] = &CourseStatsEarnings{Total: totalVND, InPeriod: windowVND, PaidOrders: t.OrderCount, PaidInPeriod: w.OrderCount,
				Currency: "VND", AfterPlatform: true}
		}
	}
	return out, nil
}

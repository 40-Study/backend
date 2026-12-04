package model

import (
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
)

type Category struct {
	BaseModel
	ParentID     *uuid.UUID `gorm:"type:uuid;index" json:"parent_id,omitempty"`
	Name         string     `gorm:"type:varchar(100);not null" json:"name"`
	Slug         string     `gorm:"type:varchar(100);uniqueIndex;not null" json:"slug"`
	Description  *string    `gorm:"type:text" json:"description,omitempty"`
	IconURL      *string    `gorm:"type:varchar(500);column:icon_url" json:"icon_url,omitempty"`
	DisplayOrder int        `gorm:"default:0" json:"display_order"`
	IsActive     bool       `gorm:"default:true" json:"is_active"`

	// Relationships
	Parent   *Category  `gorm:"foreignKey:ParentID" json:"-"`
	Children []Category `gorm:"foreignKey:ParentID" json:"-"`
	Courses  []Course   `gorm:"foreignKey:CategoryID" json:"-"`
}

func (Category) TableName() string {
	return "categories"
}

type Tag struct {
	ID        uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	CreatedAt time.Time `json:"created_at"`
	Name      string    `gorm:"type:varchar(50);uniqueIndex;not null" json:"name"`
	Slug      string    `gorm:"type:varchar(50);uniqueIndex;not null" json:"slug"`

	// Relationships
	Courses []Course `gorm:"many2many:course_tags" json:"-"`
}

func (Tag) TableName() string {
	return "tags"
}

type Course struct {
	BaseModel
	InstructorID     uuid.UUID  `gorm:"type:uuid;not null;index" json:"instructor_id"`
	CategoryID       *uuid.UUID `gorm:"type:uuid;index" json:"category_id,omitempty"`
	Title            string     `gorm:"type:varchar(255);not null" json:"title"`
	Slug             string     `gorm:"type:varchar(255);uniqueIndex:idx_courses_slug;not null" json:"slug"`
	ShortDescription *string    `gorm:"type:varchar(500)" json:"short_description,omitempty"`
	Description      *string    `gorm:"type:text" json:"description,omitempty"`
	ThumbnailURL     *string    `gorm:"type:varchar(500);column:thumbnail_url" json:"thumbnail_url,omitempty"`
	PreviewVideoURL  *string    `gorm:"type:varchar(500);column:preview_video_url" json:"preview_video_url,omitempty"`
	Level            string     `gorm:"type:varchar(20);default:'beginner';check:level IN ('beginner', 'intermediate', 'advanced', 'all_levels')" json:"level"`
	Language         string     `gorm:"type:varchar(10);default:'vi'" json:"language"`
	// DeliveryMode: self_paced (mặc định, học video ngay) | cohort (học theo lớp, chỉ bán khi có lớp mở còn chỗ). Xem course_delivery_mode.go.
	DeliveryMode      string           `gorm:"type:varchar(20);not null;default:'self_paced';check:delivery_mode IN ('self_paced', 'cohort')" json:"delivery_mode"`
	Price             decimal.Decimal  `gorm:"type:decimal(12,2);default:0;index" json:"price"`
	DiscountPrice     *decimal.Decimal `gorm:"type:decimal(12,2)" json:"discount_price,omitempty"`
	DiscountExpiresAt *time.Time       `json:"discount_expires_at,omitempty"`
	TotalDurationMins int              `gorm:"default:0;column:total_duration_minutes" json:"total_duration_minutes"`
	TotalLessons      int              `gorm:"default:0" json:"total_lessons"`
	TotalStudents     int              `gorm:"default:0" json:"total_students"`
	AverageRating     decimal.Decimal  `gorm:"type:decimal(3,2);default:0;index;check:chk_course_avg_rating_range,average_rating >= 0 AND average_rating <= 5" json:"average_rating"`
	TotalReviews      int              `gorm:"default:0" json:"total_reviews"`
	Requirements      pq.StringArray   `gorm:"type:text[]" json:"requirements"`
	Objectives        pq.StringArray   `gorm:"type:text[]" json:"objectives"`
	TargetAudience    pq.StringArray   `gorm:"type:text[]" json:"target_audience"`
	Status            string           `gorm:"type:varchar(20);default:'draft';check:status IN ('draft', 'pending_review', 'published', 'rejected', 'archived');index" json:"status"`
	PublishedAt       *time.Time       `json:"published_at,omitempty"`
	IsFeatured        bool             `gorm:"default:false" json:"is_featured"`
	IsFree            bool             `gorm:"default:false" json:"is_free"`

	// Phase 3 duyệt khoá học: dấu vết duyệt/từ chối. SubmittedAt = lần gần nhất giáo viên nộp
	// duyệt (hàng chờ admin sắp theo cột này). RejectionReason chỉ có giá trị khi status=rejected
	// (được xoá khi duyệt).
	SubmittedAt     *time.Time `gorm:"column:submitted_at" json:"submitted_at,omitempty"`
	RejectionReason *string    `gorm:"type:text;column:rejection_reason" json:"rejection_reason,omitempty"`
	ReviewedBy      *uuid.UUID `gorm:"type:uuid;column:reviewed_by" json:"reviewed_by,omitempty"`
	ReviewedAt      *time.Time `gorm:"column:reviewed_at" json:"reviewed_at,omitempty"`

	// ——— Phase 1 §2: hai cong tac cua khoa hoc ———
	//
	// Sequential: bat che do hoc tuan tu — bai N chi mo khi bai N-1 (theo thu tu hien thi,
	// BO QUA bai preview/mien phi) da completed. Mac dinh false de MOI khoa hoc dang co giu
	// nguyen hanh vi cu (mo het bai) — dung y "Existing courses default to non-sequential".
	Sequential bool `gorm:"default:false" json:"sequential"`
	// MinVideoPct: nguong watched_pct de backend tu chot status = completed (Phase 1 §1).
	// Mac dinh 90, mien 1..100. Rang buoc mien nam o DTO (validate min=1,max=100) chu khong
	// dat CHECK o tang DB: mot CHECK se chan ca nhung dong cu dang co gia tri 0 do cot vua
	// duoc them bang AutoMigrate.
	MinVideoPct int `gorm:"default:90;column:min_video_pct" json:"min_video_pct"`

	// OrganizationID: tổ chức sở hữu khoá. NULL = khoá cá nhân của giảng viên, giữ nguyên hành vi cũ. Chỉ được gắn
	// lúc TẠO khoá (CourseService.CreateCourse kiểm quyền trong đúng tổ chức); người tạo vẫn là InstructorID (tác giả).
	// Không bao giờ nhận từ client khi sửa khoá.
	OrganizationID *uuid.UUID `gorm:"type:uuid;index;column:organization_id" json:"organization_id,omitempty"`

	// Duyệt nội bộ của khoá tổ chức: khoá có organization_id phải được tổ chức duyệt (org_approved_at) trước khi lên hàng chờ
	// admin hệ thống. Đặt lại (NULL) mỗi lần nộp / rút / bị từ chối, nên mỗi lần nộp lại đều qua tổ chức trước. Khoá cá nhân
	// luôn NULL và không dùng cột này.
	OrgApprovedAt *time.Time `gorm:"column:org_approved_at" json:"org_approved_at,omitempty"`
	OrgApprovedBy *uuid.UUID `gorm:"type:uuid;column:org_approved_by" json:"org_approved_by,omitempty"`

	// Relationships
	Organization *Organization `gorm:"foreignKey:OrganizationID;constraint:OnDelete:SET NULL" json:"-"`
	Instructor  User         `gorm:"foreignKey:InstructorID" json:"-"`
	Category    *Category    `gorm:"foreignKey:CategoryID" json:"-"`
	Tags        []Tag        `gorm:"many2many:course_tags" json:"-"`
	Sections    []Section    `gorm:"foreignKey:CourseID;constraint:OnDelete:CASCADE" json:"-"`
	Enrollments []Enrollment `gorm:"foreignKey:CourseID;constraint:OnDelete:CASCADE" json:"-"`
	Quizzes     []Quiz       `gorm:"foreignKey:CourseID" json:"-"`
}

func (Course) TableName() string {
	return "courses"
}

type Section struct {
	BaseModel
	CourseID     uuid.UUID `gorm:"type:uuid;not null;index" json:"course_id"`
	Title        string    `gorm:"type:varchar(255);not null" json:"title"`
	Description  *string   `gorm:"type:text" json:"description,omitempty"`
	DisplayOrder int       `gorm:"not null" json:"display_order"`

	Course  Course   `gorm:"foreignKey:CourseID;constraint:OnDelete:CASCADE" json:"-"`
	Lessons []Lesson `gorm:"foreignKey:SectionID;constraint:OnDelete:CASCADE" json:"-"`
}

func (Section) TableName() string {
	return "sections"
}

type Lesson struct {
	ID           uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	SectionID    uuid.UUID `gorm:"type:uuid;not null;index" json:"section_id"`
	Title        string    `gorm:"type:varchar(255);not null" json:"title"`
	Description  *string   `gorm:"type:text" json:"description,omitempty"`
	DisplayOrder int       `gorm:"not null;index" json:"display_order"`
	DurationMins int       `gorm:"default:0;column:duration_minutes" json:"duration_minutes"`
	IsPreview    bool      `gorm:"default:false" json:"is_preview"`
	IsMandatory  bool      `gorm:"default:true" json:"is_mandatory"`

	CreatedAt time.Time
	UpdatedAt time.Time

	Section  Section         `gorm:"foreignKey:SectionID;constraint:OnDelete:CASCADE" json:"-"`
	Contents []LessonContent `gorm:"foreignKey:LessonID;constraint:OnDelete:CASCADE" json:"contents,omitempty"`

	Attachments []LessonAttachment `gorm:"foreignKey:LessonID;constraint:OnDelete:CASCADE" json:"-"`

	Quiz           *Quiz            `gorm:"foreignKey:LessonID" json:"-"`
	LessonProgress []LessonProgress `gorm:"foreignKey:LessonID;constraint:OnDelete:CASCADE" json:"-"`
}

func (Lesson) TableName() string {
	return "lessons"
}

// Loại nội dung bài học. SSOT cho CHECK chk_lesson_contents_type: tag `check:` của LessonContent.Type phải khớp
// LessonContentTypes (TestLessonContentTypeTagMatchesSSOT) — tag cho DB mới (AutoMigrate), slice cho DB cũ
// (RunPostMigrations đồng bộ constraint theo slice bằng buildCheckConstraintSQL, NOT VALID rồi VALIDATE).
const (
	LessonContentTypeVideo      = "video"
	LessonContentTypeLivestream = "livestream"
	LessonContentTypeExercise   = "exercise"
	LessonContentTypeArticle    = "article"
	LessonContentTypeQuiz       = "quiz"
)

var LessonContentTypes = []string{
	LessonContentTypeVideo,
	LessonContentTypeLivestream,
	LessonContentTypeExercise,
	LessonContentTypeArticle,
	LessonContentTypeQuiz,
}

type LessonContent struct {
	ID       uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	LessonID uuid.UUID `gorm:"type:uuid;not null;index" json:"lesson_id"`

	Type string `gorm:"type:varchar(20);not null;check:type IN ('video','livestream','exercise','article','quiz')" json:"type"`

	Title *string `gorm:"type:varchar(255)" json:"title,omitempty"`

	// Video fields
	VideoURL *string `gorm:"type:varchar(500)" json:"video_url,omitempty"`
	Duration int     `gorm:"default:0" json:"duration"`
	// SubtitleURL (Phase 1 §4): URL file phụ đề .vtt, upload qua luồng presigned có sẵn (bucket
	// study-media). nil = chưa có phụ đề — web tự ẩn panel transcript, không phải lỗi.
	SubtitleURL *string `gorm:"type:varchar(500);column:subtitle_url" json:"subtitle_url,omitempty"`

	// Exercise fields (bài tập khóa học)
	ExerciseID *uuid.UUID `gorm:"type:uuid" json:"exercise_id,omitempty"`

	// Article fields (type='article'): HTML Tiptap, chỉ render qua web/src/lib/sanitize-html.ts. Thời gian
	// đọc KHÔNG lưu — tính lúc trả response (toContentResponseDTO).
	ArticleBody *string `gorm:"type:text;column:article_body" json:"article_body,omitempty"`

	// Quiz fields (type='quiz'): quiz được hiện như một nội dung của bài. Mỗi quiz tối đa MỘT dòng nội dung
	// (unique một phần, tag tạo qua AutoMigrate) nên DB cũng chặn liên kết đôi khi hai request chạy song song.
	// FK ON DELETE SET NULL cho xoá cứng; xoá mềm quiz dọn dòng này trong QuizRepository.DeleteQuiz.
	QuizID *uuid.UUID `gorm:"type:uuid;column:quiz_id;uniqueIndex:uq_lesson_contents_quiz_id,where:quiz_id IS NOT NULL" json:"quiz_id,omitempty"`

	// Bắt buộc hoàn thành mới được học tiếp
	IsMandatory bool `gorm:"default:true" json:"is_mandatory"`

	// LivestreamSessionID (N10, review vòng 2, từ review web): liên kết tới phiên livestream
	// được tự động tạo khi content này (type="livestream") được gán lịch cho một lớp — xem
	// ClassLessonContentService.createLivestreamSession. Trước đây phiên được tạo xong rồi bỏ
	// qua (`_, _ = s.livestreamSvc.Create(...)`), không có cách nào từ content lấy lại được id
	// phiên; web mở phòng theo id lesson_content (`/rooms/<lesson_content_id>`) nên join luôn
	// hỏng vì đó không phải RoomName/session id thật. Cột này ghi đúng MỘT lần khi phiên được
	// tạo thành công; không cập nhật lại khi phiên đổi trạng thái (Status/StartedAt/EndedAt nằm
	// trên chính LivestreamSession, không cần đồng bộ ngược).
	LivestreamSessionID *uuid.UUID `gorm:"type:uuid" json:"livestream_session_id"`

	DisplayOrder int `gorm:"default:0;index" json:"display_order"`

	CreatedAt time.Time
	UpdatedAt time.Time

	Lesson   Lesson          `gorm:"foreignKey:LessonID;constraint:OnDelete:CASCADE" json:"-"`
	Exercise *CourseExercise `gorm:"foreignKey:ExerciseID" json:"exercise,omitempty"`
	Quiz     *Quiz           `gorm:"foreignKey:QuizID;constraint:OnDelete:SET NULL" json:"-"`
}

func (LessonContent) TableName() string {
	return "lesson_contents"
}

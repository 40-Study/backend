package model

import (
	"time"

	"github.com/google/uuid"
)

type Class struct {
	BaseModel
	Name        string     `gorm:"type:varchar(255);not null" json:"name"`
	Description *string    `gorm:"type:text" json:"description,omitempty"`
	CourseID    *uuid.UUID `gorm:"type:uuid;index;column:course_id" json:"course_id,omitempty"`
	Status      string     `gorm:"type:varchar(20);default:'draft';not null" json:"status"` // draft, active, archived
	MaxStudents *int       `gorm:"column:max_students" json:"max_students,omitempty"`
	StartDate   *time.Time `gorm:"type:date;column:start_date" json:"start_date,omitempty"`
	EndDate     *time.Time `gorm:"type:date;column:end_date" json:"end_date,omitempty"`
	// CreatedBy (S4): người tạo lớp — một trong hai "chủ lớp" (cùng giảng viên chủ khoá) được gán/gỡ
	// giảng viên. Lớp tạo trước S4 là NULL: chỉ chủ khoá và admin gán/gỡ được, không suy ngược ra người tạo.
	CreatedBy *uuid.UUID `gorm:"type:uuid;index;column:created_by" json:"-"`
	// OrganizationID: tổ chức mà lớp thuộc về. NULL = lớp cá nhân của giảng viên. Chỉ được gắn lúc TẠO lớp,
	// bởi thành viên active của tổ chức đó (ClassService.CreateClass); KHÔNG backfill theo suy luận thành viên.
	// Chủ/quản trị tổ chức chỉ chấm điểm được lớp có organization_id bằng tổ chức của mình (ensureClassGrade).
	OrganizationID *uuid.UUID `gorm:"type:uuid;index;column:organization_id" json:"organization_id,omitempty"`
	// RoomID: phòng học mặc định của lớp (chỉ lớp thuộc tổ chức, phòng cùng tổ chức). NULL = chưa xếp phòng. Buổi học không
	// có phòng riêng (class_sessions.room_id NULL) dùng phòng này. Xoá cứng phòng thì về NULL.
	RoomID *uuid.UUID `gorm:"type:uuid;index;column:room_id" json:"room_id,omitempty"`

	// Relationships
	Course *Course `gorm:"foreignKey:CourseID" json:"-"`
	// Xoá CỨNG tổ chức thì lớp trở về lớp cá nhân (SET NULL), không xoá lớp. Xoá MỀM (đường mặc định của
	// DeleteOrganization) KHÔNG chạy FK nên organization_id vẫn giữ id: mọi chỗ kiểm quyền theo tổ chức phải tự
	// loại tổ chức đã xoá (ClassRepository.ActiveOrgMemberExists, orgManagesClass).
	Organization *Organization  `gorm:"foreignKey:OrganizationID;constraint:OnDelete:SET NULL" json:"-"`
	Room         *OrgRoom       `gorm:"foreignKey:RoomID;constraint:OnDelete:SET NULL" json:"-"`
	Teachers     []TeacherClass `gorm:"foreignKey:ClassID;constraint:OnDelete:CASCADE" json:"-"`
	Students     []StudentClass `gorm:"foreignKey:ClassID;constraint:OnDelete:CASCADE" json:"-"`
}

func (Class) TableName() string {
	return "classes"
}

type TeacherClass struct {
	ID         uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	TeacherID  uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:idx_teacher_class,priority:1;column:teacher_id"`
	ClassID    uuid.UUID `gorm:"type:uuid;not null;index;uniqueIndex:idx_teacher_class,priority:2;column:class_id"`
	Role       string    `gorm:"type:varchar(20);default:'primary';not null" json:"role"` // primary, assistant
	AssignedAt time.Time `gorm:"autoCreateTime;column:assigned_at" json:"assigned_at"`
	CreatedAt  time.Time `gorm:"autoCreateTime" json:"created_at"`

	// Relationships
	Teacher User  `gorm:"foreignKey:TeacherID;constraint:OnDelete:CASCADE" json:"-"`
	Class   Class `gorm:"foreignKey:ClassID;constraint:OnDelete:CASCADE" json:"-"`
}

func (TeacherClass) TableName() string {
	return "teacher_classes"
}

type StudentClass struct {
	ID         uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	StudentID  uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:idx_student_class_unique,priority:1;column:student_id"`
	ClassID    uuid.UUID `gorm:"type:uuid;not null;index;uniqueIndex:idx_student_class_unique,priority:2;column:class_id"`
	EnrolledAt time.Time `gorm:"autoCreateTime;column:enrolled_at" json:"enrolled_at"`
	Status     string    `gorm:"type:varchar(20);default:'active';not null" json:"status"` // active, dropped, completed
	CreatedAt  time.Time `gorm:"autoCreateTime" json:"created_at"`

	// Relationships
	Student User  `gorm:"foreignKey:StudentID;constraint:OnDelete:CASCADE" json:"-"`
	Class   Class `gorm:"foreignKey:ClassID;constraint:OnDelete:CASCADE" json:"-"`
}

func (StudentClass) TableName() string {
	return "student_classes"
}

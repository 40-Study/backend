package repository

import (
	"context"
	"sort"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
	"study.com/v1/internal/utils"
)

// TeacherReachRepository là SSOT cho câu hỏi "giảng viên này nhắn được ai?" (plan 261130-teacher-new-conversation).
// Guard tạo cuộc trò chuyện (ConversationService.canCreateDirectConversation) và danh bạ giảng viên
// (GET /teachers/me/contacts) cùng đọc mảnh SQL teacherTaughtStudentsCTE, nên danh bạ hiện ai thì guard cho nhắn
// người đó và ngược lại; không còn ba định nghĩa "học viên của giảng viên" lệch nhau.
type TeacherReachRepository struct {
	db *gorm.DB
}

func NewTeacherReachRepository(db *gorm.DB) *TeacherReachRepository {
	return &TeacherReachRepository{db: db}
}

// teacherTaughtStudentsCTE: mỗi dòng (student_id, course_id, class_id, completed) là một "ngữ cảnh" mà @teacher đang dạy
// học viên đó. Hai nguồn:
//   - ghi danh (chưa xoá mềm) một khoá có instructor_id = @teacher (đã học xong vẫn tính: guard cũ không lọc theo trạng thái);
//   - thành viên ĐANG HỌC (StudentClassActiveCondition) của lớp chưa xoá mềm, chưa lưu trữ, mà @teacher tạo, là chủ khoá
//     của lớp, hoặc được gán dạy (teacher_classes), VÀ lớp đó gắn với một khoá còn sống (course_id, chưa xoá mềm) hoặc một
//     tổ chức còn sống (organization_id, chưa xoá mềm). Lớp cá nhân không khoá không tổ chức KHÔNG cấp quyền nhắn:
//     giáo viên tự thêm học viên bất kỳ vào lớp đó mà học viên không đồng ý (review PR #171, B1).
//
// Hằng số, không nhận dữ liệu người dùng; mọi tham số đi qua @teacher.
var teacherTaughtStudentsCTE = `
	WITH taught AS (
		SELECT e.user_id AS student_id, e.course_id AS course_id, NULL::uuid AS class_id,
			(e.completed_at IS NOT NULL) AS completed
		FROM enrollments e
		JOIN courses co ON co.id = e.course_id
		WHERE co.instructor_id = @teacher AND e.deleted_at IS NULL AND co.deleted_at IS NULL
		UNION ALL
		SELECT sc.student_id, co.id, cl.id, false
		FROM (SELECT * FROM student_classes WHERE ` + StudentClassActiveCondition + `) sc
		JOIN classes cl ON cl.id = sc.class_id AND cl.deleted_at IS NULL AND cl.status <> 'archived'
		LEFT JOIN courses co ON co.id = cl.course_id AND co.deleted_at IS NULL
		LEFT JOIN organizations org ON org.id = cl.organization_id AND org.deleted_at IS NULL
		WHERE (co.id IS NOT NULL OR org.id IS NOT NULL)
			AND (cl.created_by = @teacher
				OR co.instructor_id = @teacher
				OR EXISTS (SELECT 1 FROM teacher_classes tc WHERE tc.class_id = cl.id AND tc.teacher_id = @teacher))
	)`

// IsStudentOfTeacher: studentID có một ngữ cảnh học với teacherID không (khoá hoặc lớp). Chính giáo viên không tính.
func (r *TeacherReachRepository) IsStudentOfTeacher(ctx context.Context, teacherID, studentID uuid.UUID) (bool, error) {
	if teacherID == studentID {
		return false, nil
	}
	var ok bool
	err := r.db.WithContext(ctx).Raw(teacherTaughtStudentsCTE+`
		SELECT EXISTS (SELECT 1 FROM taught WHERE student_id = @student)`,
		map[string]any{"teacher": teacherID, "student": studentID}).Scan(&ok).Error
	return ok, err
}

// IsParentOfTaughtStudent: parentID có MỘT liên kết con ĐÃ XÁC NHẬN (active) còn cho phép liên hệ giảng viên
// (can_contact_teachers) mà con đó thuộc ngữ cảnh học của teacherID.
func (r *TeacherReachRepository) IsParentOfTaughtStudent(ctx context.Context, teacherID, parentID uuid.UUID) (bool, error) {
	if teacherID == parentID {
		return false, nil
	}
	var ok bool
	err := r.db.WithContext(ctx).Raw(teacherTaughtStudentsCTE+`
		SELECT EXISTS (
			SELECT 1 FROM parent_student_relations psr
			WHERE psr.parent_user_id = @parent AND psr.status = @active AND psr.can_contact_teachers = TRUE
			  AND EXISTS (SELECT 1 FROM taught t WHERE t.student_id = psr.student_user_id))`,
		map[string]any{"teacher": teacherID, "parent": parentID, "active": model.ParentStudentStatusActive}).Scan(&ok).Error
	return ok, err
}

// TeacherContactKind: loại người trong danh bạ.
const (
	TeacherContactStudent = "student"
	TeacherContactParent  = "parent"
)

// TeacherContactFilter: bộ lọc danh bạ. Kind rỗng hoặc "all" = cả hai loại. Limit do tầng service cắt sau khi sắp xếp.
type TeacherContactFilter struct {
	Query    string
	Kind     string
	ClassID  *uuid.UUID
	CourseID *uuid.UUID
}

// TeacherContactContext: một khoá/lớp mà giảng viên dạy học viên.
type TeacherContactContext struct {
	CourseID   *uuid.UUID
	CourseName *string
	ClassID    *uuid.UUID
	ClassName  *string
	Completed  bool
}

// TeacherContactChild: con của một phụ huynh trong danh bạ.
type TeacherContactChild struct {
	UserID uuid.UUID
	Name   string
}

// TeacherContactRow: MỘT người một dòng. Học viên có Contexts; phụ huynh có Children. Người vừa là học viên của giảng viên
// vừa là phụ huynh của học viên khác gộp về một dòng (Kind = student) mang cả hai danh sách.
type TeacherContactRow struct {
	UserID   uuid.UUID
	Kind     string
	Name     string
	UserName string
	Avatar   *string
	// IsBlocked: có dòng user_blocks ở MỘT trong hai chiều giữa giáo viên và người này (vẫn nằm trong danh bạ).
	IsBlocked bool
	Contexts  []TeacherContactContext
	Children  []TeacherContactChild
}

// TeacherContactOption: một mục bộ lọc (khoá hoặc lớp) để web dựng dropdown mà không gọi thêm API.
type TeacherContactOption struct {
	ID       uuid.UUID
	Name     string
	CourseID *uuid.UUID
}

// TeacherContacts: kết quả ListContacts. Courses/Classes lấy từ TOÀN BỘ ngữ cảnh của giảng viên (không bị q/kind thu hẹp).
type TeacherContacts struct {
	Rows    []TeacherContactRow
	Courses []TeacherContactOption
	Classes []TeacherContactOption
}

type contactStudentRecord struct {
	StudentID  uuid.UUID  `gorm:"column:student_id"`
	FullName   *string    `gorm:"column:full_name"`
	UserName   string     `gorm:"column:user_name"`
	AvatarURL  *string    `gorm:"column:avatar_url"`
	CourseID   *uuid.UUID `gorm:"column:course_id"`
	CourseName *string    `gorm:"column:course_name"`
	ClassID    *uuid.UUID `gorm:"column:class_id"`
	ClassName  *string    `gorm:"column:class_name"`
	Completed  bool       `gorm:"column:completed"`
}

type contactParentRecord struct {
	ParentID      uuid.UUID `gorm:"column:parent_id"`
	FullName      *string   `gorm:"column:full_name"`
	UserName      string    `gorm:"column:user_name"`
	AvatarURL     *string   `gorm:"column:avatar_url"`
	ChildID       uuid.UUID `gorm:"column:child_id"`
	ChildName     *string   `gorm:"column:child_name"`
	ChildUserName string    `gorm:"column:child_user_name"`
}

func displayName(full *string, userName string) string {
	if full != nil && strings.TrimSpace(*full) != "" {
		return *full
	}
	return userName
}

// scopeStudentIDs: câu con "học viên khớp bộ lọc khoá/lớp" dùng chung cho cả hai truy vấn. Chỉ dùng tham số có tên
// (@course, @class) đặt vào params: gorm không trộn được `?` với tham số có tên trong cùng một câu Raw.
func scopeStudentIDs(f TeacherContactFilter, params map[string]any) string {
	sql := "SELECT student_id FROM taught WHERE TRUE"
	if f.CourseID != nil {
		sql += " AND course_id = @course"
		params["course"] = *f.CourseID
	}
	if f.ClassID != nil {
		sql += " AND class_id = @class"
		params["class"] = *f.ClassID
	}
	return sql
}

// ListContacts trả danh bạ của teacherID. Không trả số điện thoại hay email (danh bạ nhắn tin không cần).
// Tài khoản đã xoá mềm và chính giáo viên bị loại. Thứ tự dòng do tầng service quyết định (cần trạng thái online).
func (r *TeacherReachRepository) ListContacts(ctx context.Context, teacherID uuid.UUID, f TeacherContactFilter) (*TeacherContacts, error) {
	byUser := map[uuid.UUID]*TeacherContactRow{}
	wantStudents := f.Kind != TeacherContactParent
	wantParents := f.Kind != TeacherContactStudent

	if wantStudents {
		if err := r.collectStudents(ctx, teacherID, f, byUser); err != nil {
			return nil, err
		}
	}
	if wantParents {
		if err := r.collectParents(ctx, teacherID, f, byUser); err != nil {
			return nil, err
		}
	}

	blocked, err := r.blockedWith(ctx, teacherID)
	if err != nil {
		return nil, err
	}
	out := &TeacherContacts{Rows: make([]TeacherContactRow, 0, len(byUser))}
	for _, row := range byUser {
		row.IsBlocked = blocked[row.UserID]
		sortContactRow(row)
		out.Rows = append(out.Rows, *row)
	}
	if out.Courses, out.Classes, err = r.filterOptions(ctx, teacherID); err != nil {
		return nil, err
	}
	return out, nil
}

// blockedWith: tập user có dòng user_blocks với teacherID ở một trong hai chiều.
func (r *TeacherReachRepository) blockedWith(ctx context.Context, teacherID uuid.UUID) (map[uuid.UUID]bool, error) {
	var ids []uuid.UUID
	err := r.db.WithContext(ctx).Raw(`
		SELECT CASE WHEN blocker_id = @teacher THEN blocked_id ELSE blocker_id END
		FROM user_blocks WHERE blocker_id = @teacher OR blocked_id = @teacher`,
		map[string]any{"teacher": teacherID}).Scan(&ids).Error
	if err != nil {
		return nil, err
	}
	set := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set, nil
}

func (r *TeacherReachRepository) collectStudents(ctx context.Context, teacherID uuid.UUID, f TeacherContactFilter, byUser map[uuid.UUID]*TeacherContactRow) error {
	params := map[string]any{"teacher": teacherID}
	scopeSQL := scopeStudentIDs(f, params)
	q := teacherTaughtStudentsCTE + `
		SELECT t.student_id, u.full_name, u.user_name, u.avatar_url,
			t.course_id, co.title AS course_name, t.class_id, cl.name AS class_name, t.completed
		FROM taught t
		JOIN users u ON u.id = t.student_id AND u.deleted_at IS NULL
		LEFT JOIN courses co ON co.id = t.course_id AND co.deleted_at IS NULL
		LEFT JOIN classes cl ON cl.id = t.class_id
		WHERE t.student_id <> @teacher AND t.student_id IN (` + scopeSQL + `)`
	var recs []contactStudentRecord
	// Từ khoá tìm trên bảng users: lọc bằng subquery để không đụng tới alias của câu chính.
	db := r.db.WithContext(ctx)
	if f.Query != "" {
		sub := utils.ApplyAccentInsensitiveKeywordSearch(db.Table("users AS qu").Select("qu.id"), f.Query,
			"qu.full_name", "qu.user_name")
		q += " AND t.student_id IN (@kw)"
		params["kw"] = sub
	}
	q += " ORDER BY t.student_id, (t.class_id IS NOT NULL)"
	if err := db.Raw(q, params).Scan(&recs).Error; err != nil {
		return err
	}
	for _, rec := range recs {
		row := byUser[rec.StudentID]
		if row == nil {
			row = &TeacherContactRow{UserID: rec.StudentID, Kind: TeacherContactStudent,
				Name: displayName(rec.FullName, rec.UserName), UserName: rec.UserName, Avatar: rec.AvatarURL}
			byUser[rec.StudentID] = row
		}
		row.Contexts = mergeContext(row.Contexts, TeacherContactContext{
			CourseID: rec.CourseID, CourseName: rec.CourseName, ClassID: rec.ClassID, ClassName: rec.ClassName, Completed: rec.Completed})
	}
	return nil
}

// mergeContext: dòng lớp thuộc một khoá mà học viên cũng ghi danh thì gộp vào dòng khoá đó (một ngữ cảnh "Khoá · Lớp"),
// thay vì hiện hai dòng cho cùng một chỗ học. Truy vấn xếp dòng khoá trước dòng lớp nên phép gộp không phụ thuộc thứ tự.
func mergeContext(list []TeacherContactContext, c TeacherContactContext) []TeacherContactContext {
	if c.ClassID != nil && c.CourseID != nil {
		for i := range list {
			if list[i].ClassID == nil && list[i].CourseID != nil && *list[i].CourseID == *c.CourseID {
				list[i].ClassID, list[i].ClassName = c.ClassID, c.ClassName
				return list
			}
		}
	}
	return append(list, c)
}

func (r *TeacherReachRepository) collectParents(ctx context.Context, teacherID uuid.UUID, f TeacherContactFilter, byUser map[uuid.UUID]*TeacherContactRow) error {
	params := map[string]any{"teacher": teacherID, "active": model.ParentStudentStatusActive}
	scopeSQL := scopeStudentIDs(f, params)
	q := teacherTaughtStudentsCTE + `
		SELECT p.id AS parent_id, p.full_name, p.user_name, p.avatar_url,
			c.id AS child_id, c.full_name AS child_name, c.user_name AS child_user_name
		FROM parent_student_relations psr
		JOIN users p ON p.id = psr.parent_user_id AND p.deleted_at IS NULL
		JOIN users c ON c.id = psr.student_user_id AND c.deleted_at IS NULL
		WHERE psr.status = @active AND psr.can_contact_teachers = TRUE AND psr.parent_user_id <> @teacher
			AND psr.student_user_id IN (` + scopeSQL + `)`
	db := r.db.WithContext(ctx)
	if f.Query != "" {
		// Khớp tên/tài khoản của phụ huynh HOẶC tên của con (tìm "An" ra phụ huynh của An). Không tìm theo email: tìm theo
		// tiền tố cho phép dựng lại email người chưa đồng ý chia sẻ (review PR #171, S1).
		pSub := utils.ApplyAccentInsensitiveKeywordSearch(db.Table("users AS qp").Select("qp.id"), f.Query,
			"qp.full_name", "qp.user_name")
		cSub := utils.ApplyAccentInsensitiveKeywordSearch(db.Table("users AS qc").Select("qc.id"), f.Query,
			"qc.full_name", "qc.user_name")
		q += " AND (psr.parent_user_id IN (@kwparent) OR psr.student_user_id IN (@kwchild))"
		params["kwparent"], params["kwchild"] = pSub, cSub
	}
	var recs []contactParentRecord
	if err := db.Raw(q, params).Scan(&recs).Error; err != nil {
		return err
	}
	for _, rec := range recs {
		row := byUser[rec.ParentID]
		if row == nil {
			row = &TeacherContactRow{UserID: rec.ParentID, Kind: TeacherContactParent,
				Name: displayName(rec.FullName, rec.UserName), UserName: rec.UserName, Avatar: rec.AvatarURL}
			byUser[rec.ParentID] = row
		}
		row.Children = append(row.Children, TeacherContactChild{UserID: rec.ChildID, Name: displayName(rec.ChildName, rec.ChildUserName)})
	}
	return nil
}

func (r *TeacherReachRepository) filterOptions(ctx context.Context, teacherID uuid.UUID) (courses, classes []TeacherContactOption, err error) {
	type optRec struct {
		CourseID    *uuid.UUID `gorm:"column:course_id"`
		CourseName  *string    `gorm:"column:course_name"`
		ClassID     *uuid.UUID `gorm:"column:class_id"`
		ClassName   *string    `gorm:"column:class_name"`
		ClassCourse *uuid.UUID `gorm:"column:class_course_id"`
	}
	var recs []optRec
	err = r.db.WithContext(ctx).Raw(teacherTaughtStudentsCTE+`
		SELECT DISTINCT t.course_id, co.title AS course_name, t.class_id, cl.name AS class_name, t.course_id AS class_course_id
		FROM taught t
		JOIN users u ON u.id = t.student_id AND u.deleted_at IS NULL
		LEFT JOIN courses co ON co.id = t.course_id AND co.deleted_at IS NULL
		LEFT JOIN classes cl ON cl.id = t.class_id
		WHERE t.student_id <> @teacher`, map[string]any{"teacher": teacherID}).Scan(&recs).Error
	if err != nil {
		return nil, nil, err
	}
	seenCourse, seenClass := map[uuid.UUID]bool{}, map[uuid.UUID]bool{}
	for _, rec := range recs {
		if rec.CourseID != nil && rec.CourseName != nil && !seenCourse[*rec.CourseID] {
			seenCourse[*rec.CourseID] = true
			courses = append(courses, TeacherContactOption{ID: *rec.CourseID, Name: *rec.CourseName})
		}
		if rec.ClassID != nil && rec.ClassName != nil && !seenClass[*rec.ClassID] {
			seenClass[*rec.ClassID] = true
			classes = append(classes, TeacherContactOption{ID: *rec.ClassID, Name: *rec.ClassName, CourseID: rec.ClassCourse})
		}
	}
	sortOptionsByName(courses)
	sortOptionsByName(classes)
	return courses, classes, nil
}

// sortOptionsByName sắp mục bộ lọc theo tên không dấu; gấp tên MỘT lần cho mỗi phần tử (không gấp trong hàm so sánh).
func sortOptionsByName(opts []TeacherContactOption) {
	keys := make([]string, len(opts))
	for i, o := range opts {
		keys[i] = utils.FoldVietnamese(o.Name)
	}
	sort.Sort(&byKey[TeacherContactOption]{items: opts, keys: keys})
}

// sortContactRow sắp ngữ cảnh/con theo tên để kết quả ổn định giữa các lần gọi. Tên gấp sẵn một lần mỗi phần tử.
func sortContactRow(row *TeacherContactRow) {
	ctxKeys := make([]string, len(row.Contexts))
	for i, c := range row.Contexts {
		ctxKeys[i] = utils.FoldVietnamese(ctxLabel(c))
	}
	sort.Stable(&byKey[TeacherContactContext]{items: row.Contexts, keys: ctxKeys,
		primary: func(a, b TeacherContactContext) (less, decided bool) {
			if a.Completed != b.Completed {
				return !a.Completed, true
			}
			return false, false
		}})
	childKeys := make([]string, len(row.Children))
	for i, c := range row.Children {
		childKeys[i] = utils.FoldVietnamese(c.Name)
	}
	sort.Stable(&byKey[TeacherContactChild]{items: row.Children, keys: childKeys})
}

// byKey sắp items song song với keys đã tính sẵn (Swap đổi cả hai). primary, nếu có, quyết định trước khi so keys.
type byKey[T any] struct {
	items   []T
	keys    []string
	primary func(a, b T) (less, decided bool)
}

func (b *byKey[T]) Len() int { return len(b.items) }
func (b *byKey[T]) Swap(i, j int) {
	b.items[i], b.items[j] = b.items[j], b.items[i]
	b.keys[i], b.keys[j] = b.keys[j], b.keys[i]
}
func (b *byKey[T]) Less(i, j int) bool {
	if b.primary != nil {
		if less, decided := b.primary(b.items[i], b.items[j]); decided {
			return less
		}
	}
	return b.keys[i] < b.keys[j]
}

func ctxLabel(c TeacherContactContext) string {
	var s string
	if c.CourseName != nil {
		s = *c.CourseName
	}
	if c.ClassName != nil {
		s += " " + *c.ClassName
	}
	return s
}

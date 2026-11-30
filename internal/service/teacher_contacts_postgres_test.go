package service

// Test Postgres THẬT cho danh bạ giáo viên + guard dùng chung TeacherReachRepository (plan 261130-teacher-new-conversation,
// phase 01). Bất biến quan trọng nhất: mọi người trong danh bạ đều qua được canCreateDirectConversation (trừ người đã chặn
// giáo viên), nên danh bạ và guard không thể lệch nhau.

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type reachFixture struct {
	t  *testing.T
	db *gorm.DB

	teacher, otherTeacher                         uuid.UUID
	classOnly, archived, enrolled, blocked, other uuid.UUID // học viên
	parentOK, parentNoContact                     uuid.UUID // phụ huynh
	stranger                                      uuid.UUID
	personal, personalParent                      uuid.UUID // học viên + phụ huynh chỉ gắn với lớp cá nhân (không khoá, không tổ chức)
	classID, archivedClassID, personalClassID     uuid.UUID
	courseID, orgID                               uuid.UUID
}

func (f *reachFixture) named(tag, fullName string) uuid.UUID {
	id := guardUser(f.t, f.db, tag)
	if err := f.db.Model(&model.User{}).Where("id = ?", id).Update("full_name", fullName).Error; err != nil {
		f.t.Fatalf("đặt tên %s: %v", tag, err)
	}
	return id
}

func (f *reachFixture) course(instructor uuid.UUID) uuid.UUID {
	c := model.Course{InstructorID: instructor, Title: "Khoá " + uuid.NewString()[:6], Slug: "reach-" + uuid.NewString(), Price: decimal.NewFromInt(1)}
	if err := f.db.Create(&c).Error; err != nil {
		f.t.Fatalf("tạo khoá: %v", err)
	}
	return c.ID
}

// org tạo một tổ chức còn sống.
func (f *reachFixture) org() uuid.UUID {
	o := model.Organization{Name: "Tổ chức " + uuid.NewString()[:8], Status: "active"}
	if err := f.db.Create(&o).Error; err != nil {
		f.t.Fatalf("tạo tổ chức: %v", err)
	}
	return o.ID
}

// classOpts: gắn lớp với khoá và/hoặc tổ chức; để trống = lớp cá nhân (không cấp quyền nhắn).
type classOpts struct{ course, org *uuid.UUID }

func (f *reachFixture) class(name, status string, createdBy uuid.UUID, o classOpts, members ...uuid.UUID) uuid.UUID {
	cl := model.Class{Name: name, Status: status, CreatedBy: &createdBy, CourseID: o.course, OrganizationID: o.org}
	if err := f.db.Create(&cl).Error; err != nil {
		f.t.Fatalf("tạo lớp: %v", err)
	}
	for _, m := range members {
		if err := f.db.Create(&model.StudentClass{StudentID: m, ClassID: cl.ID, Status: "active"}).Error; err != nil {
			f.t.Fatalf("thêm học viên vào lớp: %v", err)
		}
	}
	return cl.ID
}

func newReachFixture(t *testing.T) *reachFixture {
	t.Helper()
	f := &reachFixture{t: t, db: isolatedAPISchema(t)}
	f.teacher, f.otherTeacher = f.named("rt", "Cô Hương"), f.named("rt2", "Thầy Khánh")
	f.classOnly, f.archived = f.named("rco", "Nguyễn Văn Ân"), f.named("rar", "Học Viên Lớp Cũ")
	f.enrolled, f.blocked, f.other = f.named("ren", "Đỗ Thị Bình"), f.named("rbl", "Học Viên Đã Chặn"), f.named("rot", "Học Viên Của Thầy Khánh")
	f.parentOK, f.parentNoContact = f.named("rp1", "Phụ Huynh Của Ân"), f.named("rp2", "Phụ Huynh Ẩn")
	f.stranger = f.named("rst", "Người Lạ")
	f.personal, f.personalParent = f.named("rpe", "Học Viên Lớp Cá Nhân"), f.named("rpp", "Phụ Huynh Lớp Cá Nhân")

	f.orgID = f.org()
	org := classOpts{org: &f.orgID}
	f.classID = f.class("10A1", "active", f.teacher, org, f.classOnly)            // lớp tổ chức, chỉ học trong lớp, không ghi danh khoá
	f.archivedClassID = f.class("9A9 cũ", "archived", f.teacher, org, f.archived) // lớp đã lưu trữ
	// B1: giáo viên tự tạo lớp cá nhân (không khoá, không tổ chức) rồi thêm một học viên bất kỳ: KHÔNG cấp quyền nhắn.
	f.personalClassID = f.class("Lớp cá nhân", "active", f.teacher, classOpts{}, f.personal)
	f.courseID = f.course(f.teacher)
	for _, s := range []uuid.UUID{f.enrolled, f.blocked} {
		if err := f.db.Create(&model.Enrollment{UserID: s, CourseID: f.courseID}).Error; err != nil {
			t.Fatalf("ghi danh: %v", err)
		}
	}
	otherCourse := f.course(f.otherTeacher)
	if err := f.db.Create(&model.Enrollment{UserID: f.other, CourseID: otherCourse}).Error; err != nil {
		t.Fatalf("ghi danh: %v", err)
	}

	guardParentChild(t, f.db, f.parentOK, f.classOnly, model.ParentStudentStatusActive)
	guardParentChild(t, f.db, f.parentNoContact, f.enrolled, model.ParentStudentStatusActive)
	if err := f.db.Model(&model.ParentStudentRelation{}).Where("parent_user_id = ?", f.parentNoContact).
		Update("can_contact_teachers", false).Error; err != nil {
		t.Fatalf("tắt liên hệ giáo viên: %v", err)
	}
	guardParentChild(t, f.db, f.personalParent, f.personal, model.ParentStudentStatusActive)
	guardBlock(t, f.db, f.blocked, f.teacher) // học viên chặn giáo viên
	return f
}

func (f *reachFixture) contacts(teacher uuid.UUID, q, kind string, classID, courseID *uuid.UUID, limit int) *dto.TeacherContactsResponse {
	f.t.Helper()
	svc := NewTeacherContactService(repository.NewTeacherReachRepository(f.db), nil)
	res, err := svc.ListContacts(f.t.Context(), teacher, q, kind, classID, courseID, limit)
	if err != nil {
		f.t.Fatalf("ListContacts: %v", err)
	}
	return res
}

func contactIDs(res *dto.TeacherContactsResponse) map[uuid.UUID]dto.TeacherContactDTO {
	m := map[uuid.UUID]dto.TeacherContactDTO{}
	for _, c := range res.Contacts {
		m[c.UserID] = c
	}
	return m
}

func TestTeacherReach_Guard_BangKichBan(t *testing.T) {
	f := newReachFixture(t)
	svc := newConversationServiceWithFriends(f.db) // có checker chặn
	ctx := t.Context()
	cases := []struct {
		name  string
		other uuid.UUID
		want  bool
	}{
		{"học viên chỉ học trong lớp do giáo viên tạo (trước đây 403)", f.classOnly, true},
		{"học viên lớp đã lưu trữ", f.archived, false},
		{"học viên ghi danh khoá", f.enrolled, true},
		{"phụ huynh cho phép liên hệ", f.parentOK, true},
		{"phụ huynh đã tắt can_contact_teachers", f.parentNoContact, false},
		{"học viên đã chặn giáo viên", f.blocked, false},
		{"học viên của giáo viên khác", f.other, false},
		{"người lạ", f.stranger, false},
		{"học viên chỉ nằm trong lớp cá nhân không khoá không tổ chức (B1)", f.personal, false},
		{"phụ huynh của học viên lớp cá nhân (B1)", f.personalParent, false},
	}
	for _, tc := range cases {
		for dir, pair := range map[string][2]uuid.UUID{"gv->người": {f.teacher, tc.other}, "người->gv": {tc.other, f.teacher}} {
			ok, err := svc.CanStartDirectConversation(ctx, pair[0], pair[1])
			if err != nil || ok != tc.want {
				t.Errorf("%s (%s): muốn %v, nhận %v (lỗi %v)", tc.name, dir, tc.want, ok, err)
			}
		}
	}
	// Tạo thật qua service: 201 cho học viên chỉ học lớp, ErrConversationNotAllowed cho lớp đã lưu trữ.
	if _, err := svc.CreateDirectConversation(ctx, f.teacher, f.classOnly); err != nil {
		t.Errorf("tạo DM giáo viên -> học viên chỉ học lớp: muốn thành công, lỗi %v", err)
	}
	if _, err := svc.CreateDirectConversation(ctx, f.teacher, f.archived); !errors.Is(err, ErrConversationNotAllowed) {
		t.Errorf("tạo DM với học viên lớp lưu trữ: muốn ErrConversationNotAllowed, nhận %v", err)
	}
}

func TestTeacherReach_Guard_ChuaNoiTeacherReach_Dong(t *testing.T) {
	f := newReachFixture(t)
	svc := newConversationServiceForTest(f.db)
	svc.SetTeacherReach(nil)
	if ok, err := svc.CanStartDirectConversation(t.Context(), f.teacher, f.enrolled); err != nil || ok {
		t.Errorf("chưa nối TeacherReach: muốn đóng (false), nhận %v (lỗi %v)", ok, err)
	}
}

func TestTeacherContacts_DanhBa_DungNguoi_VaCoLap(t *testing.T) {
	f := newReachFixture(t)
	got := contactIDs(f.contacts(f.teacher, "", "", nil, nil, 0))

	for name, id := range map[string]uuid.UUID{"học viên chỉ học lớp": f.classOnly, "học viên ghi danh": f.enrolled,
		"học viên đã chặn (vẫn hiện để web ghi 'Đã chặn')": f.blocked, "phụ huynh cho phép": f.parentOK} {
		if _, ok := got[id]; !ok {
			t.Errorf("danh bạ phải có %s", name)
		}
	}
	for name, id := range map[string]uuid.UUID{"lớp đã lưu trữ": f.archived, "phụ huynh tắt liên hệ": f.parentNoContact,
		"học viên của giáo viên khác": f.other, "người lạ": f.stranger, "chính giáo viên": f.teacher,
		"học viên lớp cá nhân (B1)": f.personal, "phụ huynh học viên lớp cá nhân (B1)": f.personalParent} {
		if _, ok := got[id]; ok {
			t.Errorf("danh bạ KHÔNG được có %s", name)
		}
	}

	// GV khác không thấy học viên của GV này.
	otherGot := contactIDs(f.contacts(f.otherTeacher, "", "", nil, nil, 0))
	if _, ok := otherGot[f.classOnly]; ok {
		t.Error("giáo viên khác thấy học viên lớp của giáo viên này")
	}
	if _, ok := otherGot[f.other]; !ok {
		t.Error("giáo viên khác phải thấy học viên của chính mình")
	}

	// is_blocked: học viên đã chặn giáo viên vẫn trong danh bạ nhưng đánh dấu chặn; chặn chiều ngược lại (GV chặn) cũng tính.
	for id, want := range map[uuid.UUID]bool{f.blocked: true, f.classOnly: false, f.enrolled: false, f.parentOK: false} {
		if got[id].IsBlocked != want {
			t.Errorf("%s: is_blocked = %v, muốn %v", got[id].Name, got[id].IsBlocked, want)
		}
	}
	guardBlock(t, f.db, f.teacher, f.enrolled)
	if !contactIDs(f.contacts(f.teacher, "", "", nil, nil, 0))[f.enrolled].IsBlocked {
		t.Error("giáo viên chặn học viên: is_blocked phải true (chặn một trong hai chiều)")
	}
	if c := got[f.classOnly]; c.Kind != "student" || len(c.Contexts) != 1 || c.Contexts[0].ClassName == nil || *c.Contexts[0].ClassName != "10A1" {
		t.Errorf("học viên chỉ học lớp: muốn 1 ngữ cảnh lớp 10A1, nhận %+v", c)
	}
	if c := got[f.parentOK]; c.Kind != "parent" || len(c.Children) != 1 || c.Children[0].UserID != f.classOnly || c.Contexts == nil || len(c.Contexts) != 0 || c.Children == nil {
		t.Errorf("phụ huynh: muốn 1 con (Ân) và mảng rỗng (không null) cho contexts, nhận %+v", c)
	}
}

// Bất biến hai chiều giữa danh bạ (ListContacts) và guard (CanStartDirectConversation), trên MỘT tập kỳ vọng cố định.
//
// Thành thật về phạm vi: cả hai cùng đọc mảnh CTE teacherTaughtStudentsCTE, nên bỏ nhánh lớp khỏi CTE làm danh bạ và guard
// co lại CÙNG LÚC; sự đổi đó bị bắt bởi phép so bằng tập CHÍNH XÁC ở đây (và TestTeacherReach_Guard_BangKichBan), không phải
// bởi phép "mọi người trong danh bạ qua guard". Phép so guard bắt kiểu lệch khác: IsStudentOfTeacher/IsParentOfTaughtStudent
// và collectStudents/collectParents (hai đường SQL đọc cùng CTE) tách nhau ra. Hai chiều: danh bạ ⊆ guard cho phép
// (trừ người đã chặn) và guard cho phép ⊆ danh bạ (không ai nhắn được mà không có trong danh bạ).
func TestTeacherContacts_BatBien_DanhBaVaGuardKhopTapChinhXac(t *testing.T) {
	f := newReachFixture(t)
	svc := newConversationServiceWithFriends(f.db)
	res := f.contacts(f.teacher, "", "", nil, nil, 0)

	wantContacts := map[uuid.UUID]string{f.classOnly: "học viên lớp tổ chức", f.enrolled: "học viên ghi danh",
		f.blocked: "học viên đã chặn", f.parentOK: "phụ huynh cho phép"}
	got := contactIDs(res)
	for id, name := range wantContacts {
		if _, ok := got[id]; !ok {
			t.Errorf("danh bạ thiếu %s", name)
		}
	}
	for id, c := range got {
		if _, ok := wantContacts[id]; !ok {
			t.Errorf("danh bạ thừa %s (%s)", c.Name, c.Kind)
		}
	}
	if res.Total != len(wantContacts) {
		t.Errorf("total = %d, muốn %d", res.Total, len(wantContacts))
	}

	everyone := []uuid.UUID{f.classOnly, f.archived, f.enrolled, f.blocked, f.other, f.parentOK, f.parentNoContact, f.stranger,
		f.personal, f.personalParent, f.otherTeacher}
	for _, id := range everyone {
		_, listed := got[id]
		want := listed && id != f.blocked
		ok, err := svc.CanStartDirectConversation(t.Context(), f.teacher, id)
		if err != nil || ok != want {
			t.Errorf("%s: guard = %v, muốn %v (trong danh bạ: %v, lỗi %v)", f.nameOf(id), ok, want, listed, err)
		}
	}
}

func TestTeacherContacts_BoLoc(t *testing.T) {
	f := newReachFixture(t)

	if got := contactIDs(f.contacts(f.teacher, "", "parent", nil, nil, 0)); len(got) != 1 || got[f.parentOK].Kind != "parent" {
		t.Errorf("kind=parent: muốn đúng phụ huynh cho phép, nhận %v", got)
	}
	if got := contactIDs(f.contacts(f.teacher, "", "student", nil, nil, 0)); len(got) != 3 || got[f.parentOK].UserID != uuid.Nil {
		t.Errorf("kind=student: muốn 3 học viên, nhận %v", got)
	}
	// Tìm không dấu, không phân biệt hoa thường: "an" khớp "Nguyễn Văn Ân" và phụ huynh của Ân (qua tên con).
	got := contactIDs(f.contacts(f.teacher, "van an", "", nil, nil, 0))
	if _, ok := got[f.classOnly]; !ok {
		t.Errorf("q='van an' phải ra học viên Nguyễn Văn Ân, nhận %v", got)
	}
	if _, ok := got[f.parentOK]; !ok {
		t.Errorf("q='van an' phải ra phụ huynh của Ân (khớp theo tên con), nhận %v", got)
	}
	if _, ok := got[f.enrolled]; ok {
		t.Errorf("q='van an' không được ra Đỗ Thị Bình")
	}
	// Lọc theo lớp: chỉ học viên lớp 10A1 và phụ huynh của họ.
	got = contactIDs(f.contacts(f.teacher, "", "", &f.classID, nil, 0))
	if len(got) != 2 || got[f.classOnly].UserID == uuid.Nil || got[f.parentOK].UserID == uuid.Nil {
		t.Errorf("class_id=10A1: muốn {Ân, phụ huynh Ân}, nhận %v", got)
	}
	// Lọc theo khoá: học viên ghi danh khoá (phụ huynh tắt liên hệ vẫn ẩn).
	got = contactIDs(f.contacts(f.teacher, "", "", nil, &f.courseID, 0))
	if len(got) != 2 || got[f.enrolled].UserID == uuid.Nil || got[f.blocked].UserID == uuid.Nil {
		t.Errorf("course_id: muốn {Bình, học viên đã chặn}, nhận %v", got)
	}
	// limit cắt nhưng total giữ nguyên; bộ lọc khoá/lớp luôn đủ (không bị q thu hẹp).
	res := f.contacts(f.teacher, "van an", "", nil, nil, 1)
	if len(res.Contacts) != 1 || res.Total != 2 {
		t.Errorf("limit=1: muốn 1 dòng, total 2; nhận %d dòng, total %d", len(res.Contacts), res.Total)
	}
	if len(res.Filters.Classes) != 1 || res.Filters.Classes[0].Name != "10A1" || len(res.Filters.Courses) != 1 {
		t.Errorf("filters: muốn 1 lớp 10A1 + 1 khoá, nhận %+v", res.Filters)
	}
	// kind sai -> lỗi nghiệp vụ 400.
	if _, err := NewTeacherContactService(repository.NewTeacherReachRepository(f.db), nil).
		ListContacts(t.Context(), f.teacher, "", "admin", nil, nil, 0); err == nil {
		t.Error("kind=admin: muốn lỗi")
	}
}

func TestTeacherContacts_GopKhoaVaLop_MotNguCanh(t *testing.T) {
	f := newReachFixture(t)
	// Bình vừa ghi danh khoá, vừa học lớp thuộc đúng khoá đó: một ngữ cảnh "Khoá · Lớp", không hai dòng.
	cl := model.Class{Name: "Lớp Khoá Bình", Status: "active", CourseID: &f.courseID}
	if err := f.db.Create(&cl).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Create(&model.StudentClass{StudentID: f.enrolled, ClassID: cl.ID, Status: "active"}).Error; err != nil {
		t.Fatal(err)
	}
	c := contactIDs(f.contacts(f.teacher, "", "student", nil, nil, 0))[f.enrolled]
	if len(c.Contexts) != 1 || c.Contexts[0].CourseID == nil || c.Contexts[0].ClassName == nil || *c.Contexts[0].ClassName != "Lớp Khoá Bình" {
		t.Errorf("muốn 1 ngữ cảnh gộp khoá+lớp, nhận %+v", c.Contexts)
	}
}

func (f *reachFixture) nameOf(id uuid.UUID) string {
	var u model.User
	if err := f.db.First(&u, "id = ?", id).Error; err != nil {
		return id.String()
	}
	if u.FullName != nil {
		return *u.FullName
	}
	return u.UserName
}

package service

// Postgres thật: mỗi lớp đúng một giảng viên chính (class_teacher_primary.go). Bỏ kiểm giảng viên chính ở resolve thì ca "đã có
// giảng viên chính" ĐỎ; bỏ nhánh lớp cá nhân thì ca lớp cá nhân ĐỎ; hoán vai ở nhiều transaction thay vì một thì ca đua ĐỎ.

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/database"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/testutil/pgtest"
)

type primaryTeacherEnv struct {
	*r5ClassEnv
	t       *testing.T
	teacher []model.User // thành viên tổ chức A, giảng viên hợp lệ để gán
}

func newPrimaryTeacherEnv(t *testing.T) *primaryTeacherEnv {
	e := &primaryTeacherEnv{r5ClassEnv: newR5ClassEnv(t), t: t}
	teachers := map[uuid.UUID]bool{}
	for i := 0; i < 3; i++ {
		u := e.user("giang-vien")
		e.grant(u, e.orgA, e.orgRole(e.orgA, "GIANG_VIEN"))
		teachers[u.ID] = true
		e.teacher = append(e.teacher, u)
	}
	e.classes.teacherRepo = s4TeacherRepo{teachers: teachers}
	return e
}

func (e *primaryTeacherEnv) roles(class model.Class) map[uuid.UUID]string {
	e.t.Helper()
	var rows []model.TeacherClass
	if err := e.db.Where("class_id = ?", class.ID).Find(&rows).Error; err != nil {
		e.t.Fatal(err)
	}
	out := map[uuid.UUID]string{}
	for _, r := range rows {
		out[r.TeacherID] = r.Role
	}
	return out
}

func countRole(roles map[uuid.UUID]string, role string) int {
	n := 0
	for _, r := range roles {
		if r == role {
			n++
		}
	}
	return n
}

func TestPrimaryTeacher_OrgClass_AssignDefaultsToAssistantAndRejectsSecondPrimary(t *testing.T) {
	e := newPrimaryTeacherEnv(t)
	ctx := context.Background()
	class := e.classInOrgA(t) // coTeacher là giảng viên chính

	got, err := e.classes.AssignTeacherToClass(ctx, class.ID, e.ownerA.ID, false, dto.AssignTeacherDTO{TeacherID: e.teacher[0].ID})
	if err != nil || got.Role != "assistant" {
		t.Fatalf("gán không nêu vai khi lớp đã có giảng viên chính: role=%v err=%v, muốn assistant", got, err)
	}
	_, err = e.classes.AssignTeacherToClass(ctx, class.ID, e.ownerA.ID, false, dto.AssignTeacherDTO{TeacherID: e.teacher[1].ID, Role: "primary"})
	if !errors.Is(err, ErrPrimaryTeacherExists) {
		t.Fatalf("gán giảng viên chính thứ hai: err=%v, muốn ErrPrimaryTeacherExists", err)
	}
	if _, ok := e.roles(class)[e.teacher[1].ID]; ok {
		t.Fatal("giảng viên bị từ chối vẫn được gán vào lớp")
	}
	if n := countRole(e.roles(class), "primary"); n != 1 {
		t.Fatalf("lớp có %d giảng viên chính, muốn 1", n)
	}
}

func TestPrimaryTeacher_OrgClass_BulkAssignAllowsOnlyOnePrimary(t *testing.T) {
	e := newPrimaryTeacherEnv(t)
	ctx := context.Background()
	class := e.classInOrgA(t)
	if err := e.db.Where("class_id = ?", class.ID).Delete(&model.TeacherClass{}).Error; err != nil { // lớp chưa có giảng viên
		t.Fatal(err)
	}
	_, err := e.classes.AssignTeachersToClass(ctx, class.ID, e.ownerA.ID, false, dto.AssignTeachersDTO{Teachers: []dto.AssignTeacherDTO{
		{TeacherID: e.teacher[0].ID, Role: "primary"}, {TeacherID: e.teacher[1].ID, Role: "primary"},
	}})
	if !errors.Is(err, ErrPrimaryTeacherExists) {
		t.Fatalf("hai giảng viên chính trong một lô: err=%v, muốn ErrPrimaryTeacherExists", err)
	}
	if len(e.roles(class)) != 0 {
		t.Fatal("lô bị từ chối vẫn ghi giảng viên")
	}
	got, err := e.classes.AssignTeachersToClass(ctx, class.ID, e.ownerA.ID, false, dto.AssignTeachersDTO{Teachers: []dto.AssignTeacherDTO{
		{TeacherID: e.teacher[0].ID}, {TeacherID: e.teacher[1].ID}, {TeacherID: e.teacher[2].ID},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Role != "primary" || got[1].Role != "assistant" || got[2].Role != "assistant" {
		t.Fatalf("vai mặc định của lô = %s/%s/%s, muốn primary/assistant/assistant", got[0].Role, got[1].Role, got[2].Role)
	}
}

func TestPrimaryTeacher_OrgClass_ChangePrimarySwapsRolesAndKeepsExactlyOne(t *testing.T) {
	e := newPrimaryTeacherEnv(t)
	ctx := context.Background()
	class := e.classInOrgA(t)
	if _, err := e.classes.AssignTeacherToClass(ctx, class.ID, e.ownerA.ID, false, dto.AssignTeacherDTO{TeacherID: e.teacher[0].ID, Role: "assistant"}); err != nil {
		t.Fatal(err)
	}

	got, err := e.classes.ChangeTeacherRole(ctx, class.ID, e.teacher[0].ID, e.ownerA.ID, false, "primary")
	if err != nil || got.Role != "primary" {
		t.Fatalf("đổi giảng viên chính: %v err=%v", got, err)
	}
	roles := e.roles(class)
	if roles[e.teacher[0].ID] != "primary" || roles[e.coTeacher.ID] != "assistant" || countRole(roles, "primary") != 1 {
		t.Fatalf("sau hoán vai: %v, muốn người mới primary, người cũ assistant, đúng một primary", roles)
	}
	// Gọi lại cùng yêu cầu không đổi gì.
	if _, err := e.classes.ChangeTeacherRole(ctx, class.ID, e.teacher[0].ID, e.ownerA.ID, false, "primary"); err != nil {
		t.Fatalf("đổi lại cùng vai: %v", err)
	}
	// Hạ trực tiếp người chính xuống trợ giảng sẽ làm lớp không còn ai chính.
	if _, err := e.classes.ChangeTeacherRole(ctx, class.ID, e.teacher[0].ID, e.ownerA.ID, false, "assistant"); !errors.Is(err, ErrPrimaryTeacherRequired) {
		t.Fatalf("hạ giảng viên chính: err=%v, muốn ErrPrimaryTeacherRequired", err)
	}
	if _, err := e.classes.ChangeTeacherRole(ctx, class.ID, e.teacher[2].ID, e.ownerA.ID, false, "primary"); err == nil {
		t.Fatal("đổi vai cho người chưa được gán vào lớp phải bị từ chối")
	}
	// Gỡ giảng viên chính khi lớp còn người khác bị chặn; gỡ trợ giảng thì được.
	if err := e.classes.RemoveTeacherFromClass(ctx, class.ID, e.teacher[0].ID, e.ownerA.ID, false); !errors.Is(err, ErrPrimaryTeacherRequired) {
		t.Fatalf("gỡ giảng viên chính khi còn trợ giảng: err=%v, muốn ErrPrimaryTeacherRequired", err)
	}
	if err := e.classes.RemoveTeacherFromClass(ctx, class.ID, e.coTeacher.ID, e.ownerA.ID, false); err != nil {
		t.Fatalf("gỡ trợ giảng: %v", err)
	}
}

func TestPrimaryTeacher_PersonalClass_OnlyAssistantsCanBeAdded(t *testing.T) {
	e := newPrimaryTeacherEnv(t)
	ctx := context.Background()
	class := e.personalClassOfOrgMember(t)
	mustCreate(t, e.db, &model.TeacherClass{TeacherID: e.instructor.ID, ClassID: class.ID, Role: "primary"})
	if err := e.db.Model(&model.Class{}).Where("id = ?", class.ID).Update("created_by", e.instructor.ID).Error; err != nil {
		t.Fatal(err)
	}

	if _, err := e.classes.AssignTeacherToClass(ctx, class.ID, e.instructor.ID, false, dto.AssignTeacherDTO{TeacherID: e.teacher[0].ID, Role: "primary"}); !errors.Is(err, ErrPersonalClassAssistantOnly) {
		t.Fatalf("thêm giảng viên chính vào lớp cá nhân: err=%v, muốn ErrPersonalClassAssistantOnly", err)
	}
	got, err := e.classes.AssignTeacherToClass(ctx, class.ID, e.instructor.ID, false, dto.AssignTeacherDTO{TeacherID: e.teacher[1].ID})
	if err != nil || got.Role != "assistant" {
		t.Fatalf("thêm trợ giảng vào lớp cá nhân: role=%v err=%v", got, err)
	}
	if _, err := e.classes.ChangeTeacherRole(ctx, class.ID, e.teacher[1].ID, e.instructor.ID, false, "primary"); !errors.Is(err, ErrPersonalClassAssistantOnly) {
		t.Fatalf("đổi giảng viên chính của lớp cá nhân: err=%v, muốn ErrPersonalClassAssistantOnly", err)
	}
	if n := countRole(e.roles(class), "primary"); n != 1 || e.roles(class)[e.instructor.ID] != "primary" {
		t.Fatalf("giảng viên chính của lớp cá nhân đã bị đổi: %v", e.roles(class))
	}
}

// Hai request đồng thời cùng nâng người khác lên giảng viên chính: transaction khoá dòng của lớp nên xếp hàng, kết thúc luôn đúng
// một giảng viên chính và không lỗi; schema riêng có đủ unique index của RunPostMigrations.
func TestPrimaryTeacher_ConcurrentSwapsLeaveExactlyOnePrimary(t *testing.T) {
	db := pgtest.IsolatedSchema(t, func(db *gorm.DB) error {
		if err := database.Migrate(db); err != nil {
			return err
		}
		return database.RunPostMigrations(db)
	})
	repo := repository.NewClassRepository(db)
	class := model.Class{Name: "race-" + uuid.NewString()[:6], Status: "active"}
	mustCreate(t, db, &class)
	ids := make([]uuid.UUID, 4)
	for i := range ids {
		u := model.User{Email: uuid.NewString()[:8] + "@40study.test", PasswordHash: "x", UserName: "gv-" + uuid.NewString()[:8]}
		mustCreate(t, db, &u)
		ids[i] = u.ID
		role := "assistant"
		if i == 0 {
			role = "primary"
		}
		mustCreate(t, db, &model.TeacherClass{TeacherID: u.ID, ClassID: class.ID, Role: role})
	}
	var wg sync.WaitGroup
	errs := make(chan error, len(ids)*3)
	for round := 0; round < 3; round++ {
		for _, id := range ids {
			wg.Add(1)
			go func(id uuid.UUID) {
				defer wg.Done()
				errs <- repo.SwapPrimaryTeacher(context.Background(), class.ID, id)
			}(id)
		}
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("hoán vai đồng thời: %v", err)
		}
	}
	var primaries int64
	db.Model(&model.TeacherClass{}).Where("class_id = ? AND role = 'primary'", class.ID).Count(&primaries)
	if primaries != 1 {
		t.Fatalf("còn %d giảng viên chính sau các lần hoán vai đồng thời, muốn 1", primaries)
	}
}

// Dữ liệu cũ có hai giảng viên chính (index một giảng viên chính bị bỏ qua lúc migrate): API phải dọn được bằng cách hạ/gỡ người thừa,
// nhưng không để lớp mất người chính cuối cùng; hoán vai cho người đã rời lớp không được làm mất giảng viên chính.
func TestPrimaryTeacher_LegacyDuplicatePrimariesCanBeCleanedUp_AndSwapNeedsTargetInClass(t *testing.T) {
	db := pgtest.IsolatedSchema(t, func(db *gorm.DB) error {
		if err := database.Migrate(db); err != nil {
			return err
		}
		return db.Exec(`DROP INDEX IF EXISTS uq_teacher_classes_one_primary`).Error
	})
	ctx := context.Background()
	repo := repository.NewClassRepository(db)
	teachers := map[uuid.UUID]bool{}
	var ids []uuid.UUID
	for i := 0; i < 3; i++ {
		u := model.User{Email: uuid.NewString()[:8] + "@40study.test", PasswordHash: "x", UserName: "gv-" + uuid.NewString()[:8]}
		mustCreate(t, db, &u)
		teachers[u.ID] = true
		ids = append(ids, u.ID)
	}
	admin := model.User{Email: uuid.NewString()[:8] + "@40study.test", PasswordHash: "x", UserName: "ad-" + uuid.NewString()[:8]}
	mustCreate(t, db, &admin)
	svc := NewClassService(repo, repository.NewCourseRepository(db), s4TeacherRepo{teachers: teachers}, nil, nil)

	newLegacyClass := func() model.Class {
		class := model.Class{Name: "legacy-" + uuid.NewString()[:6], Status: "active"}
		mustCreate(t, db, &class)
		mustCreate(t, db, &model.TeacherClass{TeacherID: ids[0], ClassID: class.ID, Role: "primary"})
		mustCreate(t, db, &model.TeacherClass{TeacherID: ids[1], ClassID: class.ID, Role: "primary"})
		mustCreate(t, db, &model.TeacherClass{TeacherID: ids[2], ClassID: class.ID, Role: "assistant"})
		return class
	}
	roleOf := func(class model.Class, id uuid.UUID) string {
		r, err := repo.GetTeacherRole(ctx, class.ID, id)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	// Gỡ một giảng viên chính thừa được; gỡ nốt người chính cuối khi còn trợ giảng thì bị chặn.
	class := newLegacyClass()
	if err := svc.RemoveTeacherFromClass(ctx, class.ID, ids[0], admin.ID, true); err != nil {
		t.Fatalf("gỡ giảng viên chính thừa: %v", err)
	}
	if err := svc.RemoveTeacherFromClass(ctx, class.ID, ids[1], admin.ID, true); !errors.Is(err, ErrPrimaryTeacherRequired) {
		t.Fatalf("gỡ giảng viên chính cuối: err=%v, muốn ErrPrimaryTeacherRequired", err)
	}

	// Hạ người thừa xuống trợ giảng được (cả lớp cá nhân); hạ người chính cuối thì không.
	class = newLegacyClass()
	if got, err := svc.ChangeTeacherRole(ctx, class.ID, ids[0], admin.ID, true, "assistant"); err != nil || got.Role != "assistant" {
		t.Fatalf("hạ giảng viên chính thừa: %v err=%v", got, err)
	}
	if _, err := svc.ChangeTeacherRole(ctx, class.ID, ids[1], admin.ID, true, "assistant"); !errors.Is(err, ErrPersonalClassAssistantOnly) {
		t.Fatalf("hạ giảng viên chính cuối của lớp cá nhân: err=%v, muốn ErrPersonalClassAssistantOnly", err)
	}
	if roleOf(class, ids[1]) != "primary" {
		t.Fatal("giảng viên chính cuối đã bị hạ")
	}

	// Hoán vai cho giảng viên không thuộc lớp: bỏ cả transaction, giảng viên chính cũ giữ nguyên.
	class = newLegacyClass()
	if err := repo.SwapPrimaryTeacher(ctx, class.ID, uuid.New()); !errors.Is(err, repository.ErrTeacherNotInClass) {
		t.Fatalf("hoán vai cho người ngoài lớp: err=%v, muốn ErrTeacherNotInClass", err)
	}
	if roleOf(class, ids[0]) != "primary" || roleOf(class, ids[1]) != "primary" {
		t.Fatal("hoán vai lỗi vẫn hạ giảng viên chính cũ")
	}
}

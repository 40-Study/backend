package service

// Fixture chung cho test khoá học thuộc tổ chức (Postgres thật, schema tạm). Vai thật theo bộ vai mặc định của tổ chức:
// chủ / quản trị (đủ quyền tổ chức), giáo vụ (ORG_COURSES_MANAGE + duyệt nội bộ, không xoá), kế toán, giảng viên tổ chức
// (không quyền), người ngoài, chủ tổ chức khác, và vai đã bị gỡ.

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/data"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

var (
	courseOrgAcademicPerms = []string{
		"ORG_DASHBOARD_VIEW", "ORG_CATEGORIES_MANAGE", "COURSES_APPROVE_OWN_ORG", "ORG_COURSES_VIEW", "ORG_COURSES_MANAGE",
		"ORG_CLASSES_VIEW", "ORG_CLASSES_MANAGE",
	}
	courseOrgAccountantPerms = []string{"ORG_DASHBOARD_VIEW", "ORG_FINANCE_VIEW", "ORG_PLATFORM_FEE_MANAGE", "REPORTS_VIEW_ORG"}
)

type courseOrgEnv struct {
	*s6OrgEnv
	owner, admin, academic, accountant, orgTeacher, authorTeacher, newTeacher, outsider, ownerB, revoked model.User
	teachers                                                                                             map[uuid.UUID]bool
}

// feeGate: cổng phí sàn giả; lockedOrgs là tổ chức đang hết hạn. Mọi câu hỏi khác trả false.
type feeGate struct{ lockedOrgs map[uuid.UUID]bool }

func (g feeGate) OwnerLocked(_ context.Context, ownerType string, id uuid.UUID) (bool, *time.Time) {
	return ownerType == model.PlatformFeeTargetOrg && g.lockedOrgs[id], nil
}
func (feeGate) CourseLocked(context.Context, uuid.UUID) bool                   { return false }
func (feeGate) ClassLocked(context.Context, uuid.UUID) bool                    { return false }
func (feeGate) AssignmentLocked(context.Context, uuid.UUID) bool               { return false }
func (feeGate) SessionLocked(context.Context, uuid.UUID) bool                  { return false }
func (feeGate) TeacherLocked(context.Context, uuid.UUID) bool                  { return false }
func (feeGate) LearnerCourseLocked(context.Context, uuid.UUID, uuid.UUID) bool { return false }

func newCourseOrgEnv(t *testing.T) *courseOrgEnv {
	t.Helper()
	e := &courseOrgEnv{s6OrgEnv: newS6OrgEnv(t)}
	for name, u := range map[string]*model.User{
		"owner": &e.owner, "admin": &e.admin, "academic": &e.academic, "accountant": &e.accountant, "org-teacher": &e.orgTeacher,
		"author": &e.authorTeacher, "new-teacher": &e.newTeacher, "outsider": &e.outsider, "owner-b": &e.ownerB, "revoked": &e.revoked,
	} {
		*u = e.user(name)
	}
	all := data.OrgPermissionNames()
	e.grant(e.owner, e.orgA, e.orgRole(e.orgA, "ORG_OWNER", all...))
	e.grant(e.admin, e.orgA, e.orgRole(e.orgA, "ORG_ADMIN", all...))
	e.grant(e.academic, e.orgA, e.orgRole(e.orgA, "ORG_ACADEMIC", courseOrgAcademicPerms...))
	e.grant(e.accountant, e.orgA, e.orgRole(e.orgA, "ORG_ACCOUNTANT", courseOrgAccountantPerms...))
	teacherRole := e.orgTeacherRole(e.orgA) // vai ORG_TEACHER không quyền: dùng chung cho mọi giảng viên của tổ chức A
	e.grant(e.orgTeacher, e.orgA, teacherRole)
	e.grant(e.authorTeacher, e.orgA, teacherRole)
	e.grant(e.newTeacher, e.orgA, teacherRole)
	e.grant(e.ownerB, e.orgB, e.orgRole(e.orgB, "ORG_OWNER", all...))
	e.grant(e.revoked, e.orgA, e.orgRole(e.orgA, "ORG_OWNER", all...))
	if err := e.db.Model(&model.UserOrganizationRole{}).Where("user_id = ?", e.revoked.ID).
		Update("status", model.UserOrgRoleStatusInactive).Error; err != nil {
		t.Fatal(err)
	}
	e.teachers = map[uuid.UUID]bool{e.authorTeacher.ID: true, e.newTeacher.ID: true, e.orgTeacher.ID: true, e.outsider.ID: true}
	return e
}

func (e *courseOrgEnv) svc() *CourseService {
	return NewCourseService(repository.NewCourseRepository(e.db), repository.NewCategoryRepository(e.db),
		repository.NewTagRepository(e.db), repository.NewEnrollmentRepository(e.db)).
		WithOrgAccess(repository.NewClassRepository(e.db), e.checker, s4TeacherRepo{teachers: e.teachers})
}

// lockedCtx: context mà tổ chức org đang hết hạn phí sàn.
func lockedCtx(org model.Organization) context.Context {
	return WithPartnerGate(context.Background(), feeGate{lockedOrgs: map[uuid.UUID]bool{org.ID: true}})
}

// orgCourse: khoá của tổ chức org do author viết, ở trạng thái status.
func (e *courseOrgEnv) orgCourse(org model.Organization, author model.User, status string) model.Course {
	e.t.Helper()
	c := e.course(author)
	if err := e.db.Model(&model.Course{}).Where("id = ?", c.ID).Updates(map[string]any{"organization_id": org.ID, "status": status}).Error; err != nil {
		e.t.Fatal(err)
	}
	c.OrganizationID, c.Status = &org.ID, status
	return c
}

func (e *courseOrgEnv) reload(c model.Course) model.Course {
	e.t.Helper()
	var out model.Course
	if err := e.db.First(&out, "id = ?", c.ID).Error; err != nil {
		e.t.Fatal(err)
	}
	return out
}

func freeCourseReq(author model.User, org *model.Organization, hasCreate bool) dto.CreateCourseDTO {
	free := true
	req := dto.CreateCourseDTO{InstructorID: author.ID, Title: "Khoá tổ chức " + uuid.NewString()[:6], Price: decimal.Zero, IsFree: &free, CreatorHasCoursesCreate: hasCreate}
	if org != nil {
		req.OrganizationID = &org.ID
	}
	return req
}

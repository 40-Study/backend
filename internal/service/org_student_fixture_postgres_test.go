package service

// Fixture dùng chung cho test học viên của tổ chức (ORG-2.x, Postgres thật, schema tạm): hai tổ chức, đủ vai mặc định,
// lớp tổ chức A / B và một lớp cá nhân do giảng viên của A dạy, học viên ở từng nơi.

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type orgStudentEnv struct {
	*orgAccessEnv
	insight *StudentInsightService
	svc     *OrgStudentService
	orgA    model.Organization
	orgB    model.Organization
	actors  map[string]model.User
	now     time.Time
}

func newOrgStudentEnv(t *testing.T) *orgStudentEnv {
	t.Helper()
	e := &orgStudentEnv{orgAccessEnv: newOrgAccessEnv(t), actors: map[string]model.User{}, now: time.Date(2026, 12, 5, 9, 0, 0, 0, vnZone)}
	e.orgA, e.orgB = e.org(), e.org()
	e.backfill()
	e.insight = NewStudentInsightService(e.db, e.classRepo, repository.NewCourseRepository(e.db), e.checker, nil)
	e.insight.now = func() time.Time { return e.now }
	e.svc = NewOrgStudentService(e.insight)
	for key, role := range map[string]string{"owner": repository.OrgOwnerRoleName, "admin": repository.OrgAdminRoleName,
		"academic": repository.OrgAcademicRoleName, "accountant": repository.OrgAccountantRoleName,
		"org-teacher": repository.OrgTeacherRoleName, "org-student": repository.OrgStudentRoleName} {
		u := e.user(key)
		e.grantOrgRole(u, e.orgA, e.roleNamed(e.orgA, role))
		e.actors[key] = u
	}
	e.actors["outsider"] = e.user("outsider")
	ownerB := e.user("owner-b")
	e.grantOrgRole(ownerB, e.orgB, e.roleNamed(e.orgB, repository.OrgOwnerRoleName))
	e.actors["owner-b"] = ownerB
	sys := e.user("sys-admin")
	all := make([]string, 0, len(e.permIDs))
	for name := range e.permIDs {
		all = append(all, name)
	}
	e.systemRole(sys, "SYSTEM_ADMIN", all...)
	e.actors["sys-admin"] = sys
	return e
}

// allowedActors / deniedActors: vai được / không được đọc học viên (ORG_OWNER, ORG_ADMIN, ORG_ACADEMIC có quyền).
var (
	orgStudentAllowed = []string{"owner", "admin", "academic"}
	orgStudentDenied  = []string{"accountant", "org-teacher", "org-student", "outsider", "owner-b", "sys-admin"}
)

func (e *orgStudentEnv) mkClass(org *model.Organization, status string) model.Class {
	e.t.Helper()
	c := model.Class{Name: "Lớp " + uuid.NewString()[:6], Status: status}
	if org != nil {
		c.OrganizationID = &org.ID
	}
	mustCreate(e.t, e.db, &c)
	return c
}

func (e *orgStudentEnv) student(name string) model.User {
	e.t.Helper()
	u := e.user("stu")
	if err := e.db.Model(&model.User{}).Where("id = ?", u.ID).Update("full_name", name).Error; err != nil {
		e.t.Fatal(err)
	}
	u.FullName = &name
	return u
}

func (e *orgStudentEnv) enroll(u model.User, c model.Class, daysAgo int) {
	e.t.Helper()
	mustCreate(e.t, e.db, &model.StudentClass{StudentID: u.ID, ClassID: c.ID, Status: "active", EnrolledAt: e.now.AddDate(0, 0, -daysAgo)})
}

func (e *orgStudentEnv) member(u model.User, org model.Organization) {
	e.t.Helper()
	e.grantOrgRole(u, org, e.roleNamed(org, repository.OrgStudentRoleName))
}

// alert tạo cảnh báo đang mở cho học viên trong lớp (tín hiệu khác nhau để qua uq_student_alerts_open).
func (e *orgStudentEnv) alert(u model.User, c model.Class, signal string) {
	e.t.Helper()
	mustCreate(e.t, e.db, &model.StudentAlert{ClassID: c.ID, StudentID: u.ID, Signal: signal, OccurrenceKey: signal + "-" + uuid.NewString()[:6],
		Status: model.StudentAlertOpen, Reason: "test", DetectedAt: e.now, EvaluatedAt: e.now})
}

package service

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestOrgTimesheetMyOrganizationsUsesPersonalWorkAndActiveMembership(t *testing.T) {
	e := newOrgTimesheetEnv(t)
	svc := NewOrgTimesheetService(repository.NewOrgTimesheetRepository(e.db), repository.NewClassRepository(e.db), nil)
	svc.now = func() time.Time { return orgTsNow }
	teacher := e.member(e.orgA)
	other := e.member(e.orgB)
	liveOrg, storedOrg, cancelledOrg, inactiveOrg, revokedOrg := e.org(), e.org(), e.org(), e.org(), e.org()

	e.session(e.classWith(&e.orgB, other), "2026-11-10", "08:00", "09:00", model.SessionCompleted, &teacher)
	// Midnight on November 1 in Vietnam is still October in UTC.
	e.live(e.classWith(&liveOrg, other), teacher, model.LivestreamStatusEnded, "2026-10-31T17:00:00Z", "2026-10-31T18:00:00Z")
	month, err := parseTimesheetMonth(orgTsMonth)
	orgNoErr(t, "parse month", err)
	mustCreate(t, e.db, &model.OrgTimesheet{OrganizationID: storedOrg.ID, TeacherID: teacher.ID, Month: month})
	e.session(e.classWith(&cancelledOrg, other), "2026-11-10", "08:00", "09:00", model.SessionCancelled, &teacher)
	e.session(e.classWith(&inactiveOrg, other), "2026-11-10", "08:00", "09:00", model.SessionCompleted, &teacher)
	orgNoErr(t, "deactivate organization", e.db.Model(&inactiveOrg).Update("status", "inactive").Error)

	e.backfill()
	e.grantOrgRole(teacher, revokedOrg, e.roleNamed(revokedOrg, repository.OrgTeacherRoleName))
	orgNoErr(t, "revoke membership", e.db.Model(&model.UserOrganizationRole{}).
		Where("user_id = ? AND organization_id = ?", teacher.ID, revokedOrg.ID).Update("status", "inactive").Error)

	got, err := svc.MyOrganizations(orgLockedCtx(liveOrg), teacher.ID, orgTsMonth)
	orgNoErr(t, "discover organizations", err)
	want := map[uuid.UUID]bool{e.orgA.ID: false, e.orgB.ID: false, liveOrg.ID: true, storedOrg.ID: false}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want org IDs %v", got, want)
	}
	for _, org := range got {
		locked, ok := want[org.ID]
		if !ok || locked != org.FeeLocked || org.Name == "" {
			t.Errorf("unexpected organization %+v", org)
		}
	}

	got, err = svc.MyOrganizations(orgLockedCtx(), teacher.ID, "2026-10")
	orgNoErr(t, "discover prior month", err)
	if len(got) != 1 || got[0].ID != e.orgA.ID {
		t.Fatalf("prior month should only show active membership: %+v", got)
	}

	got, err = svc.MyOrganizations(orgLockedCtx(), e.outsider.ID, orgTsMonth)
	orgNoErr(t, "discover without work or membership", err)
	if got == nil || len(got) != 0 {
		t.Fatalf("want empty list for unrelated user, got %+v", got)
	}
}

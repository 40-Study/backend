package repository

import (
	"context"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

type OrgTimesheetOrganization struct {
	ID   uuid.UUID
	Name string
}

const orgTimesheetOrganizationsSQL = `
SELECT o.id, o.name
FROM organizations o
JOIN (
    SELECT m.organization_id
    FROM user_organization_roles m
    JOIN roles r ON r.id = m.role_id AND r.organization_id = m.organization_id
        AND r.deleted_at IS NULL AND r.status = 'active'
    WHERE m.user_id = ? AND m.status = 'active' AND m.deleted_at IS NULL
    UNION
    SELECT t.organization_id FROM org_timesheets t WHERE t.teacher_id = ? AND t.month = ?
    UNION
    SELECT c.organization_id ` + orgTimesheetSessionSourceSQL + `
      AND ` + orgTimesheetTeacherSQL + ` = ?
    UNION
    SELECT c.organization_id ` + orgTimesheetLiveSourceSQL + `
      AND ls.host_id = ?
) mine ON mine.organization_id = o.id
WHERE o.deleted_at IS NULL AND o.status = ?
ORDER BY o.name, o.id
`

// MyOrganizations lists active organizations where the caller is a member or has
// work or a stored timesheet in the month. Nonmember substitutes can therefore
// find the same organization they can already access through /timesheets/me.
func (r *OrgTimesheetRepository) MyOrganizations(ctx context.Context, userID uuid.UUID, month, now time.Time) ([]OrgTimesheetOrganization, error) {
	to := month.AddDate(0, 1, 0)
	var rows []OrgTimesheetOrganization
	err := r.db.WithContext(ctx).Raw(orgTimesheetOrganizationsSQL,
		userID, userID, month, month, to, now, userID, month, to, userID, model.OrganizationStatusActive,
	).Scan(&rows).Error
	return rows, err
}

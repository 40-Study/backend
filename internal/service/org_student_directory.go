package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/utils"
)

// ORG-2.1 Danh bạ học viên của tổ chức: học viên = người giữ vai ORG_STUDENT (active) HOẶC đang học một lớp của tổ chức
// HOẶC đã ghi danh một khoá học của tổ chức. Mỗi người một dòng, chỉ số tính trên lớp / khoá / cảnh báo của TỔ CHỨC (không
// cộng lớp cá nhân của giảng viên hay lớp tổ chức khác). Không trả email / số điện thoại.

// OrgStudentFilter: bộ lọc GET /organizations/:organization_id/students.
type OrgStudentFilter struct {
	Query      string
	ClassID    *uuid.UUID
	AlertLevel string // high | medium | none | any
	Sort       string // name (mặc định) | alerts | joined_at
	Order      string
	Page       int
	PageSize   int
}

var orgStudentSortColumns = map[string]string{
	"name":      "lower(COALESCE(NULLIF(u.full_name, ''), u.user_name))",
	"alerts":    "open_alerts",
	"joined_at": "joined_at",
}

type orgStudentRow struct {
	ID               uuid.UUID
	FullName         *string
	UserName         string
	AvatarURL        *string
	IsMember         bool
	ClassCount       int
	ActiveClassCount int
	CourseCount      int
	OpenAlerts       int
	MaxClassAlerts   int
	JoinedAt         time.Time
	Total            int64
}

// orgStudentIDsCTE: các CTE của danh bạ. Cần tham số @org; %s là câu con id khoá học của tổ chức.
const orgStudentIDsCTE = `org_classes AS (SELECT c.id, c.status FROM classes c WHERE c.organization_id = @org AND c.deleted_at IS NULL),
 org_courses AS (%s),
 members AS (
  SELECT uor.user_id AS student_id, MIN(uor.granted_at) AS joined_at
  FROM user_organization_roles uor JOIN roles r ON r.id = uor.role_id
  WHERE uor.organization_id = @org AND uor.status = 'active' AND uor.deleted_at IS NULL
   AND r.name = 'ORG_STUDENT' AND r.organization_id = @org AND r.status = 'active' AND r.deleted_at IS NULL
  GROUP BY uor.user_id
 ),
 cls AS (
  SELECT sc.student_id, COUNT(*) AS class_count, COUNT(*) FILTER (WHERE oc.status = 'active') AS active_class_count,
   MIN(sc.enrolled_at) AS joined_at
  FROM student_classes sc JOIN org_classes oc ON oc.id = sc.class_id
  WHERE ` + insightActiveMembership + `
  GROUP BY sc.student_id
 ),
 crs AS (
  SELECT e.user_id AS student_id, COUNT(*) AS course_count, MIN(e.enrolled_at) AS joined_at
  FROM enrollments e JOIN org_courses oco ON oco.id = e.course_id WHERE e.deleted_at IS NULL GROUP BY e.user_id
 ),
 al_class AS (
  SELECT a.student_id, a.class_id, COUNT(*) AS n
  FROM student_alerts a JOIN org_classes oc ON oc.id = a.class_id
  WHERE a.status = 'open' AND EXISTS (SELECT 1 FROM student_classes sc WHERE sc.class_id = a.class_id AND sc.student_id = a.student_id AND ` + insightActiveMembership + `)
  GROUP BY a.student_id, a.class_id
 ),
 al AS (SELECT student_id, SUM(n) AS open_alerts, MAX(n) AS max_class_alerts FROM al_class GROUP BY student_id),
 ids AS (SELECT student_id FROM members UNION SELECT student_id FROM cls UNION SELECT student_id FROM crs)`

// ListStudents: GET /organizations/:organization_id/students.
func (o *OrgStudentService) ListStudents(ctx context.Context, actorID, orgID uuid.UUID, f OrgStudentFilter) (*dto.OrgStudentListDTO, error) {
	if err := o.requireRead(ctx, actorID, orgID); err != nil {
		return nil, err
	}
	sortKey := f.Sort
	if sortKey == "" {
		sortKey = "name"
	}
	sortExpr, ok := orgStudentSortColumns[sortKey]
	if !ok {
		return nil, errInsightBadFilter("sort không hợp lệ (name | alerts | joined_at).")
	}
	order := strings.ToLower(f.Order)
	switch order {
	case "":
		order = "asc"
		if sortKey == "alerts" {
			order = "desc"
		}
	case "asc", "desc":
	default:
		return nil, errInsightBadFilter("order không hợp lệ (asc | desc).")
	}
	switch f.AlertLevel {
	case "", "none", "any", model.StudentAlertLevelHigh, model.StudentAlertLevelMedium:
	default:
		return nil, errInsightBadFilter("alert_level không hợp lệ (high | medium | none | any).")
	}
	page, pageSize := utils.NormalizePagination(f.Page, f.PageSize)
	out := &dto.OrgStudentListDTO{Items: []dto.OrgStudentRowDTO{}, Page: page, PageSize: pageSize}
	if f.ClassID != nil {
		if err := o.classInOrg(ctx, orgID, *f.ClassID); err != nil {
			return nil, err
		}
	}
	courseSQL, err := o.orgCourseIDsSQL(ctx)
	if err != nil {
		return nil, err
	}
	args := map[string]interface{}{"org": orgID, "limit": pageSize, "offset": (page - 1) * pageSize}
	where := []string{"u.deleted_at IS NULL"}
	if f.ClassID != nil {
		where = append(where, `EXISTS (SELECT 1 FROM student_classes fsc WHERE fsc.student_id = ids.student_id AND fsc.class_id = @class AND `+
			strings.ReplaceAll(insightActiveMembership, "sc.", "fsc.")+`)`)
		args["class"] = *f.ClassID
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		var matched []uuid.UUID
		query := o.db.WithContext(ctx).Model(&model.User{})
		if err := utils.ApplyKeywordSearch(query, q, "users.full_name", "users.user_name").Pluck("users.id", &matched).Error; err != nil {
			return nil, fmt.Errorf("search org students: %w", err)
		}
		if len(matched) == 0 {
			return out, nil
		}
		where = append(where, "ids.student_id IN @matched")
		args["matched"] = matched
	}
	switch f.AlertLevel {
	case "none":
		where = append(where, "COALESCE(al.open_alerts, 0) = 0")
	case "any":
		where = append(where, "COALESCE(al.open_alerts, 0) > 0")
	case model.StudentAlertLevelHigh:
		where = append(where, "COALESCE(al.max_class_alerts, 0) >= 2")
	case model.StudentAlertLevelMedium:
		where = append(where, "COALESCE(al.max_class_alerts, 0) = 1")
	}
	sql := `WITH ` + fmt.Sprintf(orgStudentIDsCTE, courseSQL) + `
 SELECT u.id, u.full_name, u.user_name, u.avatar_url, (members.student_id IS NOT NULL) AS is_member,
  COALESCE(cls.class_count, 0) AS class_count, COALESCE(cls.active_class_count, 0) AS active_class_count,
  COALESCE(crs.course_count, 0) AS course_count, COALESCE(al.open_alerts, 0) AS open_alerts,
  COALESCE(al.max_class_alerts, 0) AS max_class_alerts,
  LEAST(members.joined_at, cls.joined_at, crs.joined_at) AS joined_at, COUNT(*) OVER () AS total
 FROM ids JOIN users u ON u.id = ids.student_id
 LEFT JOIN members ON members.student_id = ids.student_id LEFT JOIN cls ON cls.student_id = ids.student_id
 LEFT JOIN crs ON crs.student_id = ids.student_id LEFT JOIN al ON al.student_id = ids.student_id
 WHERE ` + strings.Join(where, " AND ") + `
 ORDER BY ` + sortExpr + ` ` + order + ` NULLS LAST, lower(COALESCE(NULLIF(u.full_name, ''), u.user_name)), u.id
 LIMIT @limit OFFSET @offset`
	var rows []orgStudentRow
	if err := o.db.WithContext(ctx).Raw(sql, args).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("list org students: %w", err)
	}
	if len(rows) == 0 {
		if page > 1 {
			// Trang vượt quá cuối: không dòng nào mang tổng, đếm riêng bằng cùng bộ lọc.
			cnt := `WITH ` + fmt.Sprintf(orgStudentIDsCTE, courseSQL) + `
 SELECT COUNT(*) FROM ids JOIN users u ON u.id = ids.student_id LEFT JOIN al ON al.student_id = ids.student_id WHERE ` + strings.Join(where, " AND ")
			if err := o.db.WithContext(ctx).Raw(cnt, args).Scan(&out.Total).Error; err != nil {
				return nil, fmt.Errorf("count org students: %w", err)
			}
		}
		return out, nil
	}
	out.Total = rows[0].Total
	for _, r := range rows {
		out.Items = append(out.Items, dto.OrgStudentRowDTO{
			Student:  dto.InsightUserDTO{ID: r.ID, Name: insightName(r.FullName, r.UserName), UserName: r.UserName, AvatarURL: r.AvatarURL},
			IsMember: r.IsMember, ClassCount: r.ClassCount, ActiveClassCount: r.ActiveClassCount, CourseCount: r.CourseCount,
			OpenAlerts: r.OpenAlerts, AlertLevel: alertLevelForCount(r.MaxClassAlerts), JoinedAt: r.JoinedAt})
	}
	return out, nil
}

// ListClasses: lớp của tổ chức (id + tên) để lọc danh bạ theo lớp.
func (o *OrgStudentService) ListClasses(ctx context.Context, actorID, orgID uuid.UUID) ([]dto.OrgStudentClassDTO, error) {
	if err := o.requireRead(ctx, actorID, orgID); err != nil {
		return nil, err
	}
	out := []dto.OrgStudentClassDTO{}
	if err := o.db.WithContext(ctx).Raw(`SELECT id, name FROM classes WHERE organization_id = ? AND deleted_at IS NULL AND status IN ('active', 'archived')
  ORDER BY lower(name), id`, orgID).Scan(&out).Error; err != nil {
		return nil, fmt.Errorf("list org classes: %w", err)
	}
	return out, nil
}

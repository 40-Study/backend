package router

// Môi trường test route bảng công (Postgres + route thật): hai tổ chức A, B với vai mặc định thật, router bảng công và
// nhật ký tổ chức thật. Dùng lại gd0RouteEnv (tạo user, vai, token, gọi HTTP).

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/data"
	"study.com/v1/internal/config"
	"study.com/v1/internal/database"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
	"study.com/v1/internal/testutil/pgtest"
)

type orgTimesheetRouteEnv struct {
	*gd0RouteEnv
	orgB  model.Organization
	audit *service.AuditLogService
}

func newOrgTimesheetRouteEnv(t *testing.T) *orgTimesheetRouteEnv {
	t.Helper()
	db := pgtest.IsolatedSchema(t, database.Migrate)
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	e := &gd0RouteEnv{t: t, db: db, rdb: rdb,
		cfg: &config.Config{JWTSecret: "org-timesheet-route-secret", JWTAccessExpiration: 15 * time.Minute, JWTRefreshExpiration: time.Hour}}
	for _, n := range data.OrgPermissionNames() {
		e.must(db.Create(&model.Permission{Name: n}).Error)
	}
	pc := middleware.NewPermissionChecker(repository.NewUserSystemRoleRepository(db), repository.NewSystemRoleRepository(db),
		repository.NewUserOrganizationRoleRepository(db), repository.NewRoleRepository(db))
	audit := service.NewAuditLogService(repository.NewAuditLogRepository(db))
	classRepo := repository.NewClassRepository(db)

	e.app = fiber.New()
	timesheetSvc := service.NewOrgTimesheetService(repository.NewOrgTimesheetRepository(db), classRepo, pc)
	SetupOrgTimesheetRoutes(e.app.Group("/api"), e.cfg, handler.NewOrgTimesheetHandler(timesheetSvc, pc), rdb, pc, audit)

	e.orgA = model.Organization{Name: "Timesheet A " + uuid.NewString()[:6]}
	e.must(db.Create(&e.orgA).Error)
	orgB := model.Organization{Name: "Timesheet B " + uuid.NewString()[:6]}
	e.must(db.Create(&orgB).Error)
	if _, err := repository.BackfillOrgRolePermissions(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	return &orgTimesheetRouteEnv{gd0RouteEnv: e, orgB: orgB, audit: audit}
}

// orgActor: người giữ vai mặc định roleName của org, token vai đó đang chọn org.
func (e *orgTimesheetRouteEnv) orgActor(org model.Organization, roleName string) (model.User, string) {
	e.t.Helper()
	u := e.user(roleName)
	e.grant(u, org, e.role(org, roleName))
	return u, e.token(u, roleName, &org.ID)
}

func (e *orgTimesheetRouteEnv) auditRows(action string) []model.AuditLog {
	e.t.Helper()
	var rows []model.AuditLog
	e.must(e.db.Where("action = ?", action).Order("created_at").Find(&rows).Error)
	return rows
}

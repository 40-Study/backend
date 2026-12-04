package service

// phí sàn của khoá thuộc tổ chức tính theo TỔ CHỨC (PlatformFeeLock thật); khoá cá nhân vẫn theo giảng viên.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func TestPlatformFee_OrgCourseLockedByOrgNotByAuthor(t *testing.T) {
	f := newPFFixture(t)
	ctx := context.Background()
	org := model.Organization{Name: "QA PF course org " + uuid.NewString()[:8]}
	if err := f.db.Create(&org).Error; err != nil {
		t.Fatal(err)
	}
	author := f.user("pf-org-course-author")
	orgCourse, personal := f.course(author), f.course(author)
	if err := f.db.Model(&model.Course{}).Where("id = ?", orgCourse.ID).Update("organization_id", org.ID).Error; err != nil {
		t.Fatal(err)
	}
	orgCourse.OrganizationID = &org.ID

	// Tác giả có đăng ký TEACHER còn hạn, tổ chức hết hạn: khoá của tổ chức bị khoá, khoá cá nhân không.
	tTier, oTier := f.tier(model.PlatformFeeTargetTeacher), f.tier(model.PlatformFeeTargetOrg)
	teacherUntil := f.now.Add(40 * 24 * time.Hour)
	f.assign(model.PlatformFeeTargetTeacher, author.ID, tTier.ID, &teacherUntil)
	orgUntil := f.now.Add(3 * 24 * time.Hour)
	orgSub := f.assign(model.PlatformFeeTargetOrg, org.ID, oTier.ID, &orgUntil)
	if f.lock.CourseLocked(ctx, orgCourse.ID) || f.lock.OrgLocked(ctx, org.ID) {
		t.Fatal("còn hạn không được khoá")
	}
	f.expire(orgSub.ID, time.Hour)
	if !f.lock.CourseLocked(ctx, orgCourse.ID) || !f.lock.OrgLocked(ctx, org.ID) {
		t.Fatal("tổ chức hết hạn: khoá của tổ chức phải bị khoá")
	}
	if f.lock.CourseLocked(ctx, personal.ID) {
		t.Fatal("khoá cá nhân của tác giả không bị khoá theo tổ chức")
	}

	// CourseService thật dùng cổng này: sửa khoá của tổ chức hết hạn bị chặn, kể cả tác giả; admin thì không.
	svc := (&courseOrgEnv{s6OrgEnv: &s6OrgEnv{s2Fixture: f.s2Fixture}}).svc()
	gated := WithPartnerGate(ctx, f.lock)
	title := "Tên mới"
	if _, err := svc.UpdateCourse(gated, orgCourse.ID, author.ID, false, dto.UpdateCourseDTO{Title: &title}); !errors.Is(err, ErrPartnerFeeExpiredManage) {
		t.Fatalf("tác giả sửa khoá tổ chức hết hạn: muốn PLATFORM_FEE_EXPIRED, được %v", err)
	}
	if _, err := svc.UpdateCourse(gated, orgCourse.ID, f.admin.ID, true, dto.UpdateCourseDTO{Title: &title}); err != nil {
		t.Fatalf("admin không bị khoá: %v", err)
	}
}

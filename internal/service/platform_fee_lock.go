package service

// Khoá đối tác hết hạn phí sàn (đã chốt: hết hạn -> khoá toàn bộ quyền trừ đóng phí; học viên của đối tác không học
// được nữa). Một nguồn duy nhất trả lời "chủ sở hữu này có đang bị khoá không", dùng cho:
//   - middleware.PlatformFeeLock: chặn API của giảng viên / chủ trung tâm đang bị khoá;
//   - PartnerGate: chặn học viên xem bài, nộp bài, vào phòng live của khoá/lớp thuộc đối tác bị khoá;
//   - job mở phòng live tự động: bỏ qua lớp của đối tác bị khoá.
//
// Khoá tính TRỰC TIẾP từ paid_until (paid_until <= now), không chờ job kỳ ghi status, nên hết hạn là khoá ngay và
// trả tiền xong là mở ngay. Đối tác chưa có dòng platform_subscriptions không bị khoá (mặc định an toàn khi migrate).
// Kết quả được nhớ ngắn (platformFeeLockCacheTTL) để không truy vấn DB ở mọi request; trả tiền/gán mức xoá nhớ ngay
// trong tiến trình này, tiến trình khác thấy sau tối đa một TTL.

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

const (
	platformFeeLockCacheTTL = 30 * time.Second
	platformFeeLockCacheMax = 20000
)

// ErrPartnerLocked — học viên thao tác trên khoá/lớp của đối tác đang bị khoá vì hết hạn phí sàn.
var ErrPartnerLocked = apperr.ForbiddenCode("PARTNER_FEE_EXPIRED",
	"Nội dung này đang tạm khoá vì đơn vị giảng dạy chưa gia hạn phí sàn. Bạn sẽ học tiếp được ngay khi đơn vị gia hạn.")

// PartnerGate — phần các service dùng để chặn theo phí sàn. nil = không chặn (test, hoặc chưa nối).
//
// Luật sở hữu (đã chốt 03/12/2026): khoá học thuộc giảng viên chủ khoá (đăng ký TEACHER của instructor_id); trung tâm
// chỉ sở hữu LỚP (classes.organization_id). Trung tâm hết hạn thì lớp của trung tâm bị khoá, kể cả việc học nội dung
// khoá học qua lớp đó; bản thân khoá học vẫn theo đăng ký của giảng viên chủ khoá.
type PartnerGate interface {
	CourseLocked(ctx context.Context, courseID uuid.UUID) bool
	ClassLocked(ctx context.Context, classID uuid.UUID) bool
	AssignmentLocked(ctx context.Context, assignmentID uuid.UUID) bool
	// SessionLocked: lớp của phiên live bị khoá.
	SessionLocked(ctx context.Context, sessionID uuid.UUID) bool
	// TeacherLocked: đăng ký TEACHER của user đã hết hạn.
	TeacherLocked(ctx context.Context, userID uuid.UUID) bool
	// LearnerCourseLocked: học viên học khoá này bị chặn — giảng viên chủ khoá hết hạn, hoặc học viên đang ở một lớp
	// của khoá thuộc trung tâm đã hết hạn.
	LearnerCourseLocked(ctx context.Context, userID, courseID uuid.UUID) bool
}

type lockCacheEntry struct {
	paidUntil *time.Time // nil = chưa được gán mức phí
	fetched   time.Time
}

// PlatformFeeLock trả lời câu hỏi khoá cho cả middleware lẫn PartnerGate.
type PlatformFeeLock struct {
	repo  *repository.PlatformFeeRepository
	now   func() time.Time
	mu    sync.Mutex
	cache map[string]lockCacheEntry
}

func NewPlatformFeeLock(repo *repository.PlatformFeeRepository) *PlatformFeeLock {
	return &PlatformFeeLock{repo: repo, now: time.Now, cache: map[string]lockCacheEntry{}}
}

func lockCacheKey(ownerType string, ownerID uuid.UUID) string {
	return ownerType + ":" + ownerID.String()
}

// Invalidate xoá kết quả nhớ của một chủ sở hữu (sau khi trả tiền, gán/đổi/bỏ mức).
func (l *PlatformFeeLock) Invalidate(ownerType string, ownerID uuid.UUID) {
	if l == nil {
		return
	}
	l.mu.Lock()
	delete(l.cache, lockCacheKey(ownerType, ownerID))
	l.mu.Unlock()
}

// OwnerLocked: chủ sở hữu có đăng ký và đã quá hạn. paidUntil nil khi chưa được gán mức. Lỗi DB thì không khoá
// (fail-open, có log): sự cố DB không được biến thành khoá toàn bộ đối tác.
func (l *PlatformFeeLock) OwnerLocked(ctx context.Context, ownerType string, ownerID uuid.UUID) (bool, *time.Time) {
	locked, paidUntil, err := l.ownerLocked(ctx, ownerType, ownerID)
	if err != nil {
		log.Printf("[PLATFORM-FEE] tra khoá %s lỗi (cho qua): %v", lockCacheKey(ownerType, ownerID), err)
		return false, nil
	}
	return locked, paidUntil
}

// ownerLocked: như OwnerLocked nhưng trả lỗi DB cho caller tự quyết (fail-open hay fail-closed).
func (l *PlatformFeeLock) ownerLocked(ctx context.Context, ownerType string, ownerID uuid.UUID) (bool, *time.Time, error) {
	if l == nil || ownerID == uuid.Nil {
		return false, nil, nil
	}
	key := lockCacheKey(ownerType, ownerID)
	now := l.now()
	l.mu.Lock()
	entry, ok := l.cache[key]
	l.mu.Unlock()
	if !ok || now.Sub(entry.fetched) > platformFeeLockCacheTTL {
		sub, err := l.repo.GetSubscriptionByOwner(ctx, ownerType, ownerID)
		if err != nil {
			return false, nil, err
		}
		entry = lockCacheEntry{fetched: now}
		if sub != nil {
			pu := sub.PaidUntil
			entry.paidUntil = &pu
		}
		l.mu.Lock()
		if len(l.cache) >= platformFeeLockCacheMax {
			// Middleware tra mọi user đăng nhập: dọn các mục đã hết hạn để bộ nhớ không phình mãi.
			for k, e := range l.cache {
				if now.Sub(e.fetched) > platformFeeLockCacheTTL {
					delete(l.cache, k)
				}
			}
		}
		l.cache[key] = entry
		l.mu.Unlock()
	}
	if entry.paidUntil == nil {
		return false, nil, nil
	}
	return !now.Before(*entry.paidUntil), entry.paidUntil, nil
}

func (l *PlatformFeeLock) teacherLocked(ctx context.Context, id *uuid.UUID) bool {
	if id == nil {
		return false
	}
	locked, _ := l.OwnerLocked(ctx, model.PlatformFeeTargetTeacher, *id)
	return locked
}

// OrgLocked: tổ chức có đăng ký phí sàn và đã quá hạn.
func (l *PlatformFeeLock) OrgLocked(ctx context.Context, orgID uuid.UUID) bool {
	if l == nil {
		return false
	}
	locked, _ := l.OwnerLocked(ctx, model.PlatformFeeTargetOrg, orgID)
	return locked
}

// CourseLocked: khoá thuộc tổ chức -> tổ chức bị khoá; khoá cá nhân -> giảng viên chủ khoá bị khoá.
func (l *PlatformFeeLock) CourseLocked(ctx context.Context, courseID uuid.UUID) bool {
	if l == nil {
		return false
	}
	owner, err := l.repo.CourseOwner(ctx, courseID)
	if err != nil {
		log.Printf("[PLATFORM-FEE] tra chủ khoá %s lỗi (cho qua): %v", courseID, err)
		return false
	}
	if owner.OrganizationID != nil {
		return l.OrgLocked(ctx, *owner.OrganizationID)
	}
	return l.teacherLocked(ctx, owner.InstructorID)
}

// ClassLocked: lớp thuộc tổ chức -> tổ chức bị khoá; lớp cá nhân -> giảng viên chính bị khoá.
func (l *PlatformFeeLock) ClassLocked(ctx context.Context, classID uuid.UUID) bool {
	if l == nil {
		return false
	}
	owner, err := l.repo.ClassOwner(ctx, classID)
	if err != nil {
		log.Printf("[PLATFORM-FEE] tra chủ lớp %s lỗi (cho qua): %v", classID, err)
		return false
	}
	if owner.OrganizationID != nil {
		locked, _ := l.OwnerLocked(ctx, model.PlatformFeeTargetOrg, *owner.OrganizationID)
		return locked
	}
	return l.teacherLocked(ctx, owner.TeacherID)
}

// ClassLockedStrict: như ClassLocked nhưng lỗi DB trả lỗi thay vì "chưa khoá" (fail-closed). Dùng cho thao tác GHI cần chắc
// chắn lớp không khoá (vd duyệt đơn nghỉ của giảng viên); các đường khác giữ ClassLocked fail-open.
func (l *PlatformFeeLock) ClassLockedStrict(ctx context.Context, classID uuid.UUID) (bool, error) {
	if l == nil {
		return false, nil
	}
	owner, err := l.repo.ClassOwner(ctx, classID)
	if err != nil {
		return false, err
	}
	if owner.OrganizationID != nil {
		locked, _, err := l.ownerLocked(ctx, model.PlatformFeeTargetOrg, *owner.OrganizationID)
		return locked, err
	}
	if owner.TeacherID == nil {
		return false, nil
	}
	locked, _, err := l.ownerLocked(ctx, model.PlatformFeeTargetTeacher, *owner.TeacherID)
	return locked, err
}

// OrgClassLocked: lớp thuộc tổ chức và tổ chức đó đang hết hạn phí sàn (lớp cá nhân luôn false). Dùng cho đường đọc của
// người dạy lớp tổ chức (tổ chức hết hạn chỉ đọc, 04/12/2026).
func (l *PlatformFeeLock) OrgClassLocked(ctx context.Context, classID uuid.UUID) bool {
	if l == nil {
		return false
	}
	owner, err := l.repo.ClassOwner(ctx, classID)
	if err != nil || owner.OrganizationID == nil {
		return false
	}
	locked, _ := l.OwnerLocked(ctx, model.PlatformFeeTargetOrg, *owner.OrganizationID)
	return locked
}

// SessionLocked: lớp của phiên live bị khoá.
func (l *PlatformFeeLock) SessionLocked(ctx context.Context, sessionID uuid.UUID) bool {
	if l == nil {
		return false
	}
	classID, err := l.repo.LivestreamClass(ctx, sessionID)
	if err != nil {
		log.Printf("[PLATFORM-FEE] tra lớp của phiên %s lỗi (cho qua): %v", sessionID, err)
		return false
	}
	return classID != nil && l.ClassLocked(ctx, *classID)
}

// TeacherLocked: đăng ký TEACHER của user đã hết hạn.
func (l *PlatformFeeLock) TeacherLocked(ctx context.Context, userID uuid.UUID) bool {
	if l == nil {
		return false
	}
	return l.teacherLocked(ctx, &userID)
}

// LearnerCourseLocked — xem PartnerGate.
func (l *PlatformFeeLock) LearnerCourseLocked(ctx context.Context, userID, courseID uuid.UUID) bool {
	if l == nil {
		return false
	}
	if l.CourseLocked(ctx, courseID) {
		return true
	}
	if userID == uuid.Nil {
		return false
	}
	via, err := l.repo.StudentInLockedOrgClassOfCourse(ctx, userID, courseID)
	if err != nil {
		log.Printf("[PLATFORM-FEE] tra lớp trung tâm của học viên %s lỗi (cho qua): %v", userID, err)
		return false
	}
	return via
}

// AssignmentLocked: lớp của bài tập bị khoá.
func (l *PlatformFeeLock) AssignmentLocked(ctx context.Context, assignmentID uuid.UUID) bool {
	if l == nil {
		return false
	}
	classID, err := l.repo.AssignmentClass(ctx, assignmentID)
	if err != nil {
		log.Printf("[PLATFORM-FEE] tra lớp của bài tập %s lỗi (cho qua): %v", assignmentID, err)
		return false
	}
	if classID == nil {
		return false
	}
	return l.ClassLocked(ctx, *classID)
}

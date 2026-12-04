package service

// Cổng phí sàn cho các hàm tự do của package (luật khoá bài, quyền lớp, quyền sửa khoá, đường bán khoá), vốn không
// gắn với một service để nối setter. Bản dùng chung nối MỘT lần lúc khởi động (SetCourseSalesPartnerGate); test (và
// bất kỳ nơi nào cần) gắn cổng riêng vào context bằng WithPartnerGate, nên test không phải sửa biến gói và chạy song
// song được.

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
)

type partnerGateCtxKey struct{}

type partnerGateHolder struct{ gate PartnerGate }

var defaultPartnerGate atomic.Pointer[partnerGateHolder]

// SetCourseSalesPartnerGate nối cổng phí sàn dùng chung (gọi một lần lúc khởi động). nil = không chặn.
func SetCourseSalesPartnerGate(g PartnerGate) { defaultPartnerGate.Store(&partnerGateHolder{gate: g}) }

// WithPartnerGate gắn cổng phí sàn vào context (ưu tiên hơn cổng dùng chung).
func WithPartnerGate(ctx context.Context, g PartnerGate) context.Context {
	return context.WithValue(ctx, partnerGateCtxKey{}, &partnerGateHolder{gate: g})
}

func activePartnerGate(ctx context.Context) PartnerGate {
	if ctx != nil {
		if h, ok := ctx.Value(partnerGateCtxKey{}).(*partnerGateHolder); ok {
			return h.gate
		}
	}
	if h := defaultPartnerGate.Load(); h != nil {
		return h.gate
	}
	return nil
}

// ErrPartnerFeeExpiredManage — giảng viên / nhân sự thao tác quản lý trên lớp hoặc khoá của đối tác đang hết hạn phí
// sàn (vd đã đổi vai hoặc rời ngữ cảnh tổ chức nên middleware không chặn). Cùng mã với middleware để web chuyển về
// trang Phí sàn.
var ErrPartnerFeeExpiredManage = apperr.ForbiddenCode("PLATFORM_FEE_EXPIRED",
	"Phí sàn đã hết hạn nên lớp / khoá học này tạm khoá. Vui lòng thanh toán phí sàn để tiếp tục.")

// IsPlatformFeeLockError: lỗi khoá phí sàn (học viên hoặc người quản lý), để handler trả 403 đúng mã.
func IsPlatformFeeLockError(err error) bool {
	return errors.Is(err, ErrPartnerLocked) || errors.Is(err, ErrPartnerFeeExpiredManage)
}

// ensureCoursePartnerActive: khoá của giảng viên đang hết hạn phí sàn không bán / ghi danh mới được.
func ensureCoursePartnerActive(ctx context.Context, courseID uuid.UUID) error {
	if g := activePartnerGate(ctx); g != nil && g.CourseLocked(ctx, courseID) {
		return ErrPartnerLocked
	}
	return nil
}

// ensureLearnerCourseActive: học viên học khoá này bị chặn (chủ khoá hết hạn, hoặc học qua lớp của trung tâm hết hạn).
func ensureLearnerCourseActive(ctx context.Context, userID, courseID uuid.UUID) error {
	if g := activePartnerGate(ctx); g != nil && g.LearnerCourseLocked(ctx, userID, courseID) {
		return ErrPartnerLocked
	}
	return nil
}

// ensureClassPartnerActive: lớp của đối tác đang hết hạn -> lỗi `locked` (học viên: ErrPartnerLocked; người quản lý:
// ErrPartnerFeeExpiredManage). Không phụ thuộc vai / tổ chức trong token.
func ensureClassPartnerActive(ctx context.Context, classID uuid.UUID, locked error) error {
	if g := activePartnerGate(ctx); g != nil && g.ClassLocked(ctx, classID) {
		return locked
	}
	return nil
}

// classPartnerLocked: lớp của đối tác đang hết hạn.
func classPartnerLocked(ctx context.Context, classID uuid.UUID) bool {
	g := activePartnerGate(ctx)
	return g != nil && g.ClassLocked(ctx, classID)
}

// orgFeeGate: phần mở rộng của cổng phí sàn cho tài nguyên thuộc tổ chức (PlatformFeeLock có; cổng giả trong test không bắt
// buộc). Cổng không cài thì coi như không khoá.
type orgFeeGate interface {
	OrgLocked(ctx context.Context, orgID uuid.UUID) bool
}

// orgFeeLocked: tổ chức orgID đang hết hạn phí sàn.
func orgFeeLocked(ctx context.Context, orgID uuid.UUID) bool {
	g, ok := activePartnerGate(ctx).(orgFeeGate)
	return ok && g.OrgLocked(ctx, orgID)
}

// ensureInstructorPartnerActive: thao tác SỬA khoá của giảng viên đang hết hạn (dù đang ở vai nào) bị chặn.
func ensureInstructorPartnerActive(ctx context.Context, instructorID uuid.UUID) error {
	if g := activePartnerGate(ctx); g != nil && g.TeacherLocked(ctx, instructorID) {
		return ErrPartnerFeeExpiredManage
	}
	return nil
}

package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
)

// ORG-2.2 Hồ sơ học viên của tổ chức: tổng quan (lớp + chỉ số + cảnh báo, khoá, phụ huynh, học phí). Chỉ dữ liệu phát sinh
// trong tổ chức: lớp / khoá / đơn hàng của tổ chức; không có lớp cá nhân của giảng viên, lớp / khoá của tổ chức khác, hay chuỗi
// ngày học (hoạt động toàn nền tảng). Các tab chi tiết (bài tập, điểm danh, điểm, tiến độ, đánh giá AI) là route
// /organizations/:id/student-insights/:studentId/... dùng lại StudentInsightService với phạm vi tổ chức.

// orgFeeRowLimit: số mục đơn hàng tối đa trả về (mới nhất trước).
const orgFeeRowLimit = 200

// studentInOrg: học viên thuộc danh bạ của tổ chức (vai ORG_STUDENT / học lớp / ghi danh khoá) và chưa bị xoá. joinedAt = sớm nhất.
func (o *OrgStudentService) studentInOrg(ctx context.Context, orgID, studentID uuid.UUID, courseSQL string) (isMember bool, joinedAt time.Time, err error) {
	var row struct {
		IsMember bool
		JoinedAt time.Time
		Found    bool
	}
	if err = o.db.WithContext(ctx).Raw(`WITH `+fmt.Sprintf(orgStudentIDsCTE, courseSQL)+`
 SELECT TRUE AS found, (members.student_id IS NOT NULL) AS is_member, LEAST(members.joined_at, cls.joined_at, crs.joined_at) AS joined_at
 FROM ids JOIN users u ON u.id = ids.student_id AND u.deleted_at IS NULL
 LEFT JOIN members ON members.student_id = ids.student_id LEFT JOIN cls ON cls.student_id = ids.student_id
 LEFT JOIN crs ON crs.student_id = ids.student_id WHERE ids.student_id = @student`,
		map[string]interface{}{"org": orgID, "student": studentID}).Scan(&row).Error; err != nil {
		return false, time.Time{}, fmt.Errorf("check org student: %w", err)
	}
	if !row.Found {
		return false, time.Time{}, errOrgStudentNotFound
	}
	return row.IsMember, row.JoinedAt, nil
}

// GetProfile: GET /organizations/:organization_id/students/:studentId. Học viên ngoài danh bạ của tổ chức -> 404.
// Quyền: đọc học viên (orgInsightReadPerms) -> lớp, chỉ số, cảnh báo, khoá, phụ huynh; học phí (orgFeesPerms) -> khối học phí.
// Người chỉ có quyền học phí (vd kế toán: ORG_FINANCE_VIEW) nhận thông tin nhận diện + học phí (fees_only = true), không có
// lớp / điểm / điểm danh / khoá / phụ huynh. Không có quyền nào -> ErrOrgStudentForbidden.
func (o *OrgStudentService) GetProfile(ctx context.Context, actorID, orgID, studentID uuid.UUID) (*dto.OrgStudentProfileDTO, error) {
	canRead, err := orgAllows(ctx, o.insight.classRepo, o.insight.authz, actorID, &orgID, orgInsightReadPerms...)
	if err != nil {
		return nil, err
	}
	canFees, err := orgAllows(ctx, o.insight.classRepo, o.insight.authz, actorID, &orgID, orgFeesPerms...)
	if err != nil {
		return nil, err
	}
	if !canRead && !canFees {
		return nil, ErrOrgStudentForbidden
	}
	courseSQL, err := o.orgCourseIDsSQL(ctx)
	if err != nil {
		return nil, err
	}
	isMember, joinedAt, err := o.studentInOrg(ctx, orgID, studentID, courseSQL)
	if err != nil {
		return nil, err
	}
	student, err := o.insight.profileStudent(ctx, studentID)
	if err != nil {
		return nil, errOrgStudentNotFound
	}
	out := &dto.OrgStudentProfileDTO{Student: student, IsMember: isMember, JoinedAt: joinedAt, FeesOnly: !canRead,
		Classes: []dto.StudentProfileClassDTO{}, Courses: []dto.OrgStudentCourseDTO{}, Parents: []dto.InsightParentDTO{}}
	if canRead {
		if err := o.fillLearning(ctx, actorID, orgID, studentID, courseSQL, out); err != nil {
			return nil, err
		}
	}
	if canFees {
		if out.Fees, err = o.orgFees(ctx, orgID, studentID, courseSQL); err != nil {
			return nil, err
		}
		out.FeesVisible = true
	}
	return out, nil
}

// fillLearning: phần học tập của hồ sơ (lớp + chỉ số + cảnh báo, khoá của tổ chức, phụ huynh) cho người có quyền đọc học viên.
func (o *OrgStudentService) fillLearning(ctx context.Context, actorID, orgID, studentID uuid.UUID, courseSQL string, out *dto.OrgStudentProfileDTO) error {
	// Lớp + chỉ số + cảnh báo: dùng lại hồ sơ của giảng viên với phạm vi tổ chức. Chưa học lớp nào của tổ chức -> rỗng.
	scoped := WithInsightOrgScope(ctx, orgID)
	overview, err := o.insight.GetStudentProfile(scoped, actorID, studentID, nil)
	switch {
	case err == nil:
		out.Classes = overview.Classes
	case errors.Is(err, errInsightStudentNotFound):
	default:
		return err
	}
	if err := o.db.WithContext(ctx).Raw(`SELECT e.course_id, co.title AS course_title, e.progress_percentage::float8 AS progress_percentage,
  e.completed_lessons, e.total_lessons, e.enrolled_at, e.last_accessed_at, e.completed_at
 FROM enrollments e JOIN courses co ON co.id = e.course_id
 WHERE e.user_id = @student AND e.deleted_at IS NULL AND e.course_id IN (`+courseSQL+`) ORDER BY e.enrolled_at`,
		map[string]interface{}{"org": orgID, "student": studentID}).Scan(&out.Courses).Error; err != nil {
		return fmt.Errorf("load org courses: %w", err)
	}
	// Phụ huynh: liên kết phụ huynh - học viên là của toàn nền tảng (không gắn tổ chức), hiện cho người đọc được học viên.
	parents, err := o.insight.parentsOf(ctx, []uuid.UUID{studentID})
	if err != nil {
		return err
	}
	if p := parents[studentID]; p != nil {
		out.Parents = p
	}
	out.HasParent = len(out.Parents) > 0
	return nil
}

// orgFees: đơn hàng của học viên có mục thuộc tổ chức (lớp của tổ chức, hoặc khoá của tổ chức). Chỉ các mục đó được trả về và
// cộng vào Amount; mục khác của cùng đơn (khoá của giảng viên cá nhân, tổ chức khác) không lộ.
func (o *OrgStudentService) orgFees(ctx context.Context, orgID, studentID uuid.UUID, courseSQL string) (*dto.OrgStudentFeesDTO, error) {
	var rows []struct {
		OrderID     uuid.UUID
		OrderNumber string
		Status      string
		Currency    string
		PaidAt      *time.Time
		CreatedAt   time.Time
		CourseID    uuid.UUID
		CourseTitle string
		ClassID     *uuid.UUID
		ClassName   *string
		FinalPrice  float64
	}
	if err := o.db.WithContext(ctx).Raw(`SELECT o.id AS order_id, o.order_number, o.status, o.currency, o.paid_at, o.created_at,
  oi.course_id, co.title AS course_title, oi.class_id, cl.name AS class_name, oi.final_price::float8 AS final_price
 FROM orders o JOIN order_items oi ON oi.order_id = o.id JOIN courses co ON co.id = oi.course_id
 LEFT JOIN classes cl ON cl.id = oi.class_id
 WHERE o.user_id = @student
  AND (oi.class_id IN (SELECT c.id FROM classes c WHERE c.organization_id = @org) OR oi.course_id IN (`+courseSQL+`))
 ORDER BY o.created_at DESC, o.id, oi.id LIMIT @limit`,
		map[string]interface{}{"org": orgID, "student": studentID, "limit": orgFeeRowLimit}).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("load org fees: %w", err)
	}
	out := &dto.OrgStudentFeesDTO{Orders: []dto.OrgStudentOrderDTO{}}
	idx := map[uuid.UUID]int{}
	for _, r := range rows {
		i, ok := idx[r.OrderID]
		if !ok {
			i = len(out.Orders)
			idx[r.OrderID] = i
			out.Orders = append(out.Orders, dto.OrgStudentOrderDTO{ID: r.OrderID, OrderNumber: r.OrderNumber, Status: r.Status,
				Currency: r.Currency, PaidAt: r.PaidAt, CreatedAt: r.CreatedAt, Items: []dto.OrgStudentFeeItemDTO{}})
		}
		out.Orders[i].Amount += r.FinalPrice
		out.Orders[i].Items = append(out.Orders[i].Items, dto.OrgStudentFeeItemDTO{CourseID: r.CourseID, CourseTitle: r.CourseTitle,
			ClassID: r.ClassID, ClassName: r.ClassName, FinalPrice: r.FinalPrice})
	}
	for _, ord := range out.Orders {
		if ord.Status == "completed" {
			out.TotalPaid += ord.Amount
		}
	}
	return out, nil
}

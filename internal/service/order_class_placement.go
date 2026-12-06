package service

// Kết quả xếp lớp của đơn cho trang "thanh toán thành công" (GET /orders/:id): mỗi mục đơn cho biết học viên đang ở lớp nào, có
// phải lớp đã chọn không, và buổi học đầu tiên sắp tới. Chỉ tính cho đơn đã hoàn tất; đơn chưa hoàn tất giữ nguyên class_id/class_name
// là lớp đã chọn và không có class_placement.

import (
	"context"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// Giá trị OrderItemResponse.class_placement.
const (
	ClassPlacementAssigned   = "assigned"   // đang ở đúng lớp đã chọn (hoặc không chọn lớp và đã được giáo viên xếp)
	ClassPlacementReassigned = "reassigned" // lớp đã chọn không nhận được, đã xếp sang lớp khác của khoá
	ClassPlacementPending    = "pending"    // chưa có lớp: chờ giáo viên xếp
)

// DescribeOrderPlacements điền class_id/class_name/class_placement/first_session_at cho items (cùng thứ tự với order.Items đã dựng
// từ `items`). Lỗi đọc dữ liệu lớp chỉ được trả về cho caller log: đơn vẫn hiển thị được, các trường mới để null.
func (s *ClassSelectionService) DescribeOrderPlacements(ctx context.Context, order *model.Order, items []model.OrderItem, out []dto.OrderItemResponse) error {
	if order.Status != "completed" || len(items) != len(out) {
		return nil
	}
	now := s.now().In(vnZone)
	actual := make([]*model.Class, len(items)) // lớp học viên đang ở, theo chỉ số mục
	var classIDs []uuid.UUID
	for i, it := range items {
		members, err := s.repo.MemberClassesInCourse(ctx, order.UserID, it.CourseID)
		if err != nil {
			return err
		}
		if len(members) > 0 {
			actual[i] = &members[0]
			classIDs = append(classIDs, members[0].ID)
			continue
		}
		// Chưa có lớp: "pending" khi mục có chọn lớp hoặc khoá là khoá theo lớp; khoá tự học không chọn lớp thì không có trạng thái.
		takes := it.ClassID != nil
		if !takes {
			var err error
			if takes, err = s.TakesClasses(ctx, it.CourseID); err != nil {
				return err
			}
		}
		if takes {
			pending := ClassPlacementPending
			out[i].ClassPlacement = &pending
		}
	}
	next, err := s.repo.NextSessions(ctx, classIDs, now.Format(dateLayout), now.Format("15:04"))
	if err != nil {
		return err
	}
	schedules, err := s.repo.ActiveSchedules(ctx, classIDs)
	if err != nil {
		return err
	}
	schedulesBy := map[uuid.UUID][]model.ClassSchedule{}
	for _, sc := range schedules {
		schedulesBy[sc.ClassID] = append(schedulesBy[sc.ClassID], sc)
	}
	for i, it := range items {
		class := actual[i]
		if class == nil {
			continue
		}
		// "reassigned" = lớp hiện tại khác lớp đã chọn, nên cũng hiện khi giáo viên đổi lớp cho học viên sau đó (chấp nhận, không tách nguyên nhân).
		placement := ClassPlacementAssigned
		if it.ClassID != nil && *it.ClassID != class.ID {
			placement = ClassPlacementReassigned
		}
		out[i].ClassID, out[i].ClassName, out[i].ClassPlacement = &class.ID, &class.Name, &placement
		if se, ok := next[class.ID]; ok {
			if at, err := se.StartTime.On(se.Date, vnZone); err == nil {
				out[i].FirstSessionAt = &at
			}
		} else if n := nextSessionFromSchedules(class, schedulesBy[class.ID], now); n != nil {
			if day, err := time.Parse(dateLayout, n.Date); err == nil {
				if at, err := model.TimeOfDay(n.StartTime).On(day, vnZone); err == nil {
					out[i].FirstSessionAt = &at
				}
			}
		}
	}
	return nil
}

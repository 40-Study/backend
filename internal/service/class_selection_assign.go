package service

// Xếp học viên vào lớp đã chọn SAU khi ghi danh khoá + thông báo (contract mục Backend 4-6). Nguyên tắc: thanh toán không bao
// giờ hỏng vì lớp. Lỗi lớp (đầy, đóng, sai khoá, DB) để học viên ở trong khoá chưa có lớp, được LOG kèm mã đơn và báo cho học
// viên + giáo viên, không bao giờ im lặng. Chạy được nhiều lần (reconcile gọi lại): đã là thành viên thì bỏ qua, mỗi thông báo
// gắn (kind, order_id, course_id) nên không gửi lặp.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// Loại thông báo (khoá data.kind) của luồng chọn lớp. Dùng chung notification_type "course_update".
const (
	classNoticePlaced    = "class_placed"
	classNoticeFull      = "class_full"
	classNoticeNoPick    = "class_no_pick"
	classNoticeNeedsPlan = "class_needs_placement"
)

type placeOutcome int

const (
	placedNow placeOutcome = iota
	alreadyMember
	classFull
	classClosed
	placeFailed
)

// AssignOrderClasses: gọi SAU KHI đơn đã commit (mọi đường hoàn tất: trả tiền, 0đ, đối soát). Không trả lỗi, không panic ra ngoài.
func (s *ClassSelectionService) AssignOrderClasses(ctx context.Context, userID, orderID uuid.UUID, items []model.OrderItem) {
	ctx = context.WithoutCancel(ctx) // request client bỏ giữa chừng không được cắt ngang việc xếp lớp của đơn đã trả
	for _, it := range items {
		s.assign(ctx, userID, it.CourseID, it.ClassID, orderID)
	}
}

// AssignAfterEnroll: như trên cho ghi danh khoá miễn phí (không có đơn). classID nil = học viên không chọn lớp.
func (s *ClassSelectionService) AssignAfterEnroll(ctx context.Context, userID, courseID uuid.UUID, classID *uuid.UUID) {
	s.assign(context.WithoutCancel(ctx), userID, courseID, classID, uuid.Nil)
}

func (s *ClassSelectionService) assign(ctx context.Context, userID, courseID uuid.UUID, classID *uuid.UUID, orderID uuid.UUID) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[CLASS-SELECTION-ERROR] order=%s user=%s course=%s panic khi xếp lớp: %v", orderID, userID, courseID, r)
		}
	}()
	course, err := s.repo.GetCourseBrief(ctx, courseID)
	if err != nil || course == nil {
		log.Printf("[CLASS-SELECTION-ERROR] order=%s user=%s course=%s không đọc được khoá để xếp lớp: %v", orderID, userID, courseID, err)
		return
	}
	studentName, _ := s.repo.UserDisplayName(ctx, userID)
	if studentName == "" {
		studentName = "Một học viên"
	}

	if classID == nil {
		has, err := s.repo.CourseHasActiveClass(ctx, courseID)
		if err != nil {
			log.Printf("[CLASS-SELECTION-ERROR] order=%s course=%s không kiểm được lớp của khoá: %v", orderID, courseID, err)
			return
		}
		if has {
			s.send(ctx, orderID, classNoticeNoPick, courseID, nil, []uuid.UUID{course.InstructorID}, userID, "Học viên cần xếp lớp",
				fmt.Sprintf("Học viên %s vừa đăng ký khoá %s, cần xếp lớp.", studentName, course.Title))
		}
		return
	}

	class, outcome, err := s.tryPlace(ctx, userID, courseID, *classID)
	className := "đã chọn"
	if class != nil {
		className = class.Name
	}
	switch outcome {
	case placedNow:
		s.sendPlaced(ctx, orderID, userID, course, class)
	case alreadyMember:
		// chạy lại / đã được xếp tay: không thông báo lần nữa
	default:
		log.Printf("[CLASS-SELECTION-WARN] order=%s user=%s course=%s class=%s không xếp được vào lớp (outcome=%d): %v", orderID, userID, courseID, classID, outcome, err)
		studentMsg := fmt.Sprintf("Lớp %s đã đủ chỗ, giáo viên sẽ xếp lớp cho bạn.", className)
		staffMsg := fmt.Sprintf("Học viên %s đã đăng ký khoá %s nhưng lớp %s đã đầy, cần xếp lớp.", studentName, course.Title, className)
		if outcome != classFull {
			studentMsg = fmt.Sprintf("Lớp %s hiện không nhận thêm học viên, giáo viên sẽ xếp lớp cho bạn.", className)
			staffMsg = fmt.Sprintf("Học viên %s đã đăng ký khoá %s nhưng không xếp được vào lớp %s (lớp đóng hoặc lỗi), cần xếp lớp.", studentName, course.Title, className)
		}
		s.send(ctx, orderID, classNoticeFull, courseID, classID, []uuid.UUID{userID}, uuid.Nil, "Chưa xếp được lớp", studentMsg)
		staff := []uuid.UUID{course.InstructorID}
		if teacherIDs, terr := s.repo.ClassTeacherIDs(ctx, *classID); terr == nil {
			staff = append(staff, teacherIDs...)
		}
		s.send(ctx, orderID, classNoticeNeedsPlan, courseID, classID, staff, userID, "Học viên cần xếp lớp", staffMsg)
	}
}

// tryPlace thử thêm userID vào lớp; classFull/classClosed/placeFailed kèm lỗi gốc để log.
func (s *ClassSelectionService) tryPlace(ctx context.Context, userID, courseID, classID uuid.UUID) (*model.Class, placeOutcome, error) {
	class, err := s.repo.GetClass(ctx, classID)
	if err != nil {
		return nil, placeFailed, err
	}
	if class == nil || class.CourseID == nil || *class.CourseID != courseID {
		return class, classClosed, errors.New("lớp không tồn tại hoặc không thuộc khoá này")
	}
	if class.Status != "active" || isClassEnded(class, s.now()) {
		return class, classClosed, fmt.Errorf("lớp không mở (status=%s)", class.Status)
	}
	member, err := s.classRepo.StudentClassExists(ctx, classID, userID)
	if err != nil {
		return class, placeFailed, err
	}
	if member {
		return class, alreadyMember, nil
	}
	sc := &model.StudentClass{ID: uuid.New(), StudentID: userID, ClassID: classID, Status: "active"}
	switch err := s.classRepo.EnrollStudentWithLock(ctx, sc, class.MaxStudents); {
	case err == nil:
		return class, placedNow, nil
	case errors.Is(err, repository.ErrClassFull):
		return class, classFull, err
	case errors.Is(err, gorm.ErrDuplicatedKey): // đua với một lượt xếp khác: đã là thành viên
		return class, alreadyMember, nil
	default:
		return class, placeFailed, err
	}
}

// NotifyStudentJoinedClass: thông báo "đã được xếp vào lớp" khi giáo viên/tổ chức thêm tay (POST /classes/:id/students).
func (s *ClassSelectionService) NotifyStudentJoinedClass(ctx context.Context, studentID uuid.UUID, class *model.Class) {
	if class == nil || class.CourseID == nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	course, err := s.repo.GetCourseBrief(ctx, *class.CourseID)
	if err != nil || course == nil {
		log.Printf("[CLASS-SELECTION-WARN] class=%s student=%s không đọc được khoá để báo xếp lớp: %v", class.ID, studentID, err)
		return
	}
	s.sendPlaced(ctx, uuid.Nil, studentID, course, class)
}

func (s *ClassSelectionService) sendPlaced(ctx context.Context, orderID, studentID uuid.UUID, course *repository.CourseBrief, class *model.Class) {
	content := fmt.Sprintf("Bạn đã được xếp vào lớp %s của khoá %s.", class.Name, course.Title)
	if line := s.scheduleLine(ctx, class); line != "" {
		content += " " + line
	}
	s.send(ctx, orderID, classNoticePlaced, course.ID, &class.ID, []uuid.UUID{studentID}, uuid.Nil, "Bạn đã được xếp lớp", content)
}

// scheduleLine: câu "Buổi học tiếp theo ..." hoặc "Lịch học ..." của lớp; rỗng khi lớp chưa có lịch.
func (s *ClassSelectionService) scheduleLine(ctx context.Context, class *model.Class) string {
	now := s.now().In(vnZone)
	ids := []uuid.UUID{class.ID}
	schedules, err := s.repo.ActiveSchedules(ctx, ids)
	if err != nil {
		return ""
	}
	sessions, err := s.repo.UpcomingSessions(ctx, ids, now.Format(dateLayout))
	if err != nil {
		return ""
	}
	for _, se := range sessions {
		if !sessionAlreadyStarted(se, now) {
			return fmt.Sprintf("Buổi học tiếp theo: %s, %s-%s.", se.Date.Format("02/01/2006"), se.StartTime, se.EndTime)
		}
	}
	if len(sessions) == 0 {
		if next := nextSessionFromSchedules(class, schedules, now); next != nil {
			return fmt.Sprintf("Buổi học tiếp theo: %s-%s ngày %s.", next.StartTime, next.EndTime, vnDate(next.Date))
		}
	}
	parts := make([]string, 0, len(schedules))
	for _, sc := range schedules {
		parts = append(parts, fmt.Sprintf("%s %s-%s", vnWeekday(sc.DayOfWeek), sc.StartTime, sc.EndTime))
	}
	if len(parts) == 0 {
		return ""
	}
	return "Lịch học: " + strings.Join(parts, "; ") + "."
}

func vnWeekday(dow int) string {
	if dow == 0 {
		return "Chủ nhật"
	}
	return fmt.Sprintf("Thứ %d", dow+1)
}

// vnDate đổi "2006-01-02" sang "02/01/2006" (giữ nguyên chuỗi khi không đúng dạng).
func vnDate(iso string) string {
	if len(iso) != 10 {
		return iso
	}
	return iso[8:10] + "/" + iso[5:7] + "/" + iso[0:4]
}

// send gửi thông báo course_update tới recipients (bỏ trùng, bỏ `skip`, bỏ ai đã nhận cùng (kind, order, course)).
// reference = lớp khi có classID, ngược lại khoá. Lỗi gửi chỉ được log: không bao giờ làm hỏng luồng mua.
func (s *ClassSelectionService) send(ctx context.Context, orderID uuid.UUID, kind string, courseID uuid.UUID, classID *uuid.UUID,
	recipients []uuid.UUID, skip uuid.UUID, title, content string) {
	seen := map[uuid.UUID]bool{}
	var to []uuid.UUID
	for _, id := range recipients {
		if id == uuid.Nil || id == skip || seen[id] {
			continue
		}
		seen[id] = true
		if dup, err := s.repo.NoticeExists(ctx, id, orderID, kind, courseID); err != nil {
			log.Printf("[CLASS-SELECTION-WARN] order=%s kiểm thông báo trùng lỗi: %v", orderID, err)
		} else if dup {
			continue
		}
		to = append(to, id)
	}
	if len(to) == 0 {
		return
	}
	if s.notifier == nil {
		log.Printf("[CLASS-SELECTION-WARN] order=%s course=%s chưa nối notifier, bỏ qua thông báo %q", orderID, courseID, kind)
		return
	}
	refType, refID := "course", courseID
	data := map[string]any{"course_id": courseID, "class_id": nil, "kind": kind}
	if classID != nil {
		refType, refID = "class", *classID
		data["class_id"] = *classID
	}
	if orderID != uuid.Nil {
		data["order_id"] = orderID
	}
	raw, _ := json.Marshal(data)
	err := s.notifier.SendNotification(dto.CreateNotificationDTO{
		Title: title, Content: content, NotificationType: "course_update",
		ReferenceType: &refType, ReferenceID: &refID, UserIDs: to, Data: raw,
	})
	if err != nil {
		log.Printf("[CLASS-SELECTION-WARN] order=%s course=%s gửi thông báo %q lỗi: %v", orderID, courseID, kind, err)
	}
}

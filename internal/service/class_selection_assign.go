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
	"time"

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
	alreadyInOtherClass // đã ở một lớp KHÁC của cùng khoá (giáo viên đã xếp tay): không xếp thêm lớp thứ hai
	classFull
	classClosed
	placeFailed
)

// AssignOrderClasses: gọi SAU KHI đơn đã commit (mọi đường hoàn tất: trả tiền, 0đ, đối soát). Không trả lỗi, không panic ra ngoài.
// Mục nào xong bước xếp lớp (xếp được, hoặc thất bại dứt khoát và đã báo) được đánh dấu order_items.class_assigned_at; mục chưa
// xong (lỗi tạm thời, tiến trình chết) để NULL cho RecoverPending chạy lại. Chạy lại an toàn: mục đã đánh dấu bị bỏ qua.
func (s *ClassSelectionService) AssignOrderClasses(ctx context.Context, userID, orderID uuid.UUID, items []model.OrderItem) {
	ctx = context.WithoutCancel(ctx) // request client bỏ giữa chừng không được cắt ngang việc xếp lớp của đơn đã trả
	var finished []uuid.UUID
	for _, it := range items {
		if it.ClassID != nil && it.ClassAssignedAt != nil {
			continue
		}
		if s.assign(ctx, userID, it.CourseID, it.ClassID, orderID) && it.ClassID != nil && it.ID != uuid.Nil {
			finished = append(finished, it.ID)
		}
	}
	if err := s.repo.MarkOrderItemsClassAssigned(ctx, finished, time.Now()); err != nil {
		// Không đánh dấu được: lần RecoverPending sau chạy lại (idempotent), nên chỉ log.
		log.Printf("[CLASS-SELECTION-WARN] order=%s không ghi được class_assigned_at: %v", orderID, err)
	}
}

// AssignAfterEnroll: như trên cho ghi danh khoá miễn phí (không có đơn). classID nil = học viên không chọn lớp.
func (s *ClassSelectionService) AssignAfterEnroll(ctx context.Context, userID, courseID uuid.UUID, classID *uuid.UUID) {
	s.assign(context.WithoutCancel(ctx), userID, courseID, classID, uuid.Nil)
}

// recoverBatch: số mục tối đa RecoverPending xử lý mỗi lượt (đối soát chạy định kỳ nên phần còn lại để lượt sau).
const recoverBatch = 50

// RecoverOrderClasses chạy lại bước xếp lớp cho một đơn ĐÃ HOÀN TẤT còn mục chưa xong (tiến trình chết giữa commit và xếp
// lớp). Gọi ở đường "đơn đã hoàn tất" của kiểm tra thanh toán nên lần poll sau tự chữa. Không có gì chờ = một truy vấn rỗng.
func (s *ClassSelectionService) RecoverOrderClasses(ctx context.Context, orderID uuid.UUID) {
	s.recoverPending(ctx, orderID, recoverBatch)
}

// RecoverPending: quét đơn hoàn tất có mục chưa xong bước xếp lớp (đối soát gọi mỗi lượt). Trả số đơn đã chạy lại.
func (s *ClassSelectionService) RecoverPending(ctx context.Context) int {
	return s.recoverPending(ctx, uuid.Nil, recoverBatch)
}

func (s *ClassSelectionService) recoverPending(ctx context.Context, orderID uuid.UUID, limit int) (orders int) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[CLASS-SELECTION-ERROR] order=%s panic khi chạy lại xếp lớp: %v", orderID, r)
		}
	}()
	// Chừa recoverGrace sau lúc hoàn tất: lượt xếp lớp ngay sau commit có thể còn đang chạy, chạy chồng sẽ gửi thông báo trùng.
	rows, err := s.repo.PendingClassItems(ctx, orderID, time.Now().Add(-s.recoverGrace), limit)
	if err != nil {
		log.Printf("[CLASS-SELECTION-ERROR] order=%s không đọc được mục chờ xếp lớp: %v", orderID, err)
		return 0
	}
	type group struct {
		user  uuid.UUID
		items []model.OrderItem
	}
	var order []uuid.UUID
	groups := map[uuid.UUID]*group{}
	for _, row := range rows {
		g, ok := groups[row.Item.OrderID]
		if !ok {
			g = &group{user: row.UserID}
			groups[row.Item.OrderID] = g
			order = append(order, row.Item.OrderID)
		}
		g.items = append(g.items, row.Item)
	}
	for _, id := range order {
		log.Printf("[CLASS-SELECTION-INFO] order=%s chạy lại bước xếp lớp (%d mục chưa xong)", id, len(groups[id].items))
		s.AssignOrderClasses(ctx, groups[id].user, id, groups[id].items)
	}
	return len(order)
}

// assign xử lý một mục; trả true khi bước xếp lớp của mục XONG (không cần chạy lại), false khi chưa xong (lỗi tạm thời, panic).
func (s *ClassSelectionService) assign(ctx context.Context, userID, courseID uuid.UUID, classID *uuid.UUID, orderID uuid.UUID) (done bool) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[CLASS-SELECTION-ERROR] order=%s user=%s course=%s panic khi xếp lớp: %v", orderID, userID, courseID, r)
			done = false
		}
	}()
	course, err := s.repo.GetCourseBrief(ctx, courseID)
	if err != nil || course == nil {
		log.Printf("[CLASS-SELECTION-ERROR] order=%s user=%s course=%s không đọc được khoá để xếp lớp: %v", orderID, userID, courseID, err)
		return false
	}
	studentName, _ := s.repo.UserDisplayName(ctx, userID)
	if studentName == "" {
		studentName = "Một học viên"
	}

	if classID == nil {
		has, err := s.repo.CourseHasActiveClass(ctx, courseID, s.now().In(vnZone).Format(dateLayout))
		if err != nil {
			log.Printf("[CLASS-SELECTION-ERROR] order=%s course=%s không kiểm được lớp của khoá: %v", orderID, courseID, err)
			return false
		}
		if has {
			s.send(ctx, orderID, classNoticeNoPick, courseID, nil, []uuid.UUID{course.InstructorID}, userID, "Học viên cần xếp lớp",
				fmt.Sprintf("Học viên %s vừa đăng ký khoá %s, cần xếp lớp.", studentName, course.Title))
		}
		return true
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
		// chạy lại / đã được xếp tay vào đúng lớp này: không thông báo lần nữa
	case alreadyInOtherClass:
		// giáo viên đã xếp học viên vào lớp khác của khoá: giữ nguyên, không xếp thêm lớp thứ hai (log để không im lặng)
		log.Printf("[CLASS-SELECTION-INFO] order=%s user=%s course=%s class=%s bỏ qua: học viên đã ở một lớp khác của khoá", orderID, userID, courseID, classID)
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
	return true
}

// tryPlace thử thêm userID vào lớp; classFull/classClosed/placeFailed kèm lỗi gốc để log.
// Thứ tự: đã ở lớp này (kể cả lớp đã đóng) -> đã ở lớp khác của khoá -> lớp còn mở -> bật lại dòng cũ -> thêm mới dưới khoá lớp.
func (s *ClassSelectionService) tryPlace(ctx context.Context, userID, courseID, classID uuid.UUID) (*model.Class, placeOutcome, error) {
	class, err := s.repo.GetClass(ctx, classID)
	if err != nil {
		return nil, placeFailed, err
	}
	if class == nil || class.CourseID == nil || *class.CourseID != courseID {
		return class, classClosed, errors.New("lớp không tồn tại hoặc không thuộc khoá này")
	}
	memberOf, err := s.repo.MemberClassesInCourse(ctx, userID, courseID)
	if err != nil {
		return class, placeFailed, err
	}
	for _, m := range memberOf {
		if m.ID == classID {
			return class, alreadyMember, nil
		}
	}
	if len(memberOf) > 0 {
		return class, alreadyInOtherClass, nil
	}
	if class.Status != "active" || isClassEnded(class, s.now()) {
		return class, classClosed, fmt.Errorf("lớp không mở (status=%s)", class.Status)
	}
	// Dòng student_classes cũ (dropped/completed) vẫn chiếm chỗ trong phép đếm và chặn INSERT mới (unique student+class):
	// bật lại thành active thay vì coi như "đã là thành viên" rồi im lặng.
	if reactivated, err := s.repo.ReactivateStudentClass(ctx, classID, userID); err != nil {
		return class, placeFailed, err
	} else if reactivated {
		invalidateUserTimetables(ctx, s.timetableCache, class.OrganizationID, userID)
		return class, placedNow, nil
	}
	sc := &model.StudentClass{ID: uuid.New(), StudentID: userID, ClassID: classID, Status: "active"}
	switch err := s.classRepo.EnrollStudentWithLock(ctx, sc, class.MaxStudents); {
	case err == nil:
		invalidateUserTimetables(ctx, s.timetableCache, class.OrganizationID, userID)
		return class, placedNow, nil
	case errors.Is(err, repository.ErrClassFull):
		return class, classFull, err
	case isStudentInOtherCourseClass(err): // đua với một lượt xếp khác vào lớp thứ hai của khoá
		return class, alreadyInOtherClass, nil
	case errors.Is(err, gorm.ErrDuplicatedKey): // đua với một lượt xếp khác: dòng vừa được tạo (active) hoặc cần bật lại
		if reactivated, rerr := s.repo.ReactivateStudentClass(ctx, classID, userID); rerr != nil {
			return class, placeFailed, rerr
		} else if reactivated {
			invalidateUserTimetables(ctx, s.timetableCache, class.OrganizationID, userID)
			return class, placedNow, nil
		}
		return class, alreadyMember, nil
	default:
		return class, placeFailed, err
	}
}

// NotifyStudentJoinedClass: thông báo "đã được xếp vào lớp" khi giáo viên/tổ chức thêm tay (POST /classes/:id/students).
// Lớp chưa gắn khoá vẫn báo (câu không nhắc khoá).
func (s *ClassSelectionService) NotifyStudentJoinedClass(ctx context.Context, studentID uuid.UUID, class *model.Class) {
	if class == nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	var course *repository.CourseBrief
	if class.CourseID != nil {
		var err error
		if course, err = s.repo.GetCourseBrief(ctx, *class.CourseID); err != nil || course == nil {
			log.Printf("[CLASS-SELECTION-WARN] class=%s student=%s không đọc được khoá để báo xếp lớp: %v", class.ID, studentID, err)
			course = nil // vẫn báo, câu không nhắc khoá
		}
	}
	s.sendPlaced(ctx, uuid.Nil, studentID, course, class)
}

// sendPlaced báo học viên đã vào lớp. course nil = lớp không gắn khoá (hoặc không đọc được khoá): câu không nhắc khoá.
func (s *ClassSelectionService) sendPlaced(ctx context.Context, orderID, studentID uuid.UUID, course *repository.CourseBrief, class *model.Class) {
	content := fmt.Sprintf("Bạn đã được xếp vào lớp %s.", class.Name)
	courseID := uuid.Nil
	if course != nil {
		content = fmt.Sprintf("Bạn đã được xếp vào lớp %s của khoá %s.", class.Name, course.Title)
		courseID = course.ID
	}
	if line := s.scheduleLine(ctx, class); line != "" {
		content += " " + line
	}
	s.send(ctx, orderID, classNoticePlaced, courseID, &class.ID, []uuid.UUID{studentID}, uuid.Nil, "Bạn đã được xếp lớp", content)
}

// scheduleLine: câu "Buổi học tiếp theo ..." hoặc "Lịch học ..." của lớp; rỗng khi lớp chưa có lịch.
func (s *ClassSelectionService) scheduleLine(ctx context.Context, class *model.Class) string {
	now := s.now().In(vnZone)
	ids := []uuid.UUID{class.ID}
	schedules, err := s.repo.ActiveSchedules(ctx, ids)
	if err != nil {
		return ""
	}
	next, err := s.repo.NextSessions(ctx, ids, now.Format(dateLayout), now.Format("15:04"))
	if err != nil {
		return ""
	}
	if se, ok := next[class.ID]; ok {
		return fmt.Sprintf("Buổi học tiếp theo: %s, %s-%s.", se.Date.Format("02/01/2006"), se.StartTime, se.EndTime)
	}
	if n := nextSessionFromSchedules(class, schedules, now); n != nil {
		return fmt.Sprintf("Buổi học tiếp theo: %s-%s ngày %s.", n.StartTime, n.EndTime, vnDate(n.Date))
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
	data := map[string]any{"course_id": nil, "class_id": nil, "kind": kind}
	if courseID != uuid.Nil {
		data["course_id"] = courseID
	}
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

func isStudentInOtherCourseClass(err error) bool {
	var conflict *repository.ErrStudentInOtherCourseClass
	return errors.As(err, &conflict)
}

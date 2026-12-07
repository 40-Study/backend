package service

// Xếp thay thế khi lớp học viên chọn không nhận được nữa lúc xếp lớp (đầy, đóng, đã kết thúc, bị xoá): thử các lớp mở khác của
// CÙNG khoá theo luật OpenClasses, lớp nào xếp được trước thì giữ. Không có lớp nào thì caller giữ hành vi cũ (báo học viên + giáo
// viên, đơn vẫn hoàn tất, học viên ở trong khoá chưa có lớp).

import (
	"context"
	"fmt"
	"log"
	"math"
	"sort"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// Khoá data.kind của thông báo xếp sang lớp khác.
const classNoticeReassigned = "class_reassigned"

// classEnded: lớp đã kết thúc — qua end_date, hoặc (không có end_date) đã có buổi và buổi cuối đã qua, không còn lịch lặp sắp tới.
// Lớp chưa có buổi nào (chưa xếp lịch) chưa coi là kết thúc.
func (s *ClassSelectionService) classEnded(ctx context.Context, class *model.Class) (bool, error) {
	if isClassEnded(class, s.now()) {
		return true, nil
	}
	if class.Status != "active" || class.EndDate != nil || class.StartDate == nil {
		return false, nil
	}
	return s.repo.ClassEndedBySessions(ctx, class.ID, s.now().In(vnZone).Format(dateLayout))
}

// fallbackCandidates: lớp mở của khoá còn chỗ, trừ lớp `exclude`, theo thứ tự thử: start_date sớm nhất (rỗng xếp cuối), rồi nhiều chỗ
// trống nhất (không giới hạn sĩ số = nhiều nhất), rồi tên, rồi id — cố định để hai lượt chạy lại cho cùng kết quả. Dùng đúng luật
// lọc của OpenClasses (status active, chưa kết thúc, không bị khoá phí sàn).
func (s *ClassSelectionService) fallbackCandidates(ctx context.Context, courseID, exclude uuid.UUID) ([]model.Class, error) {
	classes, err := s.repo.ListActiveClasses(ctx, courseID, s.now().In(vnZone).Format(dateLayout))
	if err != nil {
		return nil, err
	}
	var open []model.Class
	var ids []uuid.UUID
	for _, c := range classes {
		if c.ID == exclude || (c.OrganizationID != nil && classPartnerLocked(ctx, c.ID)) {
			continue
		}
		open = append(open, c)
		ids = append(ids, c.ID)
	}
	counts, err := s.repo.StudentCounts(ctx, ids)
	if err != nil {
		return nil, err
	}
	free := func(c model.Class) int {
		if c.MaxStudents == nil {
			return math.MaxInt
		}
		return seatsLeft(*c.MaxStudents, counts[c.ID])
	}
	out := open[:0]
	for _, c := range open {
		if free(c) > 0 {
			out = append(out, c)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		switch {
		case (a.StartDate == nil) != (b.StartDate == nil):
			return a.StartDate != nil
		case a.StartDate != nil && !a.StartDate.Equal(*b.StartDate):
			return a.StartDate.Before(*b.StartDate)
		case free(a) != free(b):
			return free(a) > free(b)
		case a.Name != b.Name:
			return a.Name < b.Name
		}
		return a.ID.String() < b.ID.String()
	})
	return out, nil
}

// placeInFallbackClass xếp học viên vào lớp khác của khoá khi lớp đã chọn (pickedID, tên pickedName) không nhận được. Trả true khi bước xếp lớp
// của mục XONG: đã xếp vào lớp thay thế và đã báo, hoặc học viên đã là thành viên một lớp của khoá (lượt chạy lại / giáo viên xếp
// tay) nên không xếp thêm. Trả false khi không có lớp thay thế nào xếp được: caller báo "chưa xếp được lớp" như cũ.
func (s *ClassSelectionService) placeInFallbackClass(ctx context.Context, userID uuid.UUID, course *repository.CourseBrief, orderID, pickedID uuid.UUID, pickedName string, wasFull bool) bool {
	candidates, err := s.fallbackCandidates(ctx, course.ID, pickedID)
	if err != nil {
		log.Printf("[CLASS-SELECTION-WARN] order=%s user=%s course=%s không liệt kê được lớp thay thế: %v", orderID, userID, course.ID, err)
		return false
	}
	for _, cand := range candidates {
		class, outcome, perr := s.tryPlace(ctx, userID, course.ID, cand.ID)
		switch outcome {
		case placedNow:
			reason := "hiện không nhận thêm học viên"
			if wasFull {
				reason = "đã đủ chỗ"
			}
			content := fmt.Sprintf("Lớp %s %s, bạn được xếp vào lớp %s của khoá %s.", pickedName, reason, class.Name, course.Title)
			if line := s.scheduleLine(ctx, class); line != "" {
				content += " " + line
			}
			s.send(ctx, orderID, classNoticeReassigned, course.ID, &class.ID, []uuid.UUID{userID}, uuid.Nil, "Bạn được xếp sang lớp khác", content)
			log.Printf("[CLASS-SELECTION-INFO] order=%s user=%s course=%s xếp sang lớp thay thế %s", orderID, userID, course.ID, class.ID)
			return true
		case alreadyMember, alreadyInOtherClass:
			return true
		default:
			log.Printf("[CLASS-SELECTION-INFO] order=%s user=%s course=%s lớp thay thế %s không xếp được (outcome=%d): %v", orderID, userID, course.ID, cand.ID, outcome, perr)
		}
	}
	return false
}

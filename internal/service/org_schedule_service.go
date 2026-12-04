package service

// org_schedule_service.go (ORG-1.7): lịch tổng của tổ chức và cảnh báo xung đột khi tạo/sửa buổi. Quyền kiểm ở route
// (RequireOrgAnyPermission); tổ chức lấy từ URL và ép vào mọi truy vấn.

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// maxOrgScheduleDays: trần khoảng ngày của GET /organizations/:id/schedule (cùng trần với /me/timetable).
const maxOrgScheduleDays = maxTimetableSessionDays

var errOrgScheduleRange = apperr.BadRequest("Khoảng ngày không hợp lệ: cần from và to dạng YYYY-MM-DD, to không trước from và tối đa 120 ngày")

// OrgScheduleFilter: bộ lọc hiển thị. Xung đột luôn tính trên TOÀN BỘ lịch của tổ chức trong khoảng, rồi mới giữ lại những xung
// đột có ít nhất một buổi nằm trong kết quả đã lọc (lọc theo giảng viên vẫn thấy phòng bị trùng với giảng viên khác).
type OrgScheduleFilter struct {
	TeacherID, RoomID, BranchID, ClassID *uuid.UUID
}

// orgTeacherSearcher: giảng viên là thành viên ACTIVE của một tổ chức (repository.TeacherRepository có sẵn).
type orgTeacherSearcher interface {
	SearchAssignable(ctx context.Context, orgID *uuid.UUID, keyword string, limit int) ([]model.User, error)
}

type OrgScheduleService struct {
	repo     *repository.OrgScheduleRepository
	teachers orgTeacherSearcher
}

func NewOrgScheduleService(repo *repository.OrgScheduleRepository, teachers orgTeacherSearcher) *OrgScheduleService {
	return &OrgScheduleService{repo: repo, teachers: teachers}
}

// maxOrgTeacherResults: trần số dòng của ô chọn giảng viên của tổ chức.
const maxOrgTeacherResults = 50

// Teachers: giảng viên (vai hệ thống TEACHER) là thành viên active của tổ chức, theo tên, lọc theo keyword. Dùng cho bộ lọc lịch
// tổng và ô chọn người dạy thay; chỉ id và tên, không email.
func (s *OrgScheduleService) Teachers(ctx context.Context, orgID uuid.UUID, keyword string) ([]dto.AssignableTeacherDTO, error) {
	users, err := s.teachers.SearchAssignable(ctx, &orgID, strings.TrimSpace(keyword), maxOrgTeacherResults)
	if err != nil {
		return nil, err
	}
	out := make([]dto.AssignableTeacherDTO, len(users))
	for i, u := range users {
		out[i] = dto.AssignableTeacherDTO{ID: u.ID, UserName: u.UserName, FullName: u.FullName, AvatarURL: u.AvatarURL}
	}
	return out, nil
}

func (s *OrgScheduleService) List(ctx context.Context, orgID uuid.UUID, from, to string, f OrgScheduleFilter) (*dto.OrgScheduleResponseDTO, error) {
	fromT, errFrom := time.Parse("2006-01-02", from)
	toT, errTo := time.Parse("2006-01-02", to)
	if errFrom != nil || errTo != nil || toT.Before(fromT) || toT.Sub(fromT) > maxOrgScheduleDays*24*time.Hour {
		return nil, errOrgScheduleRange
	}
	rows, err := s.repo.SessionsInRange(ctx, orgID, from, to)
	if err != nil {
		return nil, err
	}
	labels, err := s.repo.RoomLabels(ctx, orgID)
	if err != nil {
		return nil, err
	}
	names, err := s.userNames(ctx, rows)
	if err != nil {
		return nil, err
	}

	pairs := detectOrgConflicts(rows)
	inConflict := map[uuid.UUID]bool{}
	entries := make([]dto.OrgScheduleEntryDTO, 0, len(rows))
	kept := map[uuid.UUID]bool{}
	now := time.Now()
	for _, r := range rows {
		if !matchesOrgFilter(r, f, labels) {
			continue
		}
		kept[r.SessionID] = true
		entries = append(entries, orgEntry(r, labels, names, now))
	}
	conflicts := make([]dto.OrgScheduleConflictDTO, 0, len(pairs))
	for _, p := range pairs {
		if !kept[p.a.SessionID] && !kept[p.b.SessionID] {
			continue
		}
		inConflict[p.a.SessionID], inConflict[p.b.SessionID] = true, true
		conflicts = append(conflicts, dto.OrgScheduleConflictDTO{
			Type: p.kind, Date: p.a.Date, ResourceID: p.resourceID, ResourceName: resourceName(p, labels, names),
			Sessions: [2]dto.OrgScheduleConflictSessionDTO{conflictSession(p.a), conflictSession(p.b)},
		})
	}
	for i := range entries {
		entries[i].HasConflict = inConflict[entries[i].SessionID]
	}
	return &dto.OrgScheduleResponseDTO{From: from, To: to, Entries: entries, Conflicts: conflicts}, nil
}

func (s *OrgScheduleService) userNames(ctx context.Context, rows []repository.OrgSessionRow) (map[uuid.UUID]string, error) {
	seen := map[uuid.UUID]bool{}
	var ids []uuid.UUID
	for _, r := range rows {
		if r.TeacherID != nil && !seen[*r.TeacherID] {
			seen[*r.TeacherID] = true
			ids = append(ids, *r.TeacherID)
		}
	}
	return s.repo.UserNames(ctx, ids)
}

func matchesOrgFilter(r repository.OrgSessionRow, f OrgScheduleFilter, labels map[uuid.UUID]repository.RoomLabel) bool {
	if f.TeacherID != nil && (r.TeacherID == nil || *r.TeacherID != *f.TeacherID) {
		return false
	}
	if f.ClassID != nil && r.ClassID != *f.ClassID {
		return false
	}
	if f.RoomID != nil && (r.RoomID == nil || *r.RoomID != *f.RoomID) {
		return false
	}
	if f.BranchID != nil {
		if r.RoomID == nil {
			return false
		}
		if l, ok := labels[*r.RoomID]; !ok || l.BranchID != *f.BranchID {
			return false
		}
	}
	return true
}

func orgEntry(r repository.OrgSessionRow, labels map[uuid.UUID]repository.RoomLabel, names map[uuid.UUID]string, now time.Time) dto.OrgScheduleEntryDTO {
	date, _ := time.Parse("2006-01-02", r.Date)
	e := dto.OrgScheduleEntryDTO{
		SessionID: r.SessionID, ClassID: r.ClassID, ClassName: r.ClassName, DayOfWeek: int(date.Weekday()), Date: r.Date,
		StartTime: r.StartTime, EndTime: r.EndTime, Topic: r.Topic, TeacherID: r.TeacherID, IsSubstitute: r.IsSubstitute, RoomID: r.RoomID,
	}
	// Trạng thái hiển thị suy từ giờ (như mọi nơi khác), không phải cột đã lưu.
	sess := &model.ClassSession{Date: date, StartTime: model.TimeOfDay(r.StartTime), EndTime: model.TimeOfDay(r.EndTime), Status: model.ClassSessionStatus(r.Status)}
	e.Status = string(effectiveSessionStatus(sess, now))
	if r.TeacherID != nil {
		e.TeacherName = names[*r.TeacherID]
	}
	if r.RoomID != nil {
		if l, ok := labels[*r.RoomID]; ok {
			e.Room = l.RoomName + " · " + l.BranchName
			bid := l.BranchID
			e.BranchID, e.BranchName = &bid, l.BranchName
		}
	}
	return e
}

func resourceName(p pairConflict, labels map[uuid.UUID]repository.RoomLabel, names map[uuid.UUID]string) string {
	if p.kind == dto.OrgConflictRoom {
		if l, ok := labels[p.resourceID]; ok {
			return l.RoomName + " · " + l.BranchName
		}
		return "Phòng học"
	}
	if n := names[p.resourceID]; n != "" {
		return n
	}
	return "Giảng viên"
}

// SessionConflictWarnings: xung đột của MỘT buổi vừa tạo/sửa (cùng ngày, trong tổ chức orgID). Lỗi tra cứu chỉ ghi log và
// trả không cảnh báo: cảnh báo là thông tin phụ, không được biến thao tác đã lưu thành lỗi.
func (s *OrgScheduleService) SessionConflictWarnings(ctx context.Context, orgID, sessionID uuid.UUID, date time.Time) []dto.SessionConflictWarningDTO {
	day := date.Format("2006-01-02")
	rows, err := s.repo.SessionsInRange(ctx, orgID, day, day)
	if err != nil {
		log.Printf("[OrgSchedule] KHÔNG tra được xung đột của buổi %s (tổ chức %s): %v", sessionID, orgID, err)
		return nil
	}
	labels, err := s.repo.RoomLabels(ctx, orgID)
	if err != nil {
		log.Printf("[OrgSchedule] KHÔNG tra được phòng của tổ chức %s: %v", orgID, err)
		return nil
	}
	names, err := s.userNames(ctx, rows)
	if err != nil {
		log.Printf("[OrgSchedule] KHÔNG tra được tên giảng viên của tổ chức %s: %v", orgID, err)
		return nil
	}
	var out []dto.SessionConflictWarningDTO
	for _, p := range detectOrgConflicts(rows) {
		other := p.b
		switch sessionID {
		case p.a.SessionID:
		case p.b.SessionID:
			other = p.a
		default:
			continue
		}
		name := resourceName(p, labels, names)
		what := "Giảng viên " + name
		if p.kind == dto.OrgConflictRoom {
			what = "Phòng " + name
		}
		out = append(out, dto.SessionConflictWarningDTO{
			Type: p.kind, ResourceName: name, Other: conflictSession(other),
			Message: fmt.Sprintf("%s đã có buổi của lớp %s lúc %s–%s cùng ngày", what, other.ClassName, other.StartTime, other.EndTime),
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Type < out[j].Type })
	return out
}

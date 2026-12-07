package service

// org_schedule_overview.go (GD1 B1d, ORG-1.7): lịch tổng của tổ chức — buổi chưa huỷ của mọi lớp thuộc tổ chức trong khoảng
// ngày, kèm lớp, giảng viên, phòng và cờ trùng lịch:
//   - trùng giảng viên: buổi khác chưa huỷ trùng giờ có chung giảng viên (người dạy thay của buổi, không có thì giảng viên
//     lớp), xét MỌI tổ chức và lớp cá nhân; buổi của nơi khác chỉ trả id (không lớp, không tổ chức, không giờ);
//   - trùng phòng: buổi khác chưa huỷ trùng giờ có cùng phòng hiệu lực.
// Quyền kiểm ở router (RequireOrgAnyPermission đọc lịch); service chỉ đọc theo orgID trên URL.
// Chỉ gồm buổi đã có trong class_sessions (lịch lặp tuần chưa sinh buổi không có trong lịch tổng).

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// maxOrgScheduleDays: trần khoảng ngày của lịch tổng (gồm cả hai đầu).
const maxOrgScheduleDays = 62

const ErrOrgScheduleRangeCode = "ERR_SCHEDULE_RANGE_INVALID"

var ErrOrgScheduleRange = &apperr.KnownError{Status: http.StatusBadRequest, Code: ErrOrgScheduleRangeCode,
	Message: "Khoảng ngày không hợp lệ: from, to dạng YYYY-MM-DD, from không sau to, tối đa 62 ngày"}

// OrgScheduleStore: phần OrgBranchRepository mà lịch tổng cần.
type OrgScheduleStore interface {
	OrgScheduleSessions(ctx context.Context, orgID uuid.UUID, f repository.OrgScheduleFilter) ([]repository.OrgScheduleRow, error)
	SessionTeachers(ctx context.Context, sessionIDs []uuid.UUID) ([]repository.OrgScheduleTeacher, error)
	TeacherConflicts(ctx context.Context, sessionIDs []uuid.UUID) ([]repository.OrgScheduleTeacherConflict, error)
	RoomConflicts(ctx context.Context, sessionIDs []uuid.UUID) ([]repository.OrgScheduleRoomConflict, error)
	UncoveredApprovedLeaves(ctx context.Context, sessionIDs []uuid.UUID) ([]repository.OrgScheduleLeave, error)
}

type OrgScheduleService struct {
	repo OrgScheduleStore
	now  func() time.Time
}

func NewOrgScheduleService(repo OrgScheduleStore) *OrgScheduleService {
	return &OrgScheduleService{repo: repo, now: time.Now}
}

func (s *OrgScheduleService) Overview(ctx context.Context, orgID uuid.UUID, q dto.OrgScheduleQuery) (*dto.OrgScheduleResponseDTO, error) {
	from, errFrom := time.Parse("2006-01-02", q.From)
	to, errTo := time.Parse("2006-01-02", q.To)
	if errFrom != nil || errTo != nil || to.Before(from) || to.Sub(from) >= maxOrgScheduleDays*24*time.Hour {
		return nil, ErrOrgScheduleRange
	}
	f := repository.OrgScheduleFilter{From: q.From, To: q.To, BranchID: q.BranchID, RoomID: q.RoomID, TeacherID: q.TeacherID}
	rows, err := s.repo.OrgScheduleSessions(ctx, orgID, f)
	if err != nil {
		return nil, err
	}
	out := &dto.OrgScheduleResponseDTO{From: q.From, To: q.To, Entries: make([]dto.OrgScheduleEntryDTO, 0, len(rows))}
	if len(rows) == 0 {
		return out, nil
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.SessionID
	}
	teachers, err := s.repo.SessionTeachers(ctx, ids)
	if err != nil {
		return nil, err
	}
	tConf, err := s.repo.TeacherConflicts(ctx, ids)
	if err != nil {
		return nil, err
	}
	rConf, err := s.repo.RoomConflicts(ctx, ids)
	if err != nil {
		return nil, err
	}

	leaves, err := s.repo.UncoveredApprovedLeaves(ctx, ids)
	if err != nil {
		return nil, err
	}
	type sessionTeacher struct{ session, teacher uuid.UUID }
	onLeave := map[sessionTeacher]bool{}
	for _, l := range leaves {
		onLeave[sessionTeacher{l.SessionID, l.TeacherID}] = true
	}

	teachersOf := map[uuid.UUID][]dto.OrgScheduleTeacherDTO{}
	absentSession := map[uuid.UUID]bool{}
	for _, t := range teachers {
		absent := onLeave[sessionTeacher{t.SessionID, t.TeacherID}]
		absentSession[t.SessionID] = absentSession[t.SessionID] || absent
		teachersOf[t.SessionID] = append(teachersOf[t.SessionID], dto.OrgScheduleTeacherDTO{ID: t.TeacherID, Name: t.Name, Role: t.Role, Absent: absent})
	}
	type key struct{ session, teacher uuid.UUID }
	teacherConf := map[key]*dto.OrgScheduleTeacherConflictDTO{}
	teacherOrder := map[uuid.UUID][]uuid.UUID{}
	for _, c := range tConf {
		k := key{c.SessionID, c.TeacherID}
		e := teacherConf[k]
		if e == nil {
			e = &dto.OrgScheduleTeacherConflictDTO{TeacherID: c.TeacherID, SessionIDs: []uuid.UUID{}, OtherOrgSessionIDs: []uuid.UUID{}}
			teacherConf[k] = e
			teacherOrder[c.SessionID] = append(teacherOrder[c.SessionID], c.TeacherID)
		}
		if c.OtherOrgID != nil && *c.OtherOrgID == orgID {
			e.SessionIDs = appendUniqueID(e.SessionIDs, c.OtherID)
		} else {
			e.OtherOrgSessionIDs = appendUniqueID(e.OtherOrgSessionIDs, c.OtherID)
		}
	}
	roomConf := map[uuid.UUID][]uuid.UUID{}
	for _, c := range rConf {
		// Phòng thuộc một tổ chức nên buổi trùng phòng luôn của chính tổ chức; dữ liệu lệch (lớp nơi khác giữ phòng này) không
		// được lộ ra.
		if c.OtherOrgID != nil && *c.OtherOrgID == orgID {
			roomConf[c.SessionID] = appendUniqueID(roomConf[c.SessionID], c.OtherID)
		}
	}

	now := s.now()
	for _, r := range rows {
		e := dto.OrgScheduleEntryDTO{
			SessionID: r.SessionID, ClassID: r.ClassID, ClassName: r.ClassName, CourseName: r.CourseName,
			SessionNumber: r.SessionNumber, Date: r.Date.Format("2006-01-02"), DayOfWeek: int(r.Date.Weekday()),
			StartTime: r.StartTime, EndTime: r.EndTime, Topic: r.Topic, SubstituteTeacherID: r.SubstituteTeacherID,
			Teachers: teachersOf[r.SessionID], TeacherAbsent: absentSession[r.SessionID],
			Conflicts: dto.OrgScheduleConflictsDTO{Room: roomConf[r.SessionID], Teacher: []dto.OrgScheduleTeacherConflictDTO{}},
		}
		e.Status = string(effectiveSessionStatus(&model.ClassSession{
			Date: r.Date, StartTime: model.TimeOfDay(r.StartTime), EndTime: model.TimeOfDay(r.EndTime),
			Status: model.ClassSessionStatus(r.Status),
		}, now))
		if e.Teachers == nil {
			e.Teachers = []dto.OrgScheduleTeacherDTO{}
		}
		if e.Conflicts.Room == nil {
			e.Conflicts.Room = []uuid.UUID{}
		}
		if r.RoomID != nil {
			room := &dto.OrgScheduleRoomDTO{ID: *r.RoomID, Capacity: r.RoomCapacity, BranchID: r.BranchID, BranchName: r.BranchName,
				Source: "class", Deleted: r.RoomDeleted}
			if r.RoomName != nil {
				room.Name = *r.RoomName
			}
			if r.SessionRoomID != nil {
				room.Source = "session"
			}
			e.Room = room
		}
		for _, tid := range teacherOrder[r.SessionID] {
			e.Conflicts.Teacher = append(e.Conflicts.Teacher, *teacherConf[key{r.SessionID, tid}])
		}
		e.HasConflict = len(e.Conflicts.Room) > 0 || len(e.Conflicts.Teacher) > 0
		if e.HasConflict {
			out.ConflictCount++
		}
		out.Entries = append(out.Entries, e)
	}
	return out, nil
}

func appendUniqueID(list []uuid.UUID, id uuid.UUID) []uuid.UUID {
	for _, x := range list {
		if x == id {
			return list
		}
	}
	return append(list, id)
}

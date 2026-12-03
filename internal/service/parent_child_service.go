package service

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

// ParentChildServiceInterface: các route CHỈ ĐỌC mới của phụ huynh (QA Discord #7, #10-#12, #14). Tách khỏi
// ParentDashboardService để file không phình quá lớn; dùng chung verifyParentChildRelation nên mã lỗi khớp các route cũ:
// chưa liên kết -> 403 ERR_CHILD_NOT_LINKED, tắt quyền -> 403 ERR_CHILD_PERMISSION_DENIED, tài nguyên không thuộc con
// (lớp con không học, bài của lớp khác, bài nháp) -> 404 ERR_NOT_FOUND.
type ParentChildServiceInterface interface {
	ListChildClasses(ctx context.Context, parentID, childID uuid.UUID, page, pageSize int) (*dto.ParentChildClassesResponseDto, error)
	GetChildClass(ctx context.Context, parentID, childID, classID uuid.UUID) (*dto.ParentChildClassDetailDto, error)
	GetChildAssignment(ctx context.Context, parentID, childID, assignmentID uuid.UUID) (*dto.ParentChildAssignmentDetailDto, error)
	GetChildInsights(ctx context.Context, parentID, childID uuid.UUID, period string) (*dto.ParentChildInsightsDto, error)
	GetRecommendedCourses(ctx context.Context, parentID, childID uuid.UUID, limit int) (*dto.RecommendedCoursesResponseDto, error)
	ListChildLiveSessions(ctx context.Context, parentID, childID uuid.UUID, statuses []string, page, pageSize int) (*dto.ParentChildLiveSessionsResponseDto, error)
}

type ParentChildService struct {
	parentStudentRepo repository.ParentStudentRepositoryInterface
	readRepo          *repository.ParentChildReadRepository
	submissionRepo    repository.SubmissionRepositoryInterface
	now               func() time.Time // thay được trong test để cố định "hôm nay"
}

func NewParentChildService(parentStudentRepo repository.ParentStudentRepositoryInterface, readRepo *repository.ParentChildReadRepository,
	submissionRepo repository.SubmissionRepositoryInterface) *ParentChildService {
	return &ParentChildService{parentStudentRepo: parentStudentRepo, readRepo: readRepo, submissionRepo: submissionRepo, now: time.Now}
}

// childRelationWithProgress: liên kết active + quyền xem tiến độ — điều kiện chung của mọi route trong file này.
func (s *ParentChildService) childRelationWithProgress(ctx context.Context, parentID, childID uuid.UUID) (*model.ParentStudentRelation, error) {
	relation, err := verifyParentChildRelation(ctx, s.parentStudentRepo, parentID, childID)
	if err != nil {
		return nil, err
	}
	if !relation.CanViewProgress {
		return nil, childPermissionDenied("Không có quyền xem tiến độ học tập.")
	}
	return relation, nil
}

func normalizeChildPage(page, pageSize int) (int, int) {
	if page < 1 {
		page = 1
	}
	pageSize = utils.ClampPageSize(pageSize, 20, 50)
	return page, pageSize
}

func optionalUUIDString(id *uuid.UUID) *string {
	if id == nil {
		return nil
	}
	s := id.String()
	return &s
}

func (s *ParentChildService) ListChildClasses(ctx context.Context, parentID, childID uuid.UUID, page, pageSize int) (*dto.ParentChildClassesResponseDto, error) {
	if _, err := s.childRelationWithProgress(ctx, parentID, childID); err != nil {
		return nil, err
	}
	page, pageSize = normalizeChildPage(page, pageSize)

	classes, total, err := s.readRepo.ListChildClasses(ctx, childID, page, pageSize)
	if err != nil {
		return nil, fmt.Errorf("failed to list child classes: %w", err)
	}
	ids := make([]uuid.UUID, len(classes))
	for i, c := range classes {
		ids[i] = c.ID
	}
	teachers, err := s.readRepo.PrimaryTeachers(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to get class teachers: %w", err)
	}
	schedules, err := s.readRepo.ActiveSchedules(ctx, ids, s.now().In(sessionDayZone))
	if err != nil {
		return nil, fmt.Errorf("failed to get class schedules: %w", err)
	}
	byClass := map[uuid.UUID][]model.ClassSchedule{}
	for _, sch := range schedules {
		byClass[sch.ClassID] = append(byClass[sch.ClassID], sch)
	}

	items := make([]dto.ParentChildClassItemDto, len(classes))
	for i, c := range classes {
		item := dto.ParentChildClassItemDto{
			ID: c.ID.String(), Name: c.Name, CourseID: optionalUUIDString(c.CourseID), Status: c.Status,
			ScheduleSummary: buildScheduleSummary(byClass[c.ID]),
		}
		if t, ok := teachers[c.ID]; ok {
			item.TeacherName, item.InstructorID = graderDisplayName(&t), t.ID.String()
		}
		items[i] = item
	}
	return &dto.ParentChildClassesResponseDto{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}

func (s *ParentChildService) GetChildClass(ctx context.Context, parentID, childID, classID uuid.UUID) (*dto.ParentChildClassDetailDto, error) {
	relation, err := s.childRelationWithProgress(ctx, parentID, childID)
	if err != nil {
		return nil, err
	}
	class, err := s.readRepo.FindChildClass(ctx, childID, classID)
	if err != nil {
		return nil, fmt.Errorf("failed to get child class: %w", err)
	}
	if class == nil {
		return nil, apperr.NotFound("Không tìm thấy lớp học của học sinh này.")
	}

	out := &dto.ParentChildClassDetailDto{
		ID: class.ID.String(), Name: class.Name, CourseID: optionalUUIDString(class.CourseID), Status: class.Status,
		Sessions: []dto.ParentChildClassSessionDto{}, Grades: []dto.ParentChildClassGradeDto{},
	}
	teachers, err := s.readRepo.PrimaryTeachers(ctx, []uuid.UUID{class.ID})
	if err != nil {
		return nil, fmt.Errorf("failed to get class teacher: %w", err)
	}
	if t, ok := teachers[class.ID]; ok {
		out.Teacher = &dto.ParentChildTeacherDto{InstructorID: t.ID.String(), Name: graderDisplayName(&t), AvatarURL: t.AvatarURL}
	}

	sessions, err := s.readRepo.ListClassSessionsForChild(ctx, childID, class.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to get class sessions: %w", err)
	}
	for _, sess := range sessions {
		out.Sessions = append(out.Sessions, childClassSessionDto(sess, relation.CanViewAttendance, time.Now()))
	}

	// Điểm và điểm danh theo đúng cờ quyền như /grades và /attendance: phụ huynh bị tắt quyền thì nhận mảng rỗng /
	// số 0 thay vì 403 cả màn lớp (thông tin lớp + lịch vẫn thuộc quyền xem tiến độ).
	if relation.CanViewGrades {
		grades, err := s.readRepo.ListChildGradesInClass(ctx, childID, class.ID)
		if err != nil {
			return nil, fmt.Errorf("failed to get class grades: %w", err)
		}
		for _, g := range grades {
			score, _ := g.Score.Float64()
			maxScore, _ := g.MaxScore.Float64()
			out.Grades = append(out.Grades, dto.ParentChildClassGradeDto{
				AssignmentID: optionalUUIDString(g.AssignmentID), Title: g.Title, Score: score, MaxScore: maxScore, GradedAt: g.GradedAt,
			})
		}
	}
	if relation.CanViewAttendance {
		counts, err := s.readRepo.CountChildAttendanceInClass(ctx, childID, class.ID)
		if err != nil {
			return nil, fmt.Errorf("failed to get class attendance: %w", err)
		}
		out.Attendance = dto.ParentChildClassAttendanceDto{
			Present: counts[model.AttendancePresent], Absent: counts[model.AttendanceAbsent],
			Late: counts[model.AttendanceLate], Excused: counts[model.AttendanceExcused],
		}
		for _, n := range counts {
			out.Attendance.TotalSessions += n
		}
	}
	return out, nil
}

// childClassSessionDto: ngày (cột date) + giờ trong ngày ghép theo giờ Việt Nam, như lịch học của học viên.
func childClassSessionDto(sess repository.ChildClassSession, canViewAttendance bool, now time.Time) dto.ParentChildClassSessionDto {
	title := fmt.Sprintf("Buổi %d", sess.SessionNumber)
	if sess.Topic != nil && *sess.Topic != "" {
		title = *sess.Topic
	}
	day := time.Date(sess.Date.Year(), sess.Date.Month(), sess.Date.Day(), 0, 0, 0, 0, sessionDayZone)
	start, errStart := sess.StartTime.On(day, sessionDayZone)
	end, errEnd := sess.EndTime.On(day, sessionDayZone)
	if errStart != nil {
		start = day
	}
	if errEnd != nil {
		end = start
	}
	// Trạng thái tính từ giờ như mọi nơi khác (effectiveSessionStatus), không tin cột status chưa ai cập nhật.
	status := effectiveSessionStatus(&model.ClassSession{
		Date: sess.Date, StartTime: sess.StartTime, EndTime: sess.EndTime, Status: model.ClassSessionStatus(sess.Status),
	}, now)
	item := dto.ParentChildClassSessionDto{ID: sess.ID.String(), Title: title, StartTime: start, EndTime: end, Status: string(status)}
	if canViewAttendance {
		item.AttendanceStatus = sess.AttendanceStatus
	}
	return item
}

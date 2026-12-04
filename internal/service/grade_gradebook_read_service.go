package service

// grade_gradebook_read_service.go: đọc cột điểm, sổ điểm của lớp và điểm của một học viên.

import (
	"context"
	"sort"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// Trạng thái thành viên của dòng sổ điểm (StudentGradeRowDTO.MembershipStatus) khi không còn dòng student_classes.
const gradebookMembershipRemoved = "removed"

// GetGradeColumns (H-04 residual, review vòng 1): TRƯỚC ĐÂY không kiểm actorUserID -> mọi
// user đã đăng nhập xem được cấu trúc cột điểm (tên cột, trọng số) của bất kỳ lớp nào. C-13
// vòng 2 gate được CRUD cột điểm nhưng bỏ sót đúng route GET danh sách này.
func (s *GradeService) GetGradeColumns(ctx context.Context, classID, actorUserID uuid.UUID) ([]dto.GradeColumnResponseDTO, error) {
	if err := s.requireClassGrader(ctx, classID, actorUserID); err != nil {
		return nil, err
	}
	cols, err := s.repo.GetGradeColumnsByClassID(ctx, classID)
	if err != nil {
		return nil, err
	}
	result := make([]dto.GradeColumnResponseDTO, len(cols))
	for i, c := range cols {
		result[i] = *s.mapColumnToDTO(&c)
	}
	return result, nil
}

// GetGradesByClass: một dòng cho MỖI học viên đang học (LEFT JOIN điểm, chưa có điểm thì grades = []), sắp theo tên;
// sau đó là học viên đã nghỉ/hoàn thành/bị gỡ khỏi lớp mà CÒN điểm (membership_status khác "active"), để màn chấm bài
// vẫn hiện và sửa được điểm của họ.
func (s *GradeService) GetGradesByClass(ctx context.Context, classID, actorUserID uuid.UUID) (*dto.GradeBookDTO, error) {
	// C-13: gradebook chứa điểm của TOÀN BỘ học sinh trong lớp — chỉ giáo viên của lớp mới
	// được xem, tránh học sinh dò classID để xem điểm bạn cùng lớp.
	if err := s.requireClassGrader(ctx, classID, actorUserID); err != nil {
		return nil, err
	}
	// Không đọc cache Redis nữa: danh sách dòng giờ lấy theo thành viên lớp, mà ghi danh/nghỉ học không xoá cache
	// sổ điểm, nên cache sẽ giấu học viên mới tới 10 phút. Vài truy vấn theo một lớp là rẻ.
	columns, err := s.repo.GetGradeColumnsByClassID(ctx, classID)
	if err != nil {
		return nil, err
	}
	members, err := s.repo.GetActiveClassStudents(ctx, classID)
	if err != nil {
		return nil, err
	}
	grades, err := s.repo.GetGradesByClassID(ctx, classID)
	if err != nil {
		return nil, err
	}
	finalized, err := s.repo.IsClassGradesFinalized(ctx, classID)
	if err != nil {
		return nil, err
	}

	gradesByStudent := make(map[uuid.UUID][]dto.GradeResponseDTO)
	studentOf := make(map[uuid.UUID]model.User)
	for i := range grades {
		gradesByStudent[grades[i].StudentID] = append(gradesByStudent[grades[i].StudentID], *s.mapGradeToDTO(&grades[i]))
		studentOf[grades[i].StudentID] = grades[i].Student
	}
	row := func(id uuid.UUID, u model.User, status string) dto.StudentGradeRowDTO {
		gs := gradesByStudent[id]
		if gs == nil {
			gs = []dto.GradeResponseDTO{}
		}
		return dto.StudentGradeRowDTO{StudentID: id, StudentName: graderDisplayName(&u), MembershipStatus: status, Grades: gs}
	}

	rows := make([]dto.StudentGradeRowDTO, 0, len(members))
	active := make(map[uuid.UUID]bool, len(members))
	for i := range members {
		active[members[i].ID] = true
		rows = append(rows, row(members[i].ID, members[i], "active"))
	}
	var inactive []uuid.UUID
	for id := range gradesByStudent {
		if !active[id] {
			inactive = append(inactive, id)
		}
	}
	statuses, err := s.repo.GetMembershipStatuses(ctx, classID, inactive)
	if err != nil {
		return nil, err
	}
	inactiveRows := make([]dto.StudentGradeRowDTO, 0, len(inactive))
	for _, id := range inactive {
		status, ok := statuses[id]
		if !ok {
			status = gradebookMembershipRemoved
		}
		inactiveRows = append(inactiveRows, row(id, studentOf[id], status))
	}
	sort.Slice(inactiveRows, func(i, j int) bool {
		if inactiveRows[i].StudentName != inactiveRows[j].StudentName {
			return inactiveRows[i].StudentName < inactiveRows[j].StudentName
		}
		return inactiveRows[i].StudentID.String() < inactiveRows[j].StudentID.String()
	})
	rows = append(rows, inactiveRows...)

	colDTOs := make([]dto.GradeColumnResponseDTO, len(columns))
	for i, c := range columns {
		colDTOs[i] = *s.mapColumnToDTO(&c)
	}
	return &dto.GradeBookDTO{ClassID: classID, IsFinalized: finalized, Columns: colDTOs, Students: rows}, nil
}

func (s *GradeService) GetStudentGrades(ctx context.Context, classID, studentID, requesterID uuid.UUID) ([]dto.GradeResponseDTO, error) {
	// C-13: chỉ chính học sinh đó hoặc giáo viên của lớp mới được xem điểm.
	if requesterID != studentID {
		if err := s.requireClassGrader(ctx, classID, requesterID); err != nil {
			return nil, err
		}
	}

	grades, err := s.repo.GetGradesByStudentAndClass(ctx, studentID, classID)
	if err != nil {
		return nil, err
	}

	// Người xem là chính học viên (kể cả /me/grades/class/:classId): chỉ điểm đã chốt. Giảng viên của lớp thấy cả điểm nháp.
	studentView := requesterID == studentID
	result := make([]dto.GradeResponseDTO, 0, len(grades))
	for i := range grades {
		if studentView && !grades[i].IsFinal {
			continue
		}
		result = append(result, *s.mapGradeToDTO(&grades[i]))
	}
	return result, nil
}

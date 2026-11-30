package service

import (
	"context"
	"net/http"
	"sort"
	"strings"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

const (
	// TeacherContactsDefaultLimit / TeacherContactsMaxLimit: số người tối đa mỗi lần gọi danh bạ.
	TeacherContactsDefaultLimit = 200
	TeacherContactsMaxLimit     = 500

	teacherContactKindAll = "all"
)

// TeacherContactsInvalidKindCode: mã ổn định của kind không hợp lệ.
const TeacherContactsInvalidKindCode = "INVALID_CONTACT_KIND"

// TeacherContactReader: phần ListContacts của repository.TeacherReachRepository (tách để test service không cần DB).
type TeacherContactReader interface {
	ListContacts(ctx context.Context, teacherID uuid.UUID, f repository.TeacherContactFilter) (*repository.TeacherContacts, error)
}

// OnlineChecker: ai đang có kết nối realtime. Cài đặt: socket.Notifier.
type OnlineChecker interface {
	IsUserOnline(userID uuid.UUID) bool
}

// TeacherContactService dựng danh bạ "giáo viên nhắn được ai" (cùng định nghĩa với guard tạo cuộc trò chuyện).
type TeacherContactService struct {
	reader TeacherContactReader
	online OnlineChecker
}

func NewTeacherContactService(reader TeacherContactReader, online OnlineChecker) *TeacherContactService {
	return &TeacherContactService{reader: reader, online: online}
}

// ListContacts: kind ∈ {student, parent, all}; limit <= 0 lấy mặc định, vượt tối đa thì kẹp về tối đa.
// Sắp xếp: online trước, rồi tên A→Z không phân biệt dấu/hoa thường (tên trùng thì theo user_id cho ổn định).
func (s *TeacherContactService) ListContacts(ctx context.Context, teacherID uuid.UUID, q, kind string, classID, courseID *uuid.UUID, limit int) (*dto.TeacherContactsResponse, error) {
	kind = strings.ToLower(strings.TrimSpace(kind))
	switch kind {
	case "", teacherContactKindAll:
		kind = ""
	case repository.TeacherContactStudent, repository.TeacherContactParent:
	default:
		return nil, &apperr.KnownError{Status: http.StatusBadRequest, Code: TeacherContactsInvalidKindCode,
			Message: "kind chỉ nhận student, parent hoặc all."}
	}
	if limit <= 0 {
		limit = TeacherContactsDefaultLimit
	}
	if limit > TeacherContactsMaxLimit {
		limit = TeacherContactsMaxLimit
	}

	res, err := s.reader.ListContacts(ctx, teacherID, repository.TeacherContactFilter{
		Query: strings.TrimSpace(q), Kind: kind, ClassID: classID, CourseID: courseID})
	if err != nil {
		return nil, err
	}

	contacts := make([]dto.TeacherContactDTO, 0, len(res.Rows))
	for _, row := range res.Rows {
		contacts = append(contacts, s.toDTO(row))
	}
	// Gấp tên MỘT lần mỗi dòng rồi mới sắp (không gấp trong hàm so sánh).
	type keyed struct {
		dto.TeacherContactDTO
		fold string
	}
	keyedContacts := make([]keyed, len(contacts))
	for i, c := range contacts {
		keyedContacts[i] = keyed{TeacherContactDTO: c, fold: utils.FoldVietnamese(c.Name)}
	}
	sort.SliceStable(keyedContacts, func(i, j int) bool {
		a, b := keyedContacts[i], keyedContacts[j]
		if a.IsOnline != b.IsOnline {
			return a.IsOnline
		}
		if a.fold != b.fold {
			return a.fold < b.fold
		}
		return a.UserID.String() < b.UserID.String()
	})
	for i, k := range keyedContacts {
		contacts[i] = k.TeacherContactDTO
	}
	total := len(contacts)
	if total > limit {
		contacts = contacts[:limit]
	}
	return &dto.TeacherContactsResponse{Contacts: contacts, Total: total, Filters: dto.TeacherContactFiltersDTO{
		Courses: toOptionDTOs(res.Courses), Classes: toOptionDTOs(res.Classes)}}, nil
}

func (s *TeacherContactService) toDTO(row repository.TeacherContactRow) dto.TeacherContactDTO {
	d := dto.TeacherContactDTO{UserID: row.UserID, Kind: row.Kind, Name: row.Name, UserName: row.UserName, Avatar: row.Avatar, IsBlocked: row.IsBlocked,
		Contexts: make([]dto.TeacherContactContextDTO, 0, len(row.Contexts)),
		Children: make([]dto.TeacherContactChildDTO, 0, len(row.Children))}
	if s.online != nil {
		d.IsOnline = s.online.IsUserOnline(row.UserID)
	}
	for _, c := range row.Contexts {
		d.Contexts = append(d.Contexts, dto.TeacherContactContextDTO{CourseID: c.CourseID, CourseName: c.CourseName,
			ClassID: c.ClassID, ClassName: c.ClassName, Completed: c.Completed})
	}
	for _, c := range row.Children {
		d.Children = append(d.Children, dto.TeacherContactChildDTO{UserID: c.UserID, Name: c.Name})
	}
	return d
}

func toOptionDTOs(in []repository.TeacherContactOption) []dto.TeacherContactOptionDTO {
	out := make([]dto.TeacherContactOptionDTO, 0, len(in))
	for _, o := range in {
		out = append(out, dto.TeacherContactOptionDTO{ID: o.ID, Name: o.Name, CourseID: o.CourseID})
	}
	return out
}

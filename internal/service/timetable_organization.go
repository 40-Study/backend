package service

import (
	"context"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/repository"
)

// annotateTimetableOrganizations gắn tổ chức sở hữu lớp vào từng mục thời khoá biểu, để client phân biệt lớp
// cá nhân (dạy tự do) với lớp của tổ chức. Chạy SAU khi đọc cache nên mục cache cũ (trước khi có trường này)
// vẫn được gắn đúng. Một truy vấn cho cả danh sách lớp.
func annotateTimetableOrganizations(ctx context.Context, repo repository.ScheduleRepositoryInterface, entries []dto.TimetableEntryDTO) error {
	if len(entries) == 0 {
		return nil
	}
	seen := make(map[uuid.UUID]struct{}, len(entries))
	classIDs := make([]uuid.UUID, 0, len(entries))
	for _, e := range entries {
		if _, ok := seen[e.ClassID]; !ok {
			seen[e.ClassID] = struct{}{}
			classIDs = append(classIDs, e.ClassID)
		}
	}
	orgs, err := repo.GetClassOrganizations(ctx, classIDs)
	if err != nil {
		return err
	}
	for i := range entries {
		org := orgs[entries[i].ClassID]
		entries[i].OrganizationID = org.ID
		entries[i].OrganizationName = org.Name
	}
	return nil
}

// annotateTimetableTeachers (QA5 R3) gắn tên giảng viên của từng mục thời khoá biểu: giảng viên chính của lớp, trừ buổi cụ thể
// có người dạy thay (substitute_teacher_id) thì là tên người dạy thay, để học viên/phụ huynh thấy đúng người sẽ đứng lớp.
// Hai truy vấn cho cả danh sách. Chạy sau khi đọc cache như annotateTimetableOrganizations.
func annotateTimetableTeachers(ctx context.Context, repo repository.ScheduleRepositoryInterface, entries []dto.TimetableEntryDTO) error {
	if len(entries) == 0 {
		return nil
	}
	seen := make(map[uuid.UUID]struct{}, len(entries))
	classIDs := make([]uuid.UUID, 0, len(entries))
	for _, e := range entries {
		if _, ok := seen[e.ClassID]; !ok {
			seen[e.ClassID] = struct{}{}
			classIDs = append(classIDs, e.ClassID)
		}
	}
	names, err := repo.GetClassMainTeacherNames(ctx, classIDs)
	if err != nil {
		return err
	}
	var subIDs []uuid.UUID
	seenSub := make(map[uuid.UUID]struct{})
	for _, e := range entries {
		if e.SubstituteTeacherID == nil {
			continue
		}
		if _, ok := seenSub[*e.SubstituteTeacherID]; !ok {
			seenSub[*e.SubstituteTeacherID] = struct{}{}
			subIDs = append(subIDs, *e.SubstituteTeacherID)
		}
	}
	subNames, err := repo.GetUserDisplayNames(ctx, subIDs)
	if err != nil {
		return err
	}
	for i := range entries {
		entries[i].TeacherName = names[entries[i].ClassID]
		if e := entries[i]; e.SubstituteTeacherID != nil {
			if name, ok := subNames[*e.SubstituteTeacherID]; ok {
				entries[i].TeacherName = name
			}
		}
	}
	return nil
}

// annotateTimetableClassInfo gắn mọi thông tin phụ của lớp (tên lớp/khoá, tổ chức, giảng viên chính) vào mục thời khoá
// biểu và trả về danh sách đã bỏ mục của lớp đã xoá. Mọi đường dựng thời khoá biểu gọi hàm này, không gọi từng annotate
// lẻ, để mục mới không thiếu trường. Người gọi PHẢI dùng slice trả về.
func annotateTimetableClassInfo(ctx context.Context, repo repository.ScheduleRepositoryInterface, entries []dto.TimetableEntryDTO) ([]dto.TimetableEntryDTO, error) {
	entries, err := annotateTimetableClassNames(ctx, repo, entries)
	if err != nil {
		return nil, err
	}
	if err := annotateTimetableOrganizations(ctx, repo, entries); err != nil {
		return nil, err
	}
	if err := annotateTimetableTeachers(ctx, repo, entries); err != nil {
		return nil, err
	}
	return entries, nil
}

// annotateTimetableClassNames gắn tên lớp và tên khoá vào MỌI mục (lịch lặp, buổi cụ thể, buổi dạy thay, buổi live), từ
// một truy vấn theo danh sách lớp, thay vì dựa vào Preload("Class") của từng đường dựng (GetClassTimetable từng không
// preload nên class_name rỗng). Mục của lớp không còn (đã xoá mềm) bị BỎ, nên mục đọc từ cache cũ (trước khi lớp bị
// xoá) cũng không hiện với tên rỗng. Lớp đã lưu trữ vẫn giữ.
func annotateTimetableClassNames(ctx context.Context, repo repository.ScheduleRepositoryInterface, entries []dto.TimetableEntryDTO) ([]dto.TimetableEntryDTO, error) {
	if len(entries) == 0 {
		return entries, nil
	}
	seen := make(map[uuid.UUID]struct{}, len(entries))
	classIDs := make([]uuid.UUID, 0, len(entries))
	for _, e := range entries {
		if _, ok := seen[e.ClassID]; !ok {
			seen[e.ClassID] = struct{}{}
			classIDs = append(classIDs, e.ClassID)
		}
	}
	names, err := repo.GetClassNames(ctx, classIDs)
	if err != nil {
		return nil, err
	}
	kept := entries[:0]
	for _, e := range entries {
		n, ok := names[e.ClassID]
		if !ok {
			continue
		}
		e.ClassName, e.CourseName = n.ClassName, n.CourseName
		kept = append(kept, e)
	}
	return kept, nil
}

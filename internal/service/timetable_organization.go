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

// annotateTimetableTeachers (QA5 R3) gắn tên giảng viên chính của lớp vào từng mục thời khoá biểu, một truy vấn
// cho cả danh sách lớp. Chạy sau khi đọc cache như annotateTimetableOrganizations.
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
	for i := range entries {
		entries[i].TeacherName = names[entries[i].ClassID]
	}
	return nil
}

// annotateTimetableClassInfo gắn mọi thông tin phụ của lớp (tổ chức, tên lớp/khoá, giảng viên chính) vào mục thời khoá biểu.
// Mọi đường dựng thời khoá biểu gọi hàm này, không gọi từng annotate lẻ, để mục mới không thiếu trường.
func annotateTimetableClassInfo(ctx context.Context, repo repository.ScheduleRepositoryInterface, entries []dto.TimetableEntryDTO) error {
	if err := annotateTimetableOrganizations(ctx, repo, entries); err != nil {
		return err
	}
	if err := annotateTimetableClassNames(ctx, repo, entries); err != nil {
		return err
	}
	return annotateTimetableTeachers(ctx, repo, entries)
}

// annotateTimetableClassNames gắn tên lớp và tên khoá vào MỌI mục (lịch lặp, buổi cụ thể, buổi dạy thay), từ một
// truy vấn theo danh sách lớp, thay vì dựa vào Preload("Class") của từng đường dựng (GetClassTimetable từng không
// preload nên class_name rỗng). Chạy sau khi đọc cache nên mục cache cũ cũng có đủ tên.
func annotateTimetableClassNames(ctx context.Context, repo repository.ScheduleRepositoryInterface, entries []dto.TimetableEntryDTO) error {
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
	names, err := repo.GetClassNames(ctx, classIDs)
	if err != nil {
		return err
	}
	for i := range entries {
		if n, ok := names[entries[i].ClassID]; ok {
			entries[i].ClassName = n.ClassName
			entries[i].CourseName = n.CourseName
		}
	}
	return nil
}

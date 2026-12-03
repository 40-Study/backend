package service

// Số liệu ghi danh và doanh thu theo khoá cho AI Studio: cùng nguồn và cùng luật quyền với tool get_my_course_stats
// (TeacherCourseStatsReader), để Studio trả lời được "khoá của tôi có bao nhiêu học sinh, doanh thu bao nhiêu" mà
// không cần actor token. Chỉ số tổng hợp, doanh thu chỉ ở khoá giáo viên sở hữu.

import (
	"context"

	"github.com/google/uuid"
)

// DesignCourseStatsSource: phần tuỳ chọn của workspace cho số liệu khoá học (tách khỏi DesignTeachingMaterial để các
// workspace giả trong test không phải cài thêm).
type DesignCourseStatsSource interface {
	CourseStats(ctx context.Context, teacher uuid.UUID, courseIDs []uuid.UUID) (*CourseStatsResult, error)
}

// CourseStats: giáo viên xem mọi khoá mình sở hữu hoặc được phân công; quản trị hệ thống (AsAdmin) chỉ xem các khoá
// đang gắn làm bối cảnh (không có thì không có số liệu), vì admin không có tập khoá "của mình".
func (w *OpenDesignWorkspace) CourseStats(ctx context.Context, teacher uuid.UUID, courseIDs []uuid.UUID) (*CourseStatsResult, error) {
	reader := NewTeacherCourseStatsReader(w.db)
	var (
		courses []courseStatsRow
		err     error
	)
	if w.admin {
		courses, err = reader.CoursesByIDs(ctx, courseIDs)
	} else {
		courses, err = reader.TeacherCourses(ctx, teacher, "")
	}
	if err != nil || len(courses) == 0 {
		return nil, err
	}
	period, since, _ := ParseCourseStatsPeriod("", reader.now())
	return reader.Build(ctx, teacher, w.admin, courses, period, since)
}

package service

import (
	"context"

	"github.com/google/uuid"
)

// toolMyCourseStats: ghi danh và doanh thu theo khoá của giảng viên. Phạm vi khoá do TeacherCourseStatsReader quyết
// theo actor (sở hữu hoặc được phân công); tham số `course` của model chỉ chọn trong tập đó. ADMIN phải chỉ rõ khoá.
func (s *AIPlatformToolService) toolMyCourseStats(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	if s.d.DB == nil {
		return nil, errAIToolDependency
	}
	period, since, ok := ParseCourseStatsPeriod(args.str("period"), s.now())
	if !ok {
		return nil, aiToolErr(AIToolInvalidArgs, "Khoảng thời gian chỉ nhận 30d, 90d hoặc all.")
	}
	reader := NewTeacherCourseStatsReader(s.d.DB)
	reader.now = s.now
	ref := args.str("course")
	admin := actor.IsAdmin()
	var courses []courseStatsRow
	switch {
	case admin && ref == "":
		return nil, aiToolErr(AIToolInvalidArgs, "Quản trị viên cần chỉ rõ khoá học (id hoặc slug).")
	case admin:
		c, err := reader.CourseByRef(ctx, ref)
		if err != nil {
			return nil, err
		}
		if c == nil {
			return nil, aiToolErr(AIToolNotFound, "Không tìm thấy khoá học này.")
		}
		courses = []courseStatsRow{*c}
	default:
		mine, err := reader.TeacherCourses(ctx, actor.UserID)
		if err != nil {
			return nil, err
		}
		courses = mine
		if ref != "" {
			courses = filterCourseStatsRef(mine, ref)
			if len(courses) == 0 {
				return nil, aiToolErr(AIToolNotFound, "Không tìm thấy khoá này trong các khoá bạn sở hữu hoặc được phân công dạy.")
			}
		}
	}
	stats, err := reader.Build(ctx, actor.UserID, admin, courses, period, since)
	if err != nil {
		return nil, err
	}
	return aiCompact(stats), nil
}

func filterCourseStatsRef(rows []courseStatsRow, ref string) []courseStatsRow {
	id, idErr := uuid.Parse(ref)
	out := []courseStatsRow{}
	for _, c := range rows {
		if (idErr == nil && c.ID == id) || c.Slug == ref {
			out = append(out, c)
		}
	}
	return out
}

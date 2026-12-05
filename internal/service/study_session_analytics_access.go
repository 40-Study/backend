package service

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/model"
)

// scopeCourseAndClass resolves the course and class a scope belongs to, plus the live host.
// VOD: lesson -> section -> course. Live: livestream session (class, course, host).
func (s *StudySessionAnalyticsService) scopeCourseAndClass(ctx context.Context, sc analyticsScope) (course, class *uuid.UUID, host *uuid.UUID, err error) {
	db := s.db.WithContext(ctx)
	if sc.Type == model.StudyScopeVOD {
		var row struct{ CourseID uuid.UUID }
		res := db.Table("lessons").Select("sections.course_id AS course_id").
			Joins("JOIN sections ON sections.id = lessons.section_id").
			Where("lessons.id = ?", sc.ID).Scan(&row)
		if res.Error != nil {
			return nil, nil, nil, fmt.Errorf("resolve lesson course: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			return nil, nil, nil, apperr.NotFound("Không tìm thấy bài học.")
		}
		return &row.CourseID, nil, nil, nil
	}
	var live model.LivestreamSession
	if err = db.Select("id", "class_id", "course_id", "host_id").Where("id = ?", sc.ID).First(&live).Error; err != nil {
		return nil, nil, nil, apperr.NotFound("Không tìm thấy phòng học.")
	}
	course, class, host = live.CourseID, &live.ClassID, &live.HostID
	return
}

// isScopeTeacher: VOD: the course instructor or a teacher of a class of that course. Live: only the host or a teacher of
// the room's own class (same rule as canManageSession), so a teacher of another class of the same course, or the course
// instructor, cannot read per-student attention data of a session they do not run.
func (s *StudySessionAnalyticsService) isScopeTeacher(ctx context.Context, sc analyticsScope, user uuid.UUID) (bool, error) {
	course, class, host, err := s.scopeCourseAndClass(ctx, sc)
	if err != nil {
		return false, err
	}
	if host != nil && *host == user {
		return true, nil
	}
	db := s.db.WithContext(ctx)
	var n int64
	if sc.Type != model.StudyScopeVOD {
		if class == nil {
			return false, nil
		}
		if err = db.Table("teacher_classes").Where("teacher_id = ? AND class_id = ?", user, *class).Count(&n).Error; err != nil {
			return false, fmt.Errorf("check live class teacher: %w", err)
		}
		return n > 0, nil
	}
	if course == nil {
		return false, nil
	}
	if err = db.Table("courses").Where("id = ? AND instructor_id = ? AND deleted_at IS NULL", *course, user).Count(&n).Error; err != nil {
		return false, fmt.Errorf("check course instructor: %w", err)
	}
	if n > 0 {
		return true, nil
	}
	if err = db.Table("teacher_classes").
		Joins("JOIN classes ON classes.id = teacher_classes.class_id").
		Where("teacher_classes.teacher_id = ? AND classes.course_id = ? AND classes.deleted_at IS NULL", user, *course).Count(&n).Error; err != nil {
		return false, fmt.Errorf("check class teacher: %w", err)
	}
	return n > 0, nil
}

// analyticsViewer says how the caller may read `target`'s analytics.
type analyticsViewer struct {
	Teacher bool // course/class teacher, live host or admin: may read any learner and the class heatmap
	Parent  bool
	Self    bool
}

// authorizeAnalytics: the learner themself (must be a member of the scope), a linked parent with can_view_progress,
// or a course/class teacher of the scope (admins count as teachers).
func (s *StudySessionAnalyticsService) authorizeAnalytics(ctx context.Context, scope StudyScope, caller uuid.UUID, admin bool, target uuid.UUID) (analyticsViewer, error) {
	sc, err := scopeFromStudy(scope)
	if err != nil {
		return analyticsViewer{}, err
	}
	teacher := admin
	if !teacher {
		if teacher, err = s.isScopeTeacher(ctx, sc, caller); err != nil {
			return analyticsViewer{}, err
		}
	}
	if teacher {
		return analyticsViewer{Teacher: true, Self: caller == target}, nil
	}
	if caller == target {
		if _, err = s.access(ctx, scope, caller, admin, false); err != nil {
			return analyticsViewer{}, err
		}
		return analyticsViewer{Self: true}, nil
	}
	relation, err := verifyParentChildRelation(ctx, s.parents, caller, target)
	if err != nil {
		return analyticsViewer{}, err
	}
	if !relation.CanViewProgress {
		return analyticsViewer{}, childPermissionDenied("Không có quyền xem tiến độ học tập.")
	}
	return analyticsViewer{Parent: true}, nil
}

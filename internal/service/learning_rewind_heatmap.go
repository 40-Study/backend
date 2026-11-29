package service

import (
	"context"
	"math"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
)

const (
	// Heatmap chia video thành ô 10 giây; video dài hơn 20 phút thì nới ô (bội số 5 giây) để giữ ≤ 120 ô — đủ mịn để thấy
	// đoạn khó mà biểu đồ trên web không bị dày đặc.
	heatmapBaseBucketSeconds = 10
	heatmapMaxBuckets        = 120
)

// LessonRewindHeatmap GET /teacher/courses/:courseId/rewind-heatmap?lesson_id= — chủ khoá / admin.
// Rewind = sự kiện seek có to_seconds < from_seconds (contract). Mỗi ô đếm số lần tua lùi có đoạn [to, from] phủ qua ô (đoạn
// học viên phải xem lại); lần tua lùi > 5 phút bị bỏ (xem rewindMaxSpanSeconds).
func (s *LearningSessionService) LessonRewindHeatmap(ctx context.Context, courseID, lessonID, actorID uuid.UUID, isAdmin bool) (*dto.RewindHeatmapDTO, error) {
	course, err := s.courseRepo.GetByID(ctx, courseID)
	if err != nil {
		return nil, err
	}
	// 404 khi không thấy khoá (không tồn tại / khoá nháp của người khác); 403 khi thấy khoá nhưng không phải chủ.
	if course == nil || !canViewCourse(course, actorID, isAdmin, false) {
		return nil, apperr.NotFound("Không tìm thấy khoá học.")
	}
	if !isAdmin && course.InstructorID != actorID {
		return nil, apperr.ForbiddenCode("ERR_NOT_COURSE_OWNER", "Chỉ giảng viên của khoá học hoặc quản trị viên xem được thống kê này.")
	}
	lesson, err := s.lessonRepo.GetByID(ctx, lessonID)
	if err != nil {
		return nil, err
	}
	if lesson == nil {
		return nil, apperr.NotFound("Không tìm thấy bài học trong khoá này.")
	}
	lessonCourseID, err := s.enrollmentRepo.GetCourseIDByLessonID(ctx, lessonID)
	if err != nil {
		return nil, err
	}
	if lessonCourseID != courseID {
		return nil, apperr.NotFound("Không tìm thấy bài học trong khoá này.")
	}

	duration := 0
	if s.duration != nil {
		if duration, _, err = s.duration.resolveServerVideoDuration(ctx, lessonID); err != nil {
			return nil, err
		}
	}
	if duration <= 0 { // bài chưa đo được độ dài: dùng vị trí xa nhất từng ghi nhận
		maxPos, err := s.repo.MaxLessonPosition(ctx, lessonID)
		if err != nil {
			return nil, err
		}
		duration = int(math.Ceil(maxPos))
	}
	out := &dto.RewindHeatmapDTO{LessonID: lessonID, DurationSeconds: duration, Buckets: []dto.RewindBucketDTO{}}
	if duration <= 0 {
		return out, nil
	}
	rows, err := s.repo.ListLessonRewinds(ctx, lessonID, rewindMaxSpanSeconds)
	if err != nil {
		return nil, err
	}
	spans := make([]rewindSpan, len(rows))
	for i, r := range rows {
		spans[i] = rewindSpan{from: r.FromSeconds, to: r.ToSeconds}
	}
	size := heatmapBucketSeconds(duration)
	n := int(math.Ceil(float64(duration) / float64(size)))
	for i, c := range rewindCoverage(spans, size, n) {
		to := (i + 1) * size
		if to > duration {
			to = duration
		}
		out.Buckets = append(out.Buckets, dto.RewindBucketDTO{FromSeconds: i * size, ToSeconds: to, RewindCount: c})
	}
	return out, nil
}

func heatmapBucketSeconds(duration int) int {
	size := heatmapBaseBucketSeconds
	if duration > size*heatmapMaxBuckets {
		size = int(math.Ceil(float64(duration)/float64(heatmapMaxBuckets)/5)) * 5
	}
	return size
}

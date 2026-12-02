package app

import (
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
)

// wirePointAwards nối điểm thưởng tự động (hoàn thành bài, đạt quiz chính thức lần đầu, đạt bài tập lần đầu, hoàn thành khoá) vào
// EnrollmentService, QuizService và SubmissionService. Số điểm nằm ở service/point_award_service.go (pointAwardRules).
func wirePointAwards(res *Resources, services *Services) {
	points := service.NewPointAwardService(repository.NewPointAwardRepository(res.DB))
	if services.Enrollment != nil {
		services.Enrollment.SetPointAwards(points)
	}
	if services.Quiz != nil {
		services.Quiz.SetPointAwards(points)
	}
	if services.Submission != nil {
		services.Submission.SetPointAwards(points)
	}
}

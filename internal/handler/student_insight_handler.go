package handler

import (
	"context"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

// StudentInsightHandler — quản lý học viên của giảng viên (/teachers/me/student-alerts, /teachers/me/student-insights,
// /teachers/me/alert-thresholds) và chuỗi ngày học của học viên (/student/learning-streak). Quyền chi tiết ở service.
type StudentInsightHandler struct {
	svc *service.StudentInsightService
}

func NewStudentInsightHandler(svc *service.StudentInsightService) *StudentInsightHandler {
	return &StudentInsightHandler{svc: svc}
}

// ctx: ngữ cảnh gọi service. Route /organizations/:organization_id/... (cùng handler với /teachers/me/...) gắn phạm vi tổ
// chức: service chỉ xét lớp của đúng tổ chức đó qua quyền tổ chức (service.WithInsightOrgScope).
func (h *StudentInsightHandler) ctx(c *fiber.Ctx) context.Context {
	if raw := c.Params("organization_id"); raw != "" {
		if orgID, err := uuid.Parse(raw); err == nil {
			return service.WithInsightOrgScope(c.Context(), orgID)
		}
	}
	return c.Context()
}

func insightUnauthorized(c *fiber.Ctx) error {
	return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "Vui lòng đăng nhập để tiếp tục."})
}

// optionalUUIDQuery: tham số query uuid tuỳ chọn; sai định dạng -> ok=false (đã ghi response 400).
func optionalUUIDQuery(c *fiber.Ctx, name, message string) (*uuid.UUID, bool, error) {
	raw := c.Query(name)
	if raw == "" {
		return nil, true, nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil, false, invalidIDResponse(c, message)
	}
	return &id, true, nil
}

func pathUUID(c *fiber.Ctx, name, message string) (uuid.UUID, bool, error) {
	id, err := uuid.Parse(c.Params(name))
	if err != nil {
		return uuid.Nil, false, invalidIDResponse(c, message)
	}
	return id, true, nil
}

func insightOK(c *fiber.Ctx, data interface{}, err error) error {
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}
	return c.JSON(fiber.Map{"message": "success", "data": data})
}

// ListAlerts GET /teachers/me/student-alerts?class_id=&course_id=&signal=&level=&status=&page=&page_size=
func (h *StudentInsightHandler) ListAlerts(c *fiber.Ctx) error {
	userID, ok := getAuthUserID(c)
	if !ok {
		return insightUnauthorized(c)
	}
	classID, ok, resp := optionalUUIDQuery(c, "class_id", "ID lớp học không hợp lệ.")
	if !ok {
		return resp
	}
	courseID, ok, resp := optionalUUIDQuery(c, "course_id", "ID khoá học không hợp lệ.")
	if !ok {
		return resp
	}
	studentID, ok, resp := optionalUUIDQuery(c, "student_id", "ID học viên không hợp lệ.")
	if !ok {
		return resp
	}
	out, err := h.svc.ListAlerts(h.ctx(c), userID, service.StudentAlertFilter{ClassID: classID, CourseID: courseID, StudentID: studentID,
		Signal: c.Query("signal"), Level: c.Query("level"), Status: c.Query("status"),
		Page: c.QueryInt("page", 1), PageSize: c.QueryInt("page_size", 20)})
	return insightOK(c, out, err)
}

// DismissAlert POST /teachers/me/student-alerts/:id/dismiss  body {note?}
func (h *StudentInsightHandler) DismissAlert(c *fiber.Ctx) error {
	userID, ok := getAuthUserID(c)
	if !ok {
		return insightUnauthorized(c)
	}
	alertID, ok, resp := pathUUID(c, "id", "ID cảnh báo không hợp lệ.")
	if !ok {
		return resp
	}
	var req dto.DismissStudentAlertDTO
	if len(c.Body()) > 0 {
		if err := c.BodyParser(&req); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_INVALID_REQUEST", "message": "Dữ liệu gửi lên không hợp lệ."})
		}
	}
	if errs := utils.ValidateStruct(req); len(errs) > 0 {
		return absenceValidationFailed(c, errs)
	}
	out, err := h.svc.DismissAlert(h.ctx(c), userID, alertID, req.Note)
	return insightOK(c, out, err)
}

// RecomputeAlerts POST /teachers/me/student-alerts/recompute?class_id= (route tổ chức: class_id tuỳ chọn)
func (h *StudentInsightHandler) RecomputeAlerts(c *fiber.Ctx) error {
	userID, ok := getAuthUserID(c)
	if !ok {
		return insightUnauthorized(c)
	}
	classID, ok, resp := optionalUUIDQuery(c, "class_id", "ID lớp học không hợp lệ.")
	if !ok {
		return resp
	}
	if classID == nil {
		// Route của tổ chức: không kèm class_id = tính lại mọi lớp active của tổ chức.
		if orgID, err := uuid.Parse(c.Params("organization_id")); err == nil {
			out, rerr := h.svc.RecomputeOrgAlerts(c.Context(), userID, orgID)
			return insightOK(c, out, rerr)
		}
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_VALIDATION", "message": "Thiếu class_id."})
	}
	out, err := h.svc.RecomputeClassAlerts(h.ctx(c), userID, *classID)
	return insightOK(c, out, err)
}

// ListStudents GET /teachers/me/student-insights?class_id=&course_id=&alert_level=&signal=&q=&sort=&order=&page=&page_size=
func (h *StudentInsightHandler) ListStudents(c *fiber.Ctx) error {
	userID, ok := getAuthUserID(c)
	if !ok {
		return insightUnauthorized(c)
	}
	classID, ok, resp := optionalUUIDQuery(c, "class_id", "ID lớp học không hợp lệ.")
	if !ok {
		return resp
	}
	courseID, ok, resp := optionalUUIDQuery(c, "course_id", "ID khoá học không hợp lệ.")
	if !ok {
		return resp
	}
	out, err := h.svc.ListStudents(h.ctx(c), userID, service.StudentInsightFilter{ClassID: classID, CourseID: courseID,
		AlertLevel: c.Query("alert_level"), Signal: c.Query("signal"), Query: c.Query("q"), Sort: c.Query("sort"), Order: c.Query("order"),
		Page: c.QueryInt("page", 1), PageSize: c.QueryInt("page_size", 20)})
	return insightOK(c, out, err)
}

// profileArgs: người gọi, :studentId và class_id tuỳ chọn của các route hồ sơ.
func profileArgs(c *fiber.Ctx) (userID, studentID uuid.UUID, classID *uuid.UUID, ok bool, resp error) {
	userID, ok = getAuthUserID(c)
	if !ok {
		return uuid.Nil, uuid.Nil, nil, false, insightUnauthorized(c)
	}
	if studentID, ok, resp = pathUUID(c, "studentId", "ID học viên không hợp lệ."); !ok {
		return
	}
	classID, ok, resp = optionalUUIDQuery(c, "class_id", "ID lớp học không hợp lệ.")
	return
}

// GetProfile GET /teachers/me/student-insights/:studentId?class_id=
func (h *StudentInsightHandler) GetProfile(c *fiber.Ctx) error {
	userID, studentID, classID, ok, resp := profileArgs(c)
	if !ok {
		return resp
	}
	out, err := h.svc.GetStudentProfile(h.ctx(c), userID, studentID, classID)
	return insightOK(c, out, err)
}

// GetAssignments GET /teachers/me/student-insights/:studentId/assignments?class_id=&page=&page_size=
func (h *StudentInsightHandler) GetAssignments(c *fiber.Ctx) error {
	userID, studentID, classID, ok, resp := profileArgs(c)
	if !ok {
		return resp
	}
	out, err := h.svc.GetStudentAssignments(h.ctx(c), userID, studentID, classID, c.QueryInt("page", 1), c.QueryInt("page_size", 20))
	return insightOK(c, out, err)
}

// GetAttendance GET /teachers/me/student-insights/:studentId/attendance?class_id=&page=&page_size=
func (h *StudentInsightHandler) GetAttendance(c *fiber.Ctx) error {
	userID, studentID, classID, ok, resp := profileArgs(c)
	if !ok {
		return resp
	}
	out, err := h.svc.GetStudentAttendance(h.ctx(c), userID, studentID, classID, c.QueryInt("page", 1), c.QueryInt("page_size", 20))
	return insightOK(c, out, err)
}

// GetGrades GET /teachers/me/student-insights/:studentId/grades?class_id=
func (h *StudentInsightHandler) GetGrades(c *fiber.Ctx) error {
	userID, studentID, classID, ok, resp := profileArgs(c)
	if !ok {
		return resp
	}
	out, err := h.svc.GetStudentGrades(h.ctx(c), userID, studentID, classID)
	return insightOK(c, out, err)
}

// GetProgress GET /teachers/me/student-insights/:studentId/progress?class_id=
func (h *StudentInsightHandler) GetProgress(c *fiber.Ctx) error {
	userID, studentID, classID, ok, resp := profileArgs(c)
	if !ok {
		return resp
	}
	out, err := h.svc.GetStudentProgress(h.ctx(c), userID, studentID, classID)
	return insightOK(c, out, err)
}

// GetEvaluations GET /teachers/me/student-insights/:studentId/ai-evaluations?class_id=&page=&page_size=
func (h *StudentInsightHandler) GetEvaluations(c *fiber.Ctx) error {
	userID, studentID, classID, ok, resp := profileArgs(c)
	if !ok {
		return resp
	}
	out, err := h.svc.GetStudentEvaluations(h.ctx(c), userID, studentID, classID, c.QueryInt("page", 1), c.QueryInt("page_size", 20))
	return insightOK(c, out, err)
}

// ===== Ngưỡng =====

func parseThresholdBody(c *fiber.Ctx) (dto.AlertThresholdValuesDTO, bool, error) {
	var req dto.AlertThresholdValuesDTO
	if len(c.Body()) > 0 {
		if err := c.BodyParser(&req); err != nil {
			return req, false, c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_INVALID_REQUEST", "message": "Dữ liệu gửi lên không hợp lệ."})
		}
	}
	if errs := utils.ValidateStruct(req); len(errs) > 0 {
		return req, false, absenceValidationFailed(c, errs)
	}
	return req, true, nil
}

// GetMyThresholds GET /teachers/me/alert-thresholds
func (h *StudentInsightHandler) GetMyThresholds(c *fiber.Ctx) error {
	userID, ok := getAuthUserID(c)
	if !ok {
		return insightUnauthorized(c)
	}
	out, err := h.svc.GetTeacherThresholds(h.ctx(c), userID)
	return insightOK(c, out, err)
}

// PutMyThresholds PUT /teachers/me/alert-thresholds
func (h *StudentInsightHandler) PutMyThresholds(c *fiber.Ctx) error {
	userID, ok := getAuthUserID(c)
	if !ok {
		return insightUnauthorized(c)
	}
	req, ok, resp := parseThresholdBody(c)
	if !ok {
		return resp
	}
	out, err := h.svc.PutTeacherThresholds(h.ctx(c), userID, req)
	return insightOK(c, out, err)
}

func classPathArgs(c *fiber.Ctx) (uuid.UUID, uuid.UUID, bool, error) {
	userID, ok := getAuthUserID(c)
	if !ok {
		return uuid.Nil, uuid.Nil, false, insightUnauthorized(c)
	}
	classID, ok, resp := pathUUID(c, "classId", "ID lớp học không hợp lệ.")
	return userID, classID, ok, resp
}

// ClassThresholds GET|PUT|DELETE /teachers/me/alert-thresholds/classes/:classId
func (h *StudentInsightHandler) GetClassThresholds(c *fiber.Ctx) error {
	userID, classID, ok, resp := classPathArgs(c)
	if !ok {
		return resp
	}
	out, err := h.svc.GetClassThresholds(h.ctx(c), userID, classID)
	return insightOK(c, out, err)
}

func (h *StudentInsightHandler) PutClassThresholds(c *fiber.Ctx) error {
	userID, classID, ok, resp := classPathArgs(c)
	if !ok {
		return resp
	}
	req, ok, resp := parseThresholdBody(c)
	if !ok {
		return resp
	}
	out, err := h.svc.PutClassThresholds(h.ctx(c), userID, classID, req)
	return insightOK(c, out, err)
}

func (h *StudentInsightHandler) DeleteClassThresholds(c *fiber.Ctx) error {
	userID, classID, ok, resp := classPathArgs(c)
	if !ok {
		return resp
	}
	out, err := h.svc.DeleteClassThresholds(h.ctx(c), userID, classID)
	return insightOK(c, out, err)
}

func studentPathArgs(c *fiber.Ctx) (uuid.UUID, uuid.UUID, uuid.UUID, bool, error) {
	userID, classID, ok, resp := classPathArgs(c)
	if !ok {
		return uuid.Nil, uuid.Nil, uuid.Nil, false, resp
	}
	studentID, ok, resp := pathUUID(c, "studentId", "ID học viên không hợp lệ.")
	return userID, classID, studentID, ok, resp
}

// StudentThresholds GET|PUT|DELETE /teachers/me/alert-thresholds/classes/:classId/students/:studentId
func (h *StudentInsightHandler) GetStudentThresholds(c *fiber.Ctx) error {
	userID, classID, studentID, ok, resp := studentPathArgs(c)
	if !ok {
		return resp
	}
	out, err := h.svc.GetStudentThresholds(h.ctx(c), userID, classID, studentID)
	return insightOK(c, out, err)
}

func (h *StudentInsightHandler) PutStudentThresholds(c *fiber.Ctx) error {
	userID, classID, studentID, ok, resp := studentPathArgs(c)
	if !ok {
		return resp
	}
	req, ok, resp := parseThresholdBody(c)
	if !ok {
		return resp
	}
	out, err := h.svc.PutStudentThresholds(h.ctx(c), userID, classID, studentID, req)
	return insightOK(c, out, err)
}

func (h *StudentInsightHandler) DeleteStudentThresholds(c *fiber.Ctx) error {
	userID, classID, studentID, ok, resp := studentPathArgs(c)
	if !ok {
		return resp
	}
	out, err := h.svc.DeleteStudentThresholds(h.ctx(c), userID, classID, studentID)
	return insightOK(c, out, err)
}

// GetMyLearningStreak GET /student/learning-streak
func (h *StudentInsightHandler) GetMyLearningStreak(c *fiber.Ctx) error {
	userID, ok := getAuthUserID(c)
	if !ok {
		return insightUnauthorized(c)
	}
	out, err := h.svc.GetMyLearningStreak(h.ctx(c), userID)
	return insightOK(c, out, err)
}

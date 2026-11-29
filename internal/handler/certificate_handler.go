package handler

import (
	"errors"
	"net/url"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

type CertificateHandler struct {
	service service.CertificateServiceInterface
	// permChecker: tính isAdmin cho GetCertificateByID (admin hệ thống xem được chứng chỉ bất kỳ).
	// nil = không ai là admin (fail-closed).
	permChecker *middleware.PermissionChecker
}

func NewCertificateHandler(service service.CertificateServiceInterface, permChecker *middleware.PermissionChecker) *CertificateHandler {
	return &CertificateHandler{service: service, permChecker: permChecker}
}

func (h *CertificateHandler) IssueCertificate(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized",
		})
	}

	var body struct {
		CourseID     string `json:"course_id"`
		EnrollmentID string `json:"enrollment_id"`
	}
	if err := c.BodyParser(&body); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid request body",
			"error":   err.Error(),
		})
	}

	courseID, err := uuid.Parse(body.CourseID)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid course ID",
			"error":   err.Error(),
		})
	}

	enrollmentID, err := uuid.Parse(body.EnrollmentID)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid enrollment ID",
			"error":   err.Error(),
		})
	}

	certificate, err := h.service.IssueCertificate(c.Context(), userID, courseID, enrollmentID)
	if err != nil {
		// Discord #1: đã cấp -> 409 ALREADY_ISSUED kèm id chứng chỉ có sẵn; lỗi nghiệp vụ khác (404/400) giữ đúng
		// status + code; lỗi còn lại (DB) là 500 chung, không lộ err.Error().
		var issued *service.CertificateAlreadyIssuedError
		if errors.As(err, &issued) {
			return c.Status(fiber.StatusConflict).JSON(fiber.Map{
				"code":    service.CertificateAlreadyIssuedCode,
				"message": issued.Error(),
				"data":    fiber.Map{"certificate_id": issued.CertificateID},
			})
		}
		return RespondServiceError(c, err, "Failed to issue certificate")
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"message": "Certificate issued successfully",
		"data":    certificate,
	})
}

func (h *CertificateHandler) GetMyCertificates(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized",
		})
	}

	page := c.QueryInt("page", 1)
	pageSize := c.QueryInt("page_size", 20)

	certificates, err := h.service.GetMyCertificates(c.Context(), userID, page, pageSize)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to retrieve certificates",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Certificates retrieved successfully",
		"data":    certificates,
	})
}

func (h *CertificateHandler) GetCertificateByID(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid certificate ID",
			"error":   err.Error(),
		})
	}

	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized",
		})
	}

	// Quyền xem (chủ / admin / phụ huynh liên kết active) kiểm ở service; không được xem và không
	// tồn tại cùng trả 404 (ErrCertificateNotFound) để tránh IDOR.
	isAdmin := isAdminActor(c, h.permChecker, userID)
	certificate, err := h.service.GetCertificateByID(c.Context(), id, userID, isAdmin)
	if err != nil {
		return RespondServiceError(c, err, "Failed to retrieve certificate")
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Certificate retrieved successfully",
		"data":    certificate,
	})
}

func (h *CertificateHandler) VerifyCertificate(c *fiber.Ctx) error {
	// Q9-PG-09: fiber không giải mã %XX của tham số đường dẫn, nên "CERT-1%20" tới đây còn nguyên "%20" và không bao giờ
	// khớp. Giải mã MỘT lần rồi bỏ khoảng trắng đầu/cuối (mã dán từ email hay kèm khoảng trắng).
	number, unescapeErr := url.PathUnescape(c.Params("number"))
	if unescapeErr != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Certificate number is malformed",
		})
	}
	number = utils.NormalizeCertificateNumber(number) // Q10-PG-05: thêm ký tự vô hình/NBSP
	if number == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Certificate number is required",
		})
	}

	result, err := h.service.VerifyCertificate(c.Context(), number)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"message": "Certificate not found",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Certificate verified",
		"data":    result,
	})
}

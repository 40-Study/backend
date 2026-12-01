package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	rabbitmq_queue "study.com/v1/internal/queue/rabbitmq"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

type CertificateServiceInterface interface {
	IssueCertificate(ctx context.Context, userID, courseID, enrollmentID uuid.UUID) (*dto.CertificateResponseDTO, error)
	GetMyCertificates(ctx context.Context, userID uuid.UUID, page, pageSize int) (*dto.CertificateListDTO, error)
	// GetCertificateByID: viewerID/isAdmin quyết định ai được xem — chủ chứng chỉ, admin hệ thống,
	// phụ huynh có liên kết active với học viên. Còn lại trả ErrCertificateNotFound (404).
	GetCertificateByID(ctx context.Context, id, viewerID uuid.UUID, isAdmin bool) (*dto.CertificateResponseDTO, error)
	VerifyCertificate(ctx context.Context, number string) (*dto.VerifyCertificateResponseDTO, error)
}

type CertificateEnrollmentRepository interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.Enrollment, error)
	// GetByUserID (A4, QA vòng 2): liệt kê ghi danh của học viên để cấp bù chứng chỉ cho khoá đã
	// hoàn thành — xem issueMissingCertificates.
	GetByUserID(ctx context.Context, userID uuid.UUID, page, pageSize int) ([]model.Enrollment, int64, error)
}

type CertificateService struct {
	repo           repository.CertificateRepositoryInterface
	enrollmentRepo CertificateEnrollmentRepository
	redis          *redis.Client
	rabbitMQ       *rabbitmq_queue.RabbitMQService
	// parentLinks: cho phụ huynh đã liên kết active xem chứng chỉ của con. nil = không phụ huynh nào
	// được xem (fail-closed) — nối qua SetParentLinkChecker.
	parentLinks CertificateParentLinkChecker
	// pdf: lưu/ký file PDF chứng chỉ (certificate_pdf_service.go). nil = không có PDF (certificate_url như cũ).
	pdf *certificatePDFFiles
}

// CertificateParentLinkChecker trả true khi parentID đang là phụ huynh có liên kết ACTIVE của
// studentID (ParentStudentRepository.HasActiveParent).
type CertificateParentLinkChecker interface {
	HasActiveParent(ctx context.Context, parentID, studentID uuid.UUID) (bool, error)
}

// SetParentLinkChecker nối kiểm tra liên kết phụ huynh-học viên.
func (s *CertificateService) SetParentLinkChecker(c CertificateParentLinkChecker) {
	s.parentLinks = c
}

// ErrCertificateNotFound gộp "chứng chỉ không tồn tại / đã thu hồi" và "người gọi không được xem"
// thành MỘT lỗi 404 — không cho dò sự tồn tại chứng chỉ của người khác theo id.
var ErrCertificateNotFound = apperr.NotFound("Certificate not found")

// Lỗi nghiệp vụ của IssueCertificate (Discord #1): trước đây là errors.New thường nên handler trả 400 cho mọi
// trường hợp, kể cả lỗi DB. Mã lỗi theo contract mobile (NOT_ELIGIBLE / ALREADY_ISSUED, không tiền tố ERR_).
// Chưa đủ điều kiện dùng 400, không 422: web (api-client) bỏ code/message của 422.
var (
	ErrCertificateEnrollmentNotFound = apperr.NotFound("Enrollment not found")
	// Giữ nguyên câu cũ: web (lib/error-messages.ts) dịch theo đúng chuỗi này.
	ErrCertificateCourseNotCompleted = apperr.BadRequestCode("NOT_ELIGIBLE",
		"course must be completed before issuing a certificate")
)

// CertificateAlreadyIssuedCode: mã 409 khi khoá đã có chứng chỉ; response kèm data.certificate_id.
const CertificateAlreadyIssuedCode = "ALREADY_ISSUED"

// CertificateAlreadyIssuedError: khoá đã có chứng chỉ (409). Mang id chứng chỉ hiện có để client mở luôn chứng chỉ đó
// (contract mobile), nên không dùng được KnownError trơn (không có chỗ cho data).
type CertificateAlreadyIssuedError struct {
	CertificateID uuid.UUID
}

func (e *CertificateAlreadyIssuedError) Error() string {
	return "certificate already issued for this course"
}

func NewCertificateService(
	repo repository.CertificateRepositoryInterface,
	enrollmentRepo CertificateEnrollmentRepository,
	redis *redis.Client,
	rabbitMQ *rabbitmq_queue.RabbitMQService,
) *CertificateService {
	return &CertificateService{
		repo:           repo,
		enrollmentRepo: enrollmentRepo,
		redis:          redis,
		rabbitMQ:       rabbitMQ,
	}
}

const (
	certVerifyCachePrefix = "cert_verify:"
	certCacheTTL          = 30 * time.Minute
)

// CertificateGenerationMessage is pushed to RabbitMQ for PDF generation
type CertificateGenerationMessage struct {
	CertificateID     uuid.UUID `json:"certificate_id"`
	UserID            uuid.UUID `json:"user_id"`
	CourseID          uuid.UUID `json:"course_id"`
	CertificateNumber string    `json:"certificate_number"`
	UserName          string    `json:"user_name"`
	CourseName        string    `json:"course_name"`
	IssuedAt          time.Time `json:"issued_at"`
}

func (s *CertificateService) IssueCertificate(ctx context.Context, userID, courseID, enrollmentID uuid.UUID) (*dto.CertificateResponseDTO, error) {
	if s.enrollmentRepo == nil {
		return nil, errors.New("enrollment repository unavailable")
	}

	enrollment, err := s.enrollmentRepo.GetByID(ctx, enrollmentID)
	if err != nil {
		return nil, fmt.Errorf("get enrollment: %w", err)
	}
	// Discord #1: ghi danh không có và ghi danh của người khác/khoá khác gộp chung 404 (luật repo: không cho dò sự
	// tồn tại ghi danh của người khác theo id). Lỗi DB ở trên giữ là lỗi thường -> handler trả 500 chung.
	if enrollment == nil || enrollment.UserID != userID || enrollment.CourseID != courseID {
		return nil, ErrCertificateEnrollmentNotFound
	}
	if enrollment.CompletedAt == nil {
		return nil, ErrCertificateCourseNotCompleted
	}

	// The database also enforces this invariant to close concurrent request races.
	existing, err := s.repo.GetCertificateByCourseAndUser(ctx, courseID, userID)
	if err != nil {
		return nil, fmt.Errorf("check existing certificate: %w", err)
	}
	if existing != nil {
		// Chứng chỉ bị thu hồi do hoàn tiền: học viên mua lại và học xong lần nữa thì cấp lại đúng
		// số cũ (unique index chỉ cho một dòng cho mỗi user+course), không tạo dòng mới.
		if reinstated, err := s.reinstateRevoked(ctx, existing, enrollment); err != nil {
			return nil, err
		} else if reinstated {
			if loaded, _ := s.repo.GetCertificateByID(ctx, existing.ID); loaded != nil {
				return s.mapCertToDTO(ctx, loaded), nil
			}
		}
		return nil, &CertificateAlreadyIssuedError{CertificateID: existing.ID}
	}

	cert, err := s.createCertificate(ctx, userID, courseID, enrollmentID)
	if err != nil {
		return nil, err
	}
	certNumber := cert.CertificateNumber
	now := cert.IssuedAt

	loaded, _ := s.repo.GetCertificateByID(ctx, cert.ID)
	if loaded != nil {
		return s.mapCertToDTO(ctx, loaded), nil
	}
	return &dto.CertificateResponseDTO{
		ID:                cert.ID,
		UserID:            userID,
		CourseID:          courseID,
		EnrollmentID:      enrollmentID,
		CertificateNumber: certNumber,
		IssuedAt:          now,
		CreatedAt:         cert.CreatedAt,
	}, nil
}

// createCertificate ghi một chứng chỉ mới rồi đẩy việc tạo PDF sang RabbitMQ. Nơi gọi chịu trách
// nhiệm kiểm tra ghi danh đã hoàn thành và chưa có chứng chỉ.
func (s *CertificateService) createCertificate(ctx context.Context, userID, courseID, enrollmentID uuid.UUID) (*model.Certificate, error) {
	certNumber := fmt.Sprintf("CERT-%s-%s", time.Now().Format("20060102"), uuid.New().String()[:8])
	now := time.Now()

	cert := &model.Certificate{
		UserID:            userID,
		CourseID:          courseID,
		EnrollmentID:      enrollmentID,
		CertificateNumber: certNumber,
		IssuedAt:          now,
	}

	if err := s.repo.CreateCertificate(ctx, cert); err != nil {
		return nil, err
	}

	// Push PDF generation to RabbitMQ (long-running task)
	if s.rabbitMQ != nil {
		loaded, _ := s.repo.GetCertificateByID(ctx, cert.ID)
		if loaded != nil {
			msg := CertificateGenerationMessage{
				CertificateID:     cert.ID,
				UserID:            userID,
				CourseID:          courseID,
				CertificateNumber: certNumber,
				IssuedAt:          now,
			}
			if loaded.User.FullName != nil {
				msg.UserName = *loaded.User.FullName
			} else {
				msg.UserName = loaded.User.UserName
			}
			msg.CourseName = loaded.Course.Title

			data, _ := json.Marshal(msg)
			if err := s.rabbitMQ.PublishMessage(ctx, "certificate", "certificate.generate", data); err != nil {
				log.Printf("[certificate] Failed to publish generation task: %v", err)
			}
		}
	}
	return cert, nil
}

// certificateBackfillPageSize: số ghi danh đọc mỗi trang khi quét cấp bù chứng chỉ.
const certificateBackfillPageSize = 100

// issueMissingCertificates (A4, QA vòng 2, N14): trước đây chứng chỉ KHÔNG BAO GIỜ tự cấp — chỉ có
// POST /certificates mà web không gọi ở đâu, nên học viên học xong 100% vẫn thấy "chưa có chứng
// chỉ". Hàm này cấp chứng chỉ cho mọi ghi danh đã hoàn thành (completed_at do recalculateProgress
// đặt khi tiến độ chạm 100%) mà chưa có chứng chỉ.
//
// Vì sao cấp ở đây (lúc đọc danh sách) thay vì ngay trong UpdateLessonProgress: nối
// EnrollmentService với CertificateService phải sửa app/services.go, file ngoài phạm vi lane A.
// Cấp lúc đọc vẫn đúng với người dùng (danh sách luôn đủ khi họ mở ra xem), idempotent, và cấp bù
// luôn cho người đã hoàn thành TRƯỚC bản vá này.
//
// Idempotent: kiểm tra chứng chỉ có sẵn trước khi tạo; hai request song song cùng tạo thì unique
// index (user_id, course_id) chặn bản thứ hai — lỗi đó được coi là "đã có", đọc lại để xác nhận.
func (s *CertificateService) issueMissingCertificates(ctx context.Context, userID uuid.UUID) error {
	if s.enrollmentRepo == nil {
		return nil
	}
	for page := 1; ; page++ {
		enrollments, total, err := s.enrollmentRepo.GetByUserID(ctx, userID, page, certificateBackfillPageSize)
		if err != nil {
			return fmt.Errorf("list enrollments: %w", err)
		}
		for i := range enrollments {
			e := &enrollments[i]
			if e.CompletedAt == nil {
				continue
			}
			if err := s.ensureCertificate(ctx, e); err != nil {
				return err
			}
		}
		if len(enrollments) == 0 || int64(page*certificateBackfillPageSize) >= total {
			return nil
		}
	}
}

// ensureCertificate tạo chứng chỉ cho một ghi danh đã hoàn thành nếu chưa có. Không lỗi khi đã có.
func (s *CertificateService) ensureCertificate(ctx context.Context, e *model.Enrollment) error {
	existing, err := s.repo.GetCertificateByCourseAndUser(ctx, e.CourseID, e.UserID)
	if err != nil {
		return fmt.Errorf("check existing certificate: %w", err)
	}
	if existing != nil {
		_, err := s.reinstateRevoked(ctx, existing, e)
		return err
	}
	if _, err := s.createCertificate(ctx, e.UserID, e.CourseID, e.ID); err != nil {
		// Thua race với request song song: unique index đã có bản ghi -> coi như đã cấp.
		again, lookupErr := s.repo.GetCertificateByCourseAndUser(ctx, e.CourseID, e.UserID)
		if lookupErr == nil && again != nil {
			return nil
		}
		return fmt.Errorf("issue certificate for enrollment %s: %w", e.ID, err)
	}
	return nil
}

// reinstateRevoked cấp lại chứng chỉ đã bị thu hồi (hoàn tiền) — chỉ khi ghi danh e đã hoàn thành
// SAU thời điểm thu hồi, tức học viên đã mua lại rồi học xong lần nữa (mua lại đặt completed_at về
// nil, xem completeOrderFulfillment). Chứng chỉ chưa thu hồi thì không làm gì. Trả true khi vừa cấp
// lại. Giữ nguyên số chứng chỉ, chỉ gắn ghi danh mới và đặt lại ngày cấp.
func (s *CertificateService) reinstateRevoked(ctx context.Context, cert *model.Certificate, e *model.Enrollment) (bool, error) {
	if cert.RevokedAt == nil {
		return false, nil
	}
	if e.CompletedAt == nil || !e.CompletedAt.After(*cert.RevokedAt) {
		return false, nil
	}
	cert.RevokedAt = nil
	cert.EnrollmentID = e.ID
	cert.IssuedAt = time.Now()
	// Ngày cấp đổi nên PDF cũ sai ngày: xoá key để lần đọc sau dựng lại.
	cert.CertificateURL = nil
	if err := s.repo.UpdateCertificate(ctx, cert); err != nil {
		return false, fmt.Errorf("reinstate certificate %s: %w", cert.ID, err)
	}
	return true, nil
}

// InvalidateCertificateVerifyCache xoá cache tra cứu công khai của các số chứng chỉ vừa thu hồi để
// trang verify không còn báo "hợp lệ" tới 30 phút sau hoàn tiền. redis nil = không có cache.
func InvalidateCertificateVerifyCache(ctx context.Context, rdb *redis.Client, numbers []string) {
	if rdb == nil || len(numbers) == 0 {
		return
	}
	keys := make([]string, len(numbers))
	for i, n := range numbers {
		keys[i] = certVerifyCachePrefix + strings.ToLower(n)
	}
	if err := rdb.Del(ctx, keys...).Err(); err != nil {
		log.Printf("[certificate] không xoá được cache tra cứu của %d chứng chỉ vừa thu hồi: %v", len(keys), err)
	}
}

func (s *CertificateService) GetMyCertificates(ctx context.Context, userID uuid.UUID, page, pageSize int) (*dto.CertificateListDTO, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 50 {
		pageSize = 10
	}

	if err := s.issueMissingCertificates(ctx, userID); err != nil {
		return nil, err
	}

	certs, total, err := s.repo.GetCertificatesByUserID(ctx, userID, page, pageSize)
	if err != nil {
		return nil, err
	}

	data := make([]dto.CertificateResponseDTO, len(certs))
	for i := range certs {
		data[i] = *s.mapCertToDTO(ctx, &certs[i])
	}

	return &dto.CertificateListDTO{Data: data, Total: total, Page: page, PageSize: pageSize}, nil
}

func (s *CertificateService) GetCertificateByID(ctx context.Context, id, viewerID uuid.UUID, isAdmin bool) (*dto.CertificateResponseDTO, error) {
	cert, err := s.repo.GetCertificateByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("get certificate %s: %w", id, err)
	}
	// Đã thu hồi (hoàn tiền) coi như không tồn tại với chủ sở hữu: không xem, không tải được nữa.
	if cert == nil || cert.RevokedAt != nil {
		return nil, ErrCertificateNotFound
	}
	if !s.canViewCertificate(ctx, cert.UserID, viewerID, isAdmin) {
		return nil, ErrCertificateNotFound
	}
	return s.mapCertToDTO(ctx, cert), nil
}

// canViewCertificate: chủ chứng chỉ, admin hệ thống, hoặc phụ huynh có liên kết active với chủ.
// Lỗi khi tra liên kết phụ huynh = không được xem (fail-closed, cùng luật với quiz attempt).
func (s *CertificateService) canViewCertificate(ctx context.Context, ownerID, viewerID uuid.UUID, isAdmin bool) bool {
	if viewerID == ownerID || isAdmin {
		return true
	}
	if s.parentLinks == nil {
		return false
	}
	linked, err := s.parentLinks.HasActiveParent(ctx, viewerID, ownerID)
	return err == nil && linked
}

func (s *CertificateService) VerifyCertificate(ctx context.Context, number string) (*dto.VerifyCertificateResponseDTO, error) {
	// QA6-PG-05: bỏ khoảng trắng và gộp kiểu chữ để mọi cách gõ cùng một số dùng chung một khoá cache.
	// Q10-PG-05: cả ký tự vô hình (zero-width, BOM) và NBSP dán từ app chat.
	number = utils.NormalizeCertificateNumber(number)
	// Check cache
	if s.redis != nil {
		cacheKey := certVerifyCachePrefix + strings.ToLower(number)
		cached, err := s.redis.Get(ctx, cacheKey).Result()
		if err == nil {
			var result dto.VerifyCertificateResponseDTO
			if json.Unmarshal([]byte(cached), &result) == nil {
				return &result, nil
			}
		}
	}

	cert, err := s.repo.GetCertificateByNumber(ctx, number)
	if err != nil {
		return nil, err
	}
	if cert == nil {
		result := &dto.VerifyCertificateResponseDTO{
			Valid:             false,
			CertificateNumber: number,
		}
		return result, nil
	}
	if cert.RevokedAt != nil {
		// Không cache và không trả tên/khoá học: trang công khai chỉ cần biết mã này đã bị thu hồi.
		return &dto.VerifyCertificateResponseDTO{Valid: false, Revoked: true, CertificateNumber: cert.CertificateNumber}, nil
	}

	userName := cert.User.UserName
	if cert.User.FullName != nil {
		userName = *cert.User.FullName
	}

	result := &dto.VerifyCertificateResponseDTO{
		Valid:             true,
		CertificateNumber: cert.CertificateNumber,
		UserName:          userName,
		CourseName:        cert.Course.Title,
		IssuedAt:          cert.IssuedAt,
	}

	// Cache
	if s.redis != nil {
		if data, err := json.Marshal(result); err == nil {
			s.redis.Set(ctx, certVerifyCachePrefix+strings.ToLower(number), data, certCacheTTL)
		}
	}

	return result, nil
}

// SetupCertificateQueues sets up RabbitMQ queues for certificate generation
func (s *CertificateService) SetupCertificateQueues() error {
	if s.rabbitMQ == nil {
		return fmt.Errorf("RabbitMQ not available")
	}

	if err := s.rabbitMQ.SetupQueue("certificate", "certificate.generate", "certificate.generate"); err != nil {
		return fmt.Errorf("setup certificate queue: %w", err)
	}
	return nil
}

// mapCertToDTO: certificate_url là presigned URL của PDF (dựng lười lần đầu), xem certificatePDFURL.
func (s *CertificateService) mapCertToDTO(ctx context.Context, c *model.Certificate) *dto.CertificateResponseDTO {
	userName := c.User.UserName
	if c.User.FullName != nil {
		userName = *c.User.FullName
	}

	out := &dto.CertificateResponseDTO{
		ID:                c.ID,
		UserID:            c.UserID,
		UserName:          userName,
		CourseID:          c.CourseID,
		CourseName:        c.Course.Title,
		EnrollmentID:      c.EnrollmentID,
		CertificateNumber: c.CertificateNumber,
		IssuedAt:          c.IssuedAt,
		CreatedAt:         c.CreatedAt,
	}
	out.CertificateURL, out.CertificateURLExpiresAt = s.certificatePDFURL(ctx, c)
	return out
}

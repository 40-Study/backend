package service

import (
	"context"
	"errors"
	"log"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/config"
	"study.com/v1/internal/constants"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	rabbitmq_queue "study.com/v1/internal/queue/rabbitmq"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

// ErrParentInvitationDisabled (Q9-PG-01, #158 L3): PARENT_INVITATION_DAILY_LIMIT=0 đặt tường minh nghĩa là tắt tính năng mời
// phụ huynh -> 403 ERR_FEATURE_DISABLED, không giả làm "đã hết hạn mức".
var ErrParentInvitationDisabled = apperr.ForbiddenCode("ERR_FEATURE_DISABLED", "Tính năng mời phụ huynh đang tạm tắt.")

// ErrParentInvitationDailyLimit (Q10 #159): học sinh đã dùng hết hạn mức lời mời phụ huynh trong 24 giờ -> 429
// ERR_INVITATION_DAILY_LIMIT (câu tiếng Việt giữ nguyên) để web nhận biết theo mã, không đoán theo câu chữ.
var ErrParentInvitationDailyLimit = apperr.TooManyRequestsCode("ERR_INVITATION_DAILY_LIMIT", "Bạn đã đạt giới hạn gửi lời mời phụ huynh trong ngày. Vui lòng thử lại sau 24 giờ.")

type ParentInvitationServiceInterface interface {
	InviteParent(ctx context.Context, studentUserID uuid.UUID, req dto.InviteParentRequestDto) (*dto.InviteParentResponseDto, error)
	ValidateInvitationToken(ctx context.Context, token string) (*model.ParentInvitation, error)
	RespondToInvitation(ctx context.Context, invitationID uuid.UUID, parentUserID uuid.UUID, action string) error
	GetPendingInvitations(ctx context.Context, parentUserID uuid.UUID) ([]dto.PendingInvitationDto, error)
	GetSentInvitations(ctx context.Context, studentUserID uuid.UUID) ([]model.ParentInvitation, error)
	RevokeInvitation(ctx context.Context, invitationID uuid.UUID, studentID uuid.UUID) error
	LinkInvitationToNewUser(ctx context.Context, email string, userID uuid.UUID) error
}

type ParentInvitationService struct {
	cfg                *config.Config
	redisClient        *redis.Client
	invitationRepo     repository.ParentInvitationRepositoryInterface
	parentStudentRepo  repository.ParentStudentRepositoryInterface
	userRepo           repository.UserRepositoryInterface
	userSystemRoleRepo repository.UserSystemRoleRepositoryInterface
	rabbitMQ           *rabbitmq_queue.RabbitMQService
}

func NewParentInvitationService(
	cfg *config.Config,
	redisClient *redis.Client,
	invitationRepo repository.ParentInvitationRepositoryInterface,
	parentStudentRepo repository.ParentStudentRepositoryInterface,
	userRepo repository.UserRepositoryInterface,
	userSystemRoleRepo repository.UserSystemRoleRepositoryInterface,
) *ParentInvitationService {
	return &ParentInvitationService{
		cfg:                cfg,
		redisClient:        redisClient,
		invitationRepo:     invitationRepo,
		parentStudentRepo:  parentStudentRepo,
		userRepo:           userRepo,
		userSystemRoleRepo: userSystemRoleRepo,
	}
}

// SetRabbitMQ inject RabbitMQ service sau khi khởi tạo (tránh circular dep)
func (s *ParentInvitationService) SetRabbitMQ(rabbitMQ *rabbitmq_queue.RabbitMQService) {
	s.rabbitMQ = rabbitMQ
}

func (s *ParentInvitationService) InviteParent(
	ctx context.Context,
	studentUserID uuid.UUID,
	req dto.InviteParentRequestDto,
) (*dto.InviteParentResponseDto, error) {
	if s.cfg.ParentInvitationDailyLimit == 0 {
		return nil, ErrParentInvitationDisabled
	}
	// QA8 PG-01 (C18): email tài khoản luôn lưu chữ thường, nên lời mời lưu đúng dạng đó để LinkInvitationToNewUser khớp.
	req.Email = utils.NormalizeEmail(req.Email)
	count_key := constants.KeyParentInviteRateLimit(studentUserID)
	countInt := int64(0)
	count, err := s.redisClient.Get(ctx, count_key).Result()
	if err == redis.Nil {
		countInt = 0
	} else if err != nil {
		return nil, err
	} else {
		countInt, err = strconv.ParseInt(count, 10, 64)
		if err != nil {
			return nil, err
		}
	}
	if countInt >= int64(s.cfg.ParentInvitationDailyLimit) {
		return nil, ErrParentInvitationDailyLimit
	}
	student, err := s.userRepo.FindUserByID(ctx, studentUserID)
	if err != nil {
		return nil, err
	}
	// Cho phép tự mời chính mình nếu account có role PARENT
	// (1 người vừa là student vừa là parent trên cùng hệ thống)
	if utils.NompareEmails(student.Email, req.Email) {
		hasParentRole := false
		roles, _ := s.userSystemRoleRepo.FindByUserIDWithDetails(ctx, studentUserID, "active")
		for _, r := range roles {
			if r.SystemRole.Name == "PARENT" {
				hasParentRole = true
				break
			}
		}
		if !hasParentRole {
			return &dto.InviteParentResponseDto{
				Status:       "error",
				Message:      "Bạn không thể tự mời bản thân làm phụ huynh",
				ParentExists: false,
			}, nil
		}
	}

	// Tìm invitation xem đã gửi chưa
	invitation, err := s.invitationRepo.FindPendingByStudentAndEmail(ctx, studentUserID, req.Email)
	if err != nil {
		return nil, err
	}
	if invitation != nil {
		return &dto.InviteParentResponseDto{
			Status:       "error",
			Message:      "Đã có lời mời đang chờ hoặc đã gửi tới email này. Vui lòng kiểm tra lại.",
			ParentExists: false,
			InvitationID: invitation.ID,
		}, nil
	}
	// kiểm tra phụ huynh đã có TK chưa
	parent, err := s.userRepo.FindUserByEmail(ctx, req.Email)
	if err != nil {
		return nil, err
	}
	// Nếu đã có TK, kiểm tra xem đã có quan hệ phụ huynh - học sinh chưa
	var inviteeUserID *uuid.UUID
	if parent != nil {
		relation, err := s.parentStudentRepo.FindByParentAndStudent(ctx, parent.ID, studentUserID)
		if err != nil {
			return nil, err
		}
		// Chỉ quan hệ ĐANG active mới là "đã liên kết": sau khi một bên huỷ liên kết (dòng
		// 'revoked', QA vòng 2 lane E) học sinh phải mời lại được.
		if relation != nil && relation.Status == model.ParentStudentStatusActive {
			return &dto.InviteParentResponseDto{
				Status:       "error",
				Message:      "Phụ huynh đã có tài khoản và đã được liên kết với học sinh này.",
				ParentExists: true,
			}, nil
		}
		inviteeUserID = &parent.ID
	}
	token, tokenHash, tokenErr := utils.GenerateSecureToken() // 32 bytes hex encode -> 64 chars
	if tokenErr != nil {
		return nil, tokenErr
	}
	expiresAt := time.Now().Add(7 * 24 * time.Hour)
	// Tạo mới invitation
	newInvitation := &model.ParentInvitation{
		StudentUserID: studentUserID,
		InviteeEmail:  req.Email,
		InviteeUserID: inviteeUserID,
		Relationship:  req.Relationship,
		Status:        model.ParentInvitationStatusInvited,
		TokenHash:     tokenHash,
		ExpiresAt:     expiresAt,
		Message:       req.Message,
		InvitationID:  nil,
	}
	err = s.invitationRepo.Create(ctx, newInvitation)
	if err != nil {
		return nil, err
	}

	limitCount, err := s.redisClient.Incr(ctx, count_key).Result()
	if err != nil {
		return nil, err
	}
	if limitCount == 1 {
		if err := s.redisClient.Expire(ctx, count_key, 24*time.Hour).Err(); err != nil {
			return nil, err
		}
	}

	// Đẩy vào RabbitMQ queue → worker sẽ gửi email + bắn notification
	if s.rabbitMQ != nil {
		msg := rabbitmq_queue.InvitationSendMessage{
			InvitationID: newInvitation.ID,
			StudentID:    studentUserID,
			StudentName:  student.UserName,
			InviteeEmail: req.Email,
			Relationship: req.Relationship,
			Token:        token,
			Message:      req.Message,
			CreatedAt:    time.Now(),
		}
		if err := s.rabbitMQ.PublishMessage(ctx, rabbitmq_queue.InvitationExchange, rabbitmq_queue.InvitationSendKey, msg); err != nil {
			log.Printf("[ParentInvitation] Failed to publish to queue, fallback to sync: %v", err)
			go utils.SendInvitationEmail(s.cfg, req.Email, student.UserName, req.Relationship, token)
		}
	} else {
		// Fallback: không có RabbitMQ → gửi sync như cũ
		go utils.SendInvitationEmail(s.cfg, req.Email, student.UserName, req.Relationship, token)
	}

	return &dto.InviteParentResponseDto{
		Status:       "success",
		Message:      "Đã gửi lời mời phụ huynh thành công.",
		ParentExists: parent != nil,
		InvitationID: newInvitation.ID,
	}, nil
}

func (s *ParentInvitationService) ValidateInvitationToken(ctx context.Context, token string) (*model.ParentInvitation, error) {
	tokenHash := utils.HashToken(token)
	invitation, err := s.invitationRepo.FindByTokenHash(ctx, tokenHash)
	if err != nil {
		return nil, err
	}
	return invitation, nil
}

// RespondToInvitation xử lý khi phụ huynh click accept hoặc reject trong email
func (s *ParentInvitationService) RespondToInvitation(
	ctx context.Context,
	invitationID uuid.UUID,
	parentUserID uuid.UUID,
	action string, // "accept" hoặc "reject"
) error {
	invitation, err := s.invitationRepo.FindByID(ctx, invitationID)
	if err != nil {
		return err
	}
	if invitation == nil {
		return errInvitationNotFound
	}
	// check xem lời mời có đang ỏw trạng thái pending hoặc invited hay không
	if invitation.Status != model.ParentInvitationStatusPending && invitation.Status != model.ParentInvitationStatusInvited {
		return errInvitationNotActive
	}
	// check xem lời mời có hết hạn hay không
	if invitation.ExpiresAt.Before(time.Now()) {
		invitation.Status = model.ParentInvitationStatusExpired
		now := time.Now()
		err := s.invitationRepo.UpdateStatus(ctx, invitation.ID, model.ParentInvitationStatusExpired, &now)
		if err != nil {
			return err
		}
		invitation.RespondedAt = &now
		return errInvitationExpired
	}
	// Lời mời có dành cho người đang bấm không. Review PR #81 vòng 2, B-1: lời mời gửi tới email chưa
	// có tài khoản (InviteeUserID nil) trước đây ai biết ID cũng chấp nhận được (ID lộ qua
	// /invitations/validate/:token), kể cả tài khoản phụ của phụ huynh vừa bị con huỷ liên kết. Nay
	// người bấm phải có đúng email được mời VÀ đang giữ vai PARENT; sai điều kiện nào cũng cùng một
	// lỗi, không nói lý do.
	if ok, err := s.isInvitee(ctx, invitation, parentUserID); err != nil {
		return err
	} else if !ok {
		return errInvitationNotForYou
	}

	// Frontend gửi "accept" / "reject", map sang status tương ứng
	// case reject
	if action == "reject" {
		now := time.Now()
		if err := s.invitationRepo.UpdateStatus(ctx, invitation.ID, model.ParentInvitationStatusRejected, &now); err != nil {
			return err
		}
		// Đẩy event vào queue → worker gửi noti cho student
		s.publishInvitationEvent(ctx, invitation.ID, invitation.StudentUserID, invitation.InviteeEmail, parentUserID, "rejected")
		return nil
	}

	// case accept
	if action != "accept" {
		return errInvitationInvalidAction
	}
	now := time.Now()
	// Review PR #81 vòng 2, B-2: đọc-rồi-ghi dòng quan hệ chạy trong transaction giữ CÙNG khoá theo
	// cặp với ParentLinkService (Respond/revoke), nên luồng lời mời và luồng yêu cầu không còn cùng
	// chèn dòng cho một cặp (trước đây bên thua nhận 23505 -> 500).
	var revokedAfterInvite bool
	err = s.parentStudentRepo.RunLocked(ctx, pairLockKey(parentUserID, invitation.StudentUserID), func(ps repository.ParentStudentRepositoryInterface) error {
		var err error
		revokedAfterInvite, err = activateRelationFromInvitation(ctx, ps, invitation, parentUserID, now)
		return err
	})
	if err != nil {
		return err
	}
	if revokedAfterInvite {
		if err := s.invitationRepo.UpdateStatus(ctx, invitation.ID, model.ParentInvitationStatusRevoked, &now); err != nil {
			log.Printf("[ParentInvitation] không đánh dấu được lời mời %s là revoked: %v", invitation.ID, err)
		}
		return errors.New("lời mời không còn hiệu lực vì liên kết đã bị huỷ sau khi mời, học sinh cần gửi lời mời mới")
	}
	// update trạng thái lời mời thành accepted
	if err := s.invitationRepo.UpdateStatus(ctx, invitation.ID, model.ParentInvitationStatusAccepted, &now); err != nil {
		return err
	}

	// Đẩy event vào queue → worker gửi noti cho student
	s.publishInvitationEvent(ctx, invitation.ID, invitation.StudentUserID, invitation.InviteeEmail, parentUserID, "accepted")

	return nil
}

// Lỗi nghiệp vụ của /invitations/*: có HTTP status và code ổn định để client rẽ nhánh (trước đây là errors.New, handler trả
// 400 kèm câu lỗi thô cho mọi trường hợp).
var (
	// errInvitationNotForYou — một lỗi chung cho mọi trường hợp người bấm không phải người được mời.
	errInvitationNotForYou       = apperr.ForbiddenCode("INVITATION_NOT_FOR_YOU", "Lời mời này không dành cho bạn")
	errInvitationNotFound        = apperr.NotFound("Lời mời không tồn tại")
	errInvitationNotActive       = apperr.ConflictCode("INVITATION_NOT_ACTIVE", "Lời mời đã được phản hồi hoặc không còn hiệu lực")
	errInvitationExpired         = apperr.ConflictCode("INVITATION_EXPIRED", "Lời mời đã hết hạn")
	errInvitationInvalidAction   = apperr.BadRequestCode("ERR_VALIDATION", "Hành động không hợp lệ, chỉ chấp nhận accept hoặc reject")
	errInvitationRevokeForbidden = apperr.ForbiddenCode("INVITATION_NOT_OWNER", "Bạn không có quyền thu hồi lời mời này")
	errInvitationNotRevocable    = apperr.ConflictCode("INVITATION_NOT_ACTIVE", "Lời mời đã được phản hồi hoặc không còn hiệu lực, không thể thu hồi")
)

// isInvitee: lời mời gắn tài khoản thì so id; lời mời theo email thì người bấm phải có email đó
// (chuẩn hoá hoa/thường, khoảng trắng) và đang giữ vai PARENT.
func (s *ParentInvitationService) isInvitee(ctx context.Context, invitation *model.ParentInvitation, userID uuid.UUID) (bool, error) {
	if invitation.InviteeUserID != nil {
		return *invitation.InviteeUserID == userID, nil
	}
	user, err := s.userRepo.FindUserByID(ctx, userID)
	if err != nil || user == nil {
		return false, err
	}
	if normalizeLinkEmail(user.Email) != normalizeLinkEmail(invitation.InviteeEmail) {
		return false, nil
	}
	roles, err := s.userSystemRoleRepo.FindByUserIDWithDetails(ctx, userID, model.UserSystemRoleStatusActive)
	if err != nil {
		return false, err
	}
	for _, r := range roles {
		if r.SystemRole != nil && r.SystemRole.Name == roleParent {
			return true, nil
		}
	}
	return false, nil
}

// activateRelationFromInvitation tạo hoặc kích hoạt lại quan hệ của cặp; chạy trong RunLocked.
// Trả revokedAfterInvite=true (không ghi gì) nếu liên kết bị huỷ SAU KHI lời mời được tạo.
func activateRelationFromInvitation(ctx context.Context, ps repository.ParentStudentRepositoryInterface,
	invitation *model.ParentInvitation, parentUserID uuid.UUID, now time.Time) (bool, error) {
	// Cặp này từng liên kết rồi bị huỷ (hoặc đã liên kết qua yêu cầu của phụ huynh): kích hoạt lại
	// dòng cũ thay vì chèn dòng thứ hai — uq_parent_student_relations_pair chặn trùng cặp.
	existing, err := ps.FindByParentAndStudent(ctx, parentUserID, invitation.StudentUserID)
	if err != nil {
		return false, err
	}
	if existing == nil {
		return false, ps.CreateRelation(ctx, &model.ParentStudentRelation{
			ParentUserID:       parentUserID,
			StudentUserID:      invitation.StudentUserID,
			Relationship:       invitation.Relationship,
			Status:             model.ParentStudentStatusActive,
			CanViewProgress:    true,
			CanViewGrades:      true,
			CanViewAttendance:  true,
			CanContactTeachers: true,
			CanMakePayments:    true,
			CanManageAccount:   false,
			ConfirmedAt:        &now,
			ConfirmedBy:        &invitation.Relationship,
		})
	}
	if existing.Status == model.ParentStudentStatusActive {
		return false, nil
	}
	// Review PR #81, MAJOR-2: liên kết bị huỷ SAU KHI lời mời được tạo nghĩa là lời mời này đã mất
	// hiệu lực — chấp nhận nó sẽ liên kết lại mà con không đồng ý lần nữa. (Huỷ liên kết qua
	// ParentLinkService đã thu hồi lời mời; kiểm này chặn cả dữ liệu cũ và đường huỷ khác.)
	revokedAt := existing.UpdatedAt
	if existing.RevokedAt != nil {
		revokedAt = *existing.RevokedAt
	}
	if revokedAt.After(invitation.CreatedAt) {
		return true, nil
	}
	// MINOR-6: kích hoạt lại thì đặt lại đủ quyền như một liên kết mới, không giữ quyền cũ.
	existing.Relationship = invitation.Relationship
	existing.Status = model.ParentStudentStatusActive
	existing.CanViewProgress, existing.CanViewGrades, existing.CanViewAttendance = true, true, true
	existing.CanContactTeachers, existing.CanMakePayments, existing.CanManageAccount = true, true, false
	existing.ConfirmedAt, existing.ConfirmedBy = &now, &invitation.Relationship
	existing.RevokedAt, existing.RevokedBy = nil, nil
	return false, ps.SaveRelation(ctx, existing)
}

// publishInvitationEvent đẩy event accept/reject vào RabbitMQ
func (s *ParentInvitationService) publishInvitationEvent(ctx context.Context, invitationID, studentID uuid.UUID, parentEmail string, parentUserID uuid.UUID, action string) {
	if s.rabbitMQ == nil {
		return
	}

	parentName := parentEmail
	parent, err := s.userRepo.FindUserByID(ctx, parentUserID)
	if err == nil && parent != nil {
		if parent.FullName != nil {
			parentName = *parent.FullName
		} else {
			parentName = parent.UserName
		}
	}

	msg := rabbitmq_queue.InvitationEventMessage{
		InvitationID: invitationID,
		StudentID:    studentID,
		ParentName:   parentName,
		ParentEmail:  parentEmail,
		Action:       action,
		CreatedAt:    time.Now(),
	}
	if err := s.rabbitMQ.PublishMessage(ctx, rabbitmq_queue.InvitationExchange, rabbitmq_queue.InvitationEventKey, msg); err != nil {
		log.Printf("[ParentInvitation] Failed to publish event: %v", err)
	}
}

// GetPendingInvitations: lời mời phụ huynh (người đăng nhập) còn phải phản hồi, chưa quá hạn, kèm học viên đã mời.
func (s *ParentInvitationService) GetPendingInvitations(ctx context.Context, parentUserID uuid.UUID) ([]dto.PendingInvitationDto, error) {
	invitations, err := s.invitationRepo.FindPendingByInviteeUserID(ctx, parentUserID)
	if err != nil {
		return nil, err
	}
	out := make([]dto.PendingInvitationDto, 0, len(invitations))
	for _, inv := range invitations {
		item := dto.PendingInvitationDto{
			ID:            inv.ID,
			StudentUserID: inv.StudentUserID,
			Relationship:  inv.Relationship,
			Status:        inv.Status,
			Message:       inv.Message,
			CreatedAt:     inv.CreatedAt,
			ExpiresAt:     inv.ExpiresAt,
		}
		if inv.Student != nil {
			item.Student = &dto.InvitationStudentDto{
				ID:        inv.Student.ID,
				UserName:  inv.Student.UserName,
				FullName:  inv.Student.FullName,
				AvatarURL: inv.Student.AvatarURL,
			}
		}
		out = append(out, item)
	}
	return out, nil
}

// GetSentInvitations: lời mời học viên đã gửi. Lời mời còn invited/pending nhưng đã quá expires_at được trả là expired (DB
// chỉ đổi trạng thái khi có người phản hồi), để client không hiện nó như đang chờ.
func (s *ParentInvitationService) GetSentInvitations(ctx context.Context, studentUserID uuid.UUID) ([]model.ParentInvitation, error) {
	invitations, err := s.invitationRepo.FindByStudentUserID(ctx, studentUserID)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	for i := range invitations {
		inv := &invitations[i]
		if (inv.Status == model.ParentInvitationStatusInvited || inv.Status == model.ParentInvitationStatusPending) && !inv.ExpiresAt.After(now) {
			inv.Status = model.ParentInvitationStatusExpired
		}
	}
	return invitations, nil
}

func (s *ParentInvitationService) RevokeInvitation(ctx context.Context, invitationID uuid.UUID, studentID uuid.UUID) error {
	invitation, err := s.invitationRepo.FindByID(ctx, invitationID)
	if err != nil {
		return err
	}
	if invitation == nil {
		return errInvitationNotFound
	}
	if invitation.StudentUserID != studentID {
		return errInvitationRevokeForbidden
	}

	// pending hoặc invited mới được thu hồi
	if invitation.Status != model.ParentInvitationStatusPending && invitation.Status != model.ParentInvitationStatusInvited {
		return errInvitationNotRevocable
	}
	now := time.Now()
	// update trạng thái lời mời thành revoked
	if err := s.invitationRepo.UpdateStatus(ctx, invitation.ID, model.ParentInvitationStatusRevoked, &now); err != nil {
		return err
	}
	return nil
}

// Auth Service sau khi phụ huynh mới tạo TK (Register hoặc OAuth) sẽ gọi API này để link lời mời với TK mới tạo
func (s *ParentInvitationService) LinkInvitationToNewUser(ctx context.Context, email string, userID uuid.UUID) error {
	invitations, err := s.invitationRepo.FindInvitedByEmail(ctx, email)
	if err != nil {
		return err
	}
	if len(invitations) == 0 {
		return nil // Không có lời mời nào - bình thường, không phải lỗi
	}
	now := time.Now()
	for _, invitation := range invitations {
		if invitation.Status == model.ParentInvitationStatusInvited {
			if err := s.invitationRepo.UpdateInviteeUserID(ctx, invitation.ID, userID); err != nil {
				return err
			}
			if err := s.invitationRepo.UpdateStatus(ctx, invitation.ID, model.ParentInvitationStatusPending, &now); err != nil {
				return err
			}
		}
	}
	return nil
}

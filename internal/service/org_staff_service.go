package service

// org_staff_service.go: hồ sơ nhân sự của tổ chức. Quyền: xem = ORG_STAFF_VIEW/MANAGE, ghi = ORG_STAFF_MANAGE, kiểm
// bằng orgStaffAccess (org role trong ĐÚNG tổ chức, tổ chức hết hạn phí sàn chỉ đọc). Hồ sơ chỉ tạo cho người đã là thành viên
// active của tổ chức.

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

type OrgStaffService struct {
	repo   *repository.OrgStaffRepository
	access orgStaffAccess
}

func NewOrgStaffService(repo *repository.OrgStaffRepository, orgs orgMemberLookup, authz ClassAuthorizer) *OrgStaffService {
	return &OrgStaffService{repo: repo, access: orgStaffAccess{orgs: orgs, authz: authz}}
}

// cleanText: bỏ khoảng trắng hai đầu; rỗng -> nil; quá max ký tự (tính theo rune) -> 400.
func cleanText(v *string, max int, label string) (*string, error) {
	if v == nil {
		return nil, nil
	}
	t := strings.TrimSpace(*v)
	if t == "" {
		return nil, nil
	}
	if utf8.RuneCountInString(t) > max {
		return nil, apperr.BadRequest(label + " quá dài.")
	}
	return &t, nil
}

func validStatus(s string, allowed []string) bool {
	for _, a := range allowed {
		if s == a {
			return true
		}
	}
	return false
}

// staffFields: kiểm và chuẩn hoá các trường dùng chung của tạo / sửa hồ sơ.
func staffFields(title, dept, note *string, joinedAt *string, status, fallbackStatus string, p *model.OrgStaffProfile) error {
	var err error
	if p.Title, err = cleanText(title, 150, "Chức danh"); err != nil {
		return err
	}
	if p.Department, err = cleanText(dept, 150, "Bộ môn"); err != nil {
		return err
	}
	if p.Note, err = cleanText(note, 2000, "Ghi chú"); err != nil {
		return err
	}
	p.JoinedAt = nil
	if joinedAt != nil && strings.TrimSpace(*joinedAt) != "" {
		d, perr := parseOrgDate(*joinedAt)
		if perr != nil {
			return apperr.BadRequest("Ngày vào không hợp lệ (định dạng YYYY-MM-DD).")
		}
		p.JoinedAt = &d
	}
	if status == "" {
		status = fallbackStatus
	}
	if !validStatus(status, model.OrgStaffStatuses) {
		return apperr.BadRequest("Trạng thái không hợp lệ (active, on_leave, inactive).")
	}
	p.Status = status
	return nil
}

func (s *OrgStaffService) Create(ctx context.Context, actor OrgActor, orgID uuid.UUID, req dto.OrgStaffCreateRequest) (*dto.OrgStaffResponse, error) {
	if err := s.access.require(ctx, actor, orgID, orgStaffWritePerms, true); err != nil {
		return nil, err
	}
	if req.UserID == uuid.Nil {
		return nil, apperr.BadRequest("Thiếu người dùng của hồ sơ.")
	}
	p := &model.OrgStaffProfile{OrganizationID: orgID, UserID: req.UserID, CreatedBy: &actor.UserID}
	if err := staffFields(req.Title, req.Department, req.Note, req.JoinedAt, req.Status, model.OrgStaffActive, p); err != nil {
		return nil, err
	}
	member, err := s.access.orgs.ActiveOrgMemberExists(ctx, req.UserID, orgID)
	if err != nil {
		return nil, err
	}
	if !member {
		return nil, ErrOrgStaffNotMember
	}
	if err := s.repo.Create(ctx, p); err != nil {
		if errors.Is(err, repository.ErrOrgStaffDuplicate) {
			return nil, ErrOrgStaffExists
		}
		return nil, err
	}
	return s.get(ctx, orgID, p.ID)
}

func (s *OrgStaffService) Update(ctx context.Context, actor OrgActor, orgID, id uuid.UUID, req dto.OrgStaffUpdateRequest) (*dto.OrgStaffResponse, error) {
	if err := s.access.require(ctx, actor, orgID, orgStaffWritePerms, true); err != nil {
		return nil, err
	}
	p, err := s.repo.Get(ctx, orgID, id)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, ErrOrgStaffNotFound
	}
	if err := staffFields(req.Title, req.Department, req.Note, req.JoinedAt, req.Status, p.Status, p); err != nil {
		return nil, err
	}
	if err := s.repo.Save(ctx, p); err != nil {
		return nil, err
	}
	return s.get(ctx, orgID, id)
}

// Delete: hồ sơ còn hợp đồng thì 409 (xoá hợp đồng trước, hoặc chuyển sang inactive).
func (s *OrgStaffService) Delete(ctx context.Context, actor OrgActor, orgID, id uuid.UUID) error {
	if err := s.access.require(ctx, actor, orgID, orgStaffWritePerms, true); err != nil {
		return err
	}
	p, err := s.repo.Get(ctx, orgID, id)
	if err != nil {
		return err
	}
	if p == nil {
		return ErrOrgStaffNotFound
	}
	n, err := s.repo.ContractCount(ctx, id)
	if err != nil {
		return err
	}
	if n > 0 {
		return ErrOrgStaffHasContact
	}
	return s.repo.Delete(ctx, orgID, id)
}

func (s *OrgStaffService) Get(ctx context.Context, actor OrgActor, orgID, id uuid.UUID) (*dto.OrgStaffResponse, error) {
	if err := s.access.require(ctx, actor, orgID, orgStaffReadPerms, false); err != nil {
		return nil, err
	}
	return s.get(ctx, orgID, id)
}

func (s *OrgStaffService) get(ctx context.Context, orgID, id uuid.UUID) (*dto.OrgStaffResponse, error) {
	row, err := s.repo.GetRow(ctx, orgID, id)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ErrOrgStaffNotFound
	}
	out := staffToDTO(*row)
	return &out, nil
}

func (s *OrgStaffService) List(ctx context.Context, actor OrgActor, orgID uuid.UUID, status, department, keyword string, page, pageSize int) (*dto.OrgStaffListResponse, error) {
	if err := s.access.require(ctx, actor, orgID, orgStaffReadPerms, false); err != nil {
		return nil, err
	}
	if status != "" && !validStatus(status, model.OrgStaffStatuses) {
		return nil, apperr.BadRequest("Trạng thái không hợp lệ (active, on_leave, inactive).")
	}
	page, pageSize = utils.NormalizePagination(page, pageSize)
	rows, total, err := s.repo.List(ctx, orgID, status, strings.TrimSpace(department), keyword, page, pageSize)
	if err != nil {
		return nil, err
	}
	items := make([]dto.OrgStaffResponse, len(rows))
	for i := range rows {
		items[i] = staffToDTO(rows[i])
	}
	return &dto.OrgStaffListResponse{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}

func staffToDTO(r repository.OrgStaffRow) dto.OrgStaffResponse {
	return dto.OrgStaffResponse{
		ID: r.ID, OrganizationID: r.OrganizationID, UserID: r.UserID,
		FullName: r.FullName, UserName: r.UserName, Email: r.Email, AvatarURL: r.AvatarURL,
		Title: r.Title, Department: r.Department, JoinedAt: formatOrgDatePtr(r.JoinedAt),
		Status: r.Status, Note: r.Note, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

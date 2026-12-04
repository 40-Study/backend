package service

// org_contract_service.go: hợp đồng của nhân sự. Quyền: xem = ORG_CONTRACTS_VIEW/MANAGE, ghi = ORG_CONTRACTS_MANAGE;
// nhân sự luôn xem được hợp đồng của CHÍNH mình (chỉ đọc) dù không có quyền tổ chức nào. Hợp đồng đã chấm dứt không sửa nữa.

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

type OrgContractService struct {
	repo   *repository.OrgContractRepository
	staff  *repository.OrgStaffRepository
	access orgStaffAccess
	store  attachmentObjectStore
	bucket string
	now    func() time.Time
}

func NewOrgContractService(repo *repository.OrgContractRepository, staff *repository.OrgStaffRepository, orgs orgMemberLookup,
	authz ClassAuthorizer, store attachmentObjectStore, bucket string) *OrgContractService {
	return &OrgContractService{repo: repo, staff: staff, access: orgStaffAccess{orgs: orgs, authz: authz}, store: store, bucket: bucket, now: time.Now}
}

// contractFields: kiểm và chuẩn hoá nội dung hợp đồng (dùng chung tạo / sửa).
func contractFields(req dto.OrgContractRequest, c *model.OrgContract) error {
	if !validStatus(req.ContractType, model.OrgContractTypes) {
		return apperr.BadRequest("Loại hợp đồng không hợp lệ (full_time, visiting, collaborator).")
	}
	if !validStatus(req.PayScheme, model.OrgPaySchemes) {
		return apperr.BadRequest("Cách trả công không hợp lệ (monthly_salary, per_session, revenue_share).")
	}
	start, err := parseOrgDate(req.StartDate)
	if err != nil {
		return apperr.BadRequest("Ngày bắt đầu không hợp lệ (định dạng YYYY-MM-DD).")
	}
	var end *time.Time
	if req.EndDate != nil && strings.TrimSpace(*req.EndDate) != "" {
		e, err := parseOrgDate(*req.EndDate)
		if err != nil {
			return apperr.BadRequest("Ngày kết thúc không hợp lệ (định dạng YYYY-MM-DD).")
		}
		if e.Before(start) {
			return apperr.BadRequest("Ngày kết thúc phải sau hoặc bằng ngày bắt đầu.")
		}
		end = &e
	}
	amount, percent := req.Amount, req.RevenueSharePercent
	switch req.PayScheme {
	case model.OrgPayRevenueShare:
		if !percent.IsPositive() || percent.GreaterThan(decimal.NewFromInt(100)) {
			return apperr.BadRequest("Tỷ lệ doanh thu phải lớn hơn 0 và không quá 100%.")
		}
		amount = decimal.Zero
	default:
		if !amount.IsPositive() {
			return apperr.BadRequest("Mức lương / đơn giá buổi phải lớn hơn 0.")
		}
		percent = decimal.Zero
	}
	note, err := cleanText(req.Note, 2000, "Ghi chú")
	if err != nil {
		return err
	}
	c.ContractType, c.PayScheme, c.StartDate, c.EndDate = req.ContractType, req.PayScheme, start, end
	c.Amount, c.RevenueSharePercent, c.Note = amount, percent, note
	return nil
}

func (s *OrgContractService) Create(ctx context.Context, actor OrgActor, orgID uuid.UUID, req dto.OrgContractRequest) (*dto.OrgContractResponse, error) {
	if err := s.access.require(ctx, actor, orgID, orgContractWritePerms, true); err != nil {
		return nil, err
	}
	c := &model.OrgContract{OrganizationID: orgID, StaffProfileID: req.StaffProfileID, Status: model.OrgContractActive, CreatedBy: &actor.UserID}
	if err := contractFields(req, c); err != nil {
		return nil, err
	}
	profile, err := s.staff.Get(ctx, orgID, req.StaffProfileID)
	if err != nil {
		return nil, err
	}
	if profile == nil {
		return nil, ErrOrgStaffNotFound
	}
	if err := s.repo.Create(ctx, c); err != nil {
		return nil, err
	}
	return s.row(ctx, orgID, c.ID)
}

func (s *OrgContractService) Update(ctx context.Context, actor OrgActor, orgID, id uuid.UUID, req dto.OrgContractRequest) (*dto.OrgContractResponse, error) {
	if err := s.access.require(ctx, actor, orgID, orgContractWritePerms, true); err != nil {
		return nil, err
	}
	c, err := s.repo.Get(ctx, orgID, id)
	if err != nil {
		return nil, err
	}
	if c == nil {
		return nil, ErrOrgContractNotFound
	}
	if c.Status == model.OrgContractTerminated {
		return nil, ErrOrgContractTerminated
	}
	if err := contractFields(req, c); err != nil {
		return nil, err
	}
	if err := s.repo.Save(ctx, c); err != nil {
		return nil, err
	}
	return s.row(ctx, orgID, id)
}

// Terminate: chấm dứt hợp đồng (không xoá, giữ lịch sử). Chấm dứt lại hợp đồng đã chấm dứt không đổi gì.
func (s *OrgContractService) Terminate(ctx context.Context, actor OrgActor, orgID, id uuid.UUID) (*dto.OrgContractResponse, error) {
	if err := s.access.require(ctx, actor, orgID, orgContractWritePerms, true); err != nil {
		return nil, err
	}
	c, err := s.repo.Get(ctx, orgID, id)
	if err != nil {
		return nil, err
	}
	if c == nil {
		return nil, ErrOrgContractNotFound
	}
	if c.Status != model.OrgContractTerminated {
		now := s.now()
		c.Status, c.TerminatedAt = model.OrgContractTerminated, &now
		if err := s.repo.Save(ctx, c); err != nil {
			return nil, err
		}
	}
	return s.row(ctx, orgID, id)
}

// Delete: xoá hợp đồng và tệp đính kèm (tệp xoá sau bản ghi, lỗi chỉ log).
func (s *OrgContractService) Delete(ctx context.Context, actor OrgActor, orgID, id uuid.UUID) error {
	if err := s.access.require(ctx, actor, orgID, orgContractWritePerms, true); err != nil {
		return err
	}
	c, err := s.repo.Get(ctx, orgID, id)
	if err != nil {
		return err
	}
	if c == nil {
		return ErrOrgContractNotFound
	}
	if err := s.repo.Delete(ctx, orgID, id); err != nil {
		return err
	}
	s.removeObject(ctx, c.FileKey)
	return nil
}

// visible: người gọi xem được hợp đồng row (quyền tổ chức, hoặc là chủ hồ sơ). Không được -> 403 như nhau cho hợp đồng người
// khác lẫn hợp đồng không tồn tại, để không lộ sự tồn tại của hợp đồng.
func (s *OrgContractService) visible(ctx context.Context, actor OrgActor, orgID uuid.UUID, row *repository.OrgContractRow) error {
	ok, err := s.access.allowed(ctx, actor, orgID, orgContractReadPerms)
	if err != nil || ok {
		return err
	}
	if row != nil && row.UserID == actor.UserID {
		live, err := s.access.orgs.OrganizationActive(ctx, orgID)
		if err != nil {
			return err
		}
		if live {
			return nil
		}
	}
	return ErrOrgForbidden
}

func (s *OrgContractService) Get(ctx context.Context, actor OrgActor, orgID, id uuid.UUID) (*dto.OrgContractResponse, error) {
	row, err := s.repo.GetRow(ctx, orgID, id)
	if err != nil {
		return nil, err
	}
	if err := s.visible(ctx, actor, orgID, row); err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ErrOrgContractNotFound
	}
	out := s.toDTO(*row)
	return &out, nil
}

func (s *OrgContractService) row(ctx context.Context, orgID, id uuid.UUID) (*dto.OrgContractResponse, error) {
	row, err := s.repo.GetRow(ctx, orgID, id)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ErrOrgContractNotFound
	}
	out := s.toDTO(*row)
	return &out, nil
}

// OrgContractListQuery: tham số danh sách hợp đồng. Expiry: "expiring_soon" | "expired".
type OrgContractListQuery struct {
	StaffProfileID *uuid.UUID
	Status         string
	ContractType   string
	Expiry         string
	Page, PageSize int
}

func (s *OrgContractService) list(ctx context.Context, orgID uuid.UUID, q OrgContractListQuery, userID *uuid.UUID) (*dto.OrgContractListResponse, error) {
	if q.Status != "" && q.Status != model.OrgContractActive && q.Status != model.OrgContractTerminated {
		return nil, apperr.BadRequest("Trạng thái hợp đồng không hợp lệ (active, terminated).")
	}
	if q.ContractType != "" && !validStatus(q.ContractType, model.OrgContractTypes) {
		return nil, apperr.BadRequest("Loại hợp đồng không hợp lệ.")
	}
	if q.Expiry != "" && q.Expiry != "expiring_soon" && q.Expiry != "expired" {
		return nil, apperr.BadRequest("Bộ lọc hạn không hợp lệ (expiring_soon, expired).")
	}
	page, pageSize := utils.NormalizePagination(q.Page, q.PageSize)
	rows, total, err := s.repo.List(ctx, orgID, repository.OrgContractFilter{
		StaffProfileID: q.StaffProfileID, UserID: userID, Status: q.Status, ContractType: q.ContractType, Expiry: q.Expiry,
		Today: orgToday(s.now()), WindowDays: OrgContractExpiringDays, Page: page, PageSize: pageSize,
	})
	if err != nil {
		return nil, err
	}
	items := make([]dto.OrgContractResponse, len(rows))
	for i := range rows {
		items[i] = s.toDTO(rows[i])
	}
	return &dto.OrgContractListResponse{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}

// List: tất cả hợp đồng của tổ chức (cần quyền xem hợp đồng).
func (s *OrgContractService) List(ctx context.Context, actor OrgActor, orgID uuid.UUID, q OrgContractListQuery) (*dto.OrgContractListResponse, error) {
	if err := s.access.require(ctx, actor, orgID, orgContractReadPerms, false); err != nil {
		return nil, err
	}
	return s.list(ctx, orgID, q, nil)
}

// ListMine: hợp đồng của CHÍNH người gọi trong tổ chức (không cần quyền tổ chức, chỉ cần tổ chức còn hoạt động).
func (s *OrgContractService) ListMine(ctx context.Context, actor OrgActor, orgID uuid.UUID, q OrgContractListQuery) (*dto.OrgContractListResponse, error) {
	live, err := s.access.orgs.OrganizationActive(ctx, orgID)
	if err != nil {
		return nil, err
	}
	if !live {
		return nil, ErrOrgForbidden
	}
	q.StaffProfileID = nil
	return s.list(ctx, orgID, q, &actor.UserID)
}

// Summary: số hợp đồng cho thẻ cảnh báo ở trang tổng quan.
func (s *OrgContractService) Summary(ctx context.Context, actor OrgActor, orgID uuid.UUID) (*dto.OrgContractSummary, error) {
	if err := s.access.require(ctx, actor, orgID, orgContractReadPerms, false); err != nil {
		return nil, err
	}
	active, soon, expired, err := s.repo.Summary(ctx, orgID, orgToday(s.now()), OrgContractExpiringDays)
	if err != nil {
		return nil, err
	}
	return &dto.OrgContractSummary{Active: active, ExpiringSoon: soon, Expired: expired, WindowDays: OrgContractExpiringDays}, nil
}

// expiryState: trạng thái hạn của hợp đồng tại ngày today (00:00 UTC). Hợp đồng đã chấm dứt không còn cảnh báo.
func expiryState(c model.OrgContract, today time.Time) (string, *int) {
	if c.Status == model.OrgContractTerminated {
		return "terminated", nil
	}
	if c.EndDate == nil {
		return "none", nil
	}
	days := int(c.EndDate.Sub(today).Hours() / 24)
	switch {
	case days < 0:
		return "expired", &days
	case days <= OrgContractExpiringDays:
		return "expiring_soon", &days
	}
	return "ok", &days
}

func (s *OrgContractService) toDTO(r repository.OrgContractRow) dto.OrgContractResponse {
	state, days := expiryState(r.OrgContract, orgToday(s.now()))
	return dto.OrgContractResponse{
		ID: r.ID, OrganizationID: r.OrganizationID, StaffProfileID: r.StaffProfileID, UserID: r.UserID, StaffName: r.StaffName,
		ContractType: r.ContractType, StartDate: formatOrgDate(r.StartDate), EndDate: formatOrgDatePtr(r.EndDate),
		PayScheme: r.PayScheme, Amount: r.Amount, RevenueSharePercent: r.RevenueSharePercent,
		Status: r.Status, TerminatedAt: r.TerminatedAt, ExpiryState: state, DaysUntilExpiry: days,
		HasFile: r.FileKey != nil, FileName: r.FileName, FileSizeBytes: r.FileSizeBytes, Note: r.Note,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

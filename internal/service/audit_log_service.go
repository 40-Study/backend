package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

const (
	auditDefaultPageSize = 20
	auditMaxPageSize     = 100
	// Giới hạn độ dài cột (xem model.AuditLog): cắt thay vì để INSERT lỗi và mất cả dòng nhật ký.
	auditMaxTargetTypeLen = 40
	auditMaxTargetIDLen   = 64
	auditMaxIPLen         = 45
	// auditMaxTargetNameLen: tên đối tượng lưu trong metadata (target_name) bị cắt ở độ dài này.
	auditMaxTargetNameLen = 255
)

// auditSensitiveKey: khoá metadata bị loại (không phân biệt hoa thường) — nhật ký không bao giờ
// được chứa mật khẩu/token/bí mật dù handler lỡ đưa vào SetAuditMeta.
var auditSensitiveKey = regexp.MustCompile(`(?i)password|token|secret|authorization`)

// vnZone: ngày thuần YYYY-MM-DD của bộ lọc hiểu theo giờ Việt Nam (UTC+7, không có DST) — cùng
// múi giờ DSN của app (TimeZone=Asia/Ho_Chi_Minh), không phụ thuộc tzdata của máy chạy.
var vnZone = time.FixedZone("ICT", 7*60*60)

// InvalidAuditFilterError: bộ lọc GET /admin/audit-logs sai định dạng -> handler trả 400
// INVALID_FILTER. Field là tên tham số query (tập cố định, an toàn để đưa vào message).
type InvalidAuditFilterError struct{ Field string }

func (e *InvalidAuditFilterError) Error() string { return "invalid audit filter: " + e.Field }

// ErrAuditEntryInvalid: Record nhận entry thiếu actor/action (lỗi lập trình ở nơi gắn middleware).
var ErrAuditEntryInvalid = errors.New("audit entry requires actor and action")

type AuditLogServiceInterface interface {
	Record(ctx context.Context, entry model.AuditEntry) error
	List(ctx context.Context, f dto.AuditLogFilterDTO) (dto.AuditLogListDTO, error)
	Actions() []string
	// ListForOrganization (GD0 B0c): như List nhưng ÉP chỉ dòng của orgID (client không ghi đè được) và mã hành động
	// lọc phải thuộc model.OrgAuditActions.
	ListForOrganization(ctx context.Context, orgID uuid.UUID, f dto.AuditLogFilterDTO) (dto.AuditLogListDTO, error)
	// OrgActions: bản sao model.OrgAuditActions cho ô lọc của nhật ký tổ chức.
	OrgActions() []string
}

type AuditLogService struct {
	repo repository.AuditLogRepositoryInterface
}

func NewAuditLogService(repo repository.AuditLogRepositoryInterface) *AuditLogService {
	return &AuditLogService{repo: repo}
}

// AuditTargetName (QA5-A02, contract C4) cho middleware.Audit: tên người đọc được của đối tượng đích. id không phải UUID
// hay loại chưa có tên trả "" (không lỗi): đó là "không biết tên", web rơi về id.
func (s *AuditLogService) AuditTargetName(ctx context.Context, targetType, targetID string) (string, error) {
	id, err := uuid.Parse(targetID)
	if err != nil {
		return "", nil
	}
	name, err := s.repo.TargetName(ctx, targetType, id)
	if err != nil {
		return "", err
	}
	return truncateRunes(strings.TrimSpace(name), auditMaxTargetNameLen), nil
}

// Actions trả bản sao SSOT model.AuditActions (caller sửa không ảnh hưởng SSOT).
func (s *AuditLogService) Actions() []string {
	return append([]string{}, model.AuditActions...)
}

// OrgActions trả bản sao model.OrgAuditActions.
func (s *AuditLogService) OrgActions() []string {
	return append([]string{}, model.OrgAuditActions...)
}

func (s *AuditLogService) Record(ctx context.Context, e model.AuditEntry) error {
	if e.ActorID == uuid.Nil || strings.TrimSpace(e.Action) == "" {
		return ErrAuditEntryInvalid
	}
	row := &model.AuditLog{
		ActorID:    e.ActorID,
		Action:     e.Action,
		TargetType: truncateRunes(e.TargetType, auditMaxTargetTypeLen),
		StatusCode: e.StatusCode,
	}
	if e.OrganizationID != nil && *e.OrganizationID != uuid.Nil {
		org := *e.OrganizationID
		row.OrganizationID = &org
	}
	if e.TargetID != "" {
		row.TargetID = strPtr(truncateRunes(e.TargetID, auditMaxTargetIDLen))
	}
	if e.IP != "" {
		row.IP = strPtr(truncateRunes(e.IP, auditMaxIPLen))
	}
	if clean := sanitizeAuditMetadata(e.Metadata); len(clean) > 0 {
		raw, err := json.Marshal(clean)
		if err != nil {
			return fmt.Errorf("audit metadata: %w", err)
		}
		row.Metadata = raw
	}
	return s.repo.Create(ctx, row)
}

func (s *AuditLogService) List(ctx context.Context, q dto.AuditLogFilterDTO) (dto.AuditLogListDTO, error) {
	f, err := parseAuditFilter(q, model.AuditActions)
	if err != nil {
		return dto.AuditLogListDTO{}, err
	}
	return s.list(ctx, f)
}

func (s *AuditLogService) ListForOrganization(ctx context.Context, orgID uuid.UUID, q dto.AuditLogFilterDTO) (dto.AuditLogListDTO, error) {
	if orgID == uuid.Nil {
		return dto.AuditLogListDTO{}, &InvalidAuditFilterError{Field: "organization_id"}
	}
	f, err := parseAuditFilter(q, model.OrgAuditActions)
	if err != nil {
		return dto.AuditLogListDTO{}, err
	}
	f.OrganizationID = &orgID
	// GD0 B0d: lọc theo actor_id của người ngoài tổ chức trả danh sách rỗng, để người trong tổ chức không dò được id của
	// quản trị hệ thống (hay người ngoài khác) bằng cách thử từng id.
	if f.ActorID != nil {
		members, err := s.repo.OrgMemberIDs(ctx, orgID, []uuid.UUID{*f.ActorID})
		if err != nil {
			return dto.AuditLogListDTO{}, err
		}
		if !slices.Contains(members, *f.ActorID) {
			return dto.NewAuditLogListDTO(nil, 0, f.Page, f.PageSize), nil
		}
	}
	// Review L7: tương tự cho target_id khi đích là người dùng (target_type = "user", hoặc bỏ trống mà id là một tài khoản):
	// người ngoài tổ chức -> rỗng. Đích khác (vai trò, tổ chức...) lọc như cũ.
	if targetID, perr := uuid.Parse(f.TargetID); perr == nil && (f.TargetType == "user" || f.TargetType == "") {
		outsider, err := s.isOutsiderUser(ctx, orgID, targetID, f.TargetType == "user")
		if err != nil {
			return dto.AuditLogListDTO{}, err
		}
		if outsider {
			return dto.NewAuditLogListDTO(nil, 0, f.Page, f.PageSize), nil
		}
	}
	out, err := s.list(ctx, f)
	if err != nil {
		return out, err
	}
	if err := s.maskOutsiders(ctx, orgID, out.Items); err != nil {
		return dto.AuditLogListDTO{}, err
	}
	return out, nil
}

// isOutsiderUser: id là tài khoản người dùng ngoài tổ chức. knownUser=false thì chỉ coi là người dùng khi id có trong bảng
// users (target_id bỏ trống target_type có thể là id vai trò/tổ chức).
func (s *AuditLogService) isOutsiderUser(ctx context.Context, orgID, id uuid.UUID, knownUser bool) (bool, error) {
	members, err := s.repo.OrgMemberIDs(ctx, orgID, []uuid.UUID{id})
	if err != nil {
		return false, err
	}
	if slices.Contains(members, id) {
		return false, nil
	}
	if knownUser {
		return true, nil
	}
	name, err := s.repo.TargetName(ctx, "user", id)
	if err != nil {
		return false, err
	}
	return name != "", nil
}

// auditOutsiderActorName: tên hiển thị thay cho người thực hiện không thuộc tổ chức (thường là quản trị hệ thống).
const auditOutsiderActorName = "Quản trị hệ thống"

// maskOutsiders (GD0 B0c, B0d): nhật ký tổ chức không lộ thông tin cá nhân của người NGOÀI tổ chức (chưa từng có bản gán vai
// trò trong tổ chức). Người thực hiện ngoài tổ chức (vd quản trị hệ thống): tên thành "Quản trị hệ thống", id/email/IP bỏ
// trống, actor_masked = true. Đối tượng là người dùng ngoài tổ chức: bỏ target_user_name, target_user_id (và target_name,
// target_id khi target_type = "user"), target_masked = true.
func (s *AuditLogService) maskOutsiders(ctx context.Context, orgID uuid.UUID, items []dto.AuditLogItemDTO) error {
	seen := map[uuid.UUID]bool{}
	var ids []uuid.UUID
	add := func(id uuid.UUID) {
		if id != uuid.Nil && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for _, it := range items {
		if it.Actor != nil && it.Actor.ID != nil {
			add(*it.Actor.ID)
		}
		if id, ok := auditTargetUserID(it); ok {
			add(id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	memberIDs, err := s.repo.OrgMemberIDs(ctx, orgID, ids)
	if err != nil {
		return err
	}
	member := make(map[uuid.UUID]bool, len(memberIDs))
	for _, id := range memberIDs {
		member[id] = true
	}
	for i := range items {
		it := &items[i]
		if it.Actor != nil && (it.Actor.ID == nil || !member[*it.Actor.ID]) {
			it.Actor = &dto.AuditActorDTO{Name: auditOutsiderActorName}
			it.IP = nil
			it.ActorMasked = true
		}
		id, ok := auditTargetUserID(*it)
		if ok && !member[id] {
			it.TargetMasked = true
			if it.TargetType == "user" {
				it.TargetID = nil
			}
		}
		if it.Metadata == nil {
			continue
		}
		if _, hasName := it.Metadata["target_user_name"]; hasName && (!ok || !member[id]) {
			delete(it.Metadata, "target_user_name")
		}
		if ok && !member[id] {
			delete(it.Metadata, "target_user_id")
		}
		if it.TargetType == "user" && (!ok || !member[id]) {
			delete(it.Metadata, "target_name")
		}
	}
	return nil
}

// auditTargetUserID: người dùng là đối tượng của dòng nhật ký (metadata target_user_id, hoặc target_id khi target_type = "user").
func auditTargetUserID(it dto.AuditLogItemDTO) (uuid.UUID, bool) {
	if raw, _ := it.Metadata["target_user_id"].(string); raw != "" {
		id, err := uuid.Parse(raw)
		return id, err == nil
	}
	if it.TargetType == "user" && it.TargetID != nil {
		id, err := uuid.Parse(*it.TargetID)
		return id, err == nil
	}
	return uuid.Nil, false
}

func (s *AuditLogService) list(ctx context.Context, f repository.AuditLogFilter) (dto.AuditLogListDTO, error) {
	rows, total, err := s.repo.List(ctx, f)
	if err != nil {
		return dto.AuditLogListDTO{}, err
	}
	items := make([]dto.AuditLogItemDTO, 0, len(rows))
	for _, r := range rows {
		item, err := toAuditItemDTO(r)
		if err != nil {
			return dto.AuditLogListDTO{}, err
		}
		items = append(items, item)
	}
	return dto.NewAuditLogListDTO(items, total, f.Page, f.PageSize), nil
}

// parseAuditFilter: validActions là tập mã hành động được nhận làm bộ lọc (model.AuditActions hoặc model.OrgAuditActions).
func parseAuditFilter(q dto.AuditLogFilterDTO, validActions []string) (repository.AuditLogFilter, error) {
	f := repository.AuditLogFilter{
		Page:       q.Page,
		PageSize:   q.PageSize,
		Action:     strings.TrimSpace(q.Action),
		TargetType: strings.TrimSpace(q.TargetType),
		TargetID:   strings.TrimSpace(q.TargetID),
	}
	// Phân trang CLAMP, không 400 (cùng quy ước mọi danh sách khác: utils.ApplyPagination, ListPosts...): page < 1
	// (kể cả page=0 hay thiếu) -> 1; page_size < 1 -> 20; page_size > 100 -> 100. Chỉ giá trị KHÔNG đọc được (vd
	// page=abc) mới là 400, do QueryParser của handler.
	if f.Page < 1 {
		f.Page = 1
	}
	if f.PageSize < 1 {
		f.PageSize = auditDefaultPageSize
	}
	if f.PageSize > auditMaxPageSize {
		f.PageSize = auditMaxPageSize
	}
	// ADM-L7: mã hành động lạ là 400 như from/to/actor_id, không phải 200 với danh sách rỗng (che mất lỗi gõ sai).
	// Hợp lệ = SSOT model.AuditActions, cùng danh sách GET /audit-logs/actions đưa cho ô lọc.
	if f.Action != "" && !slices.Contains(validActions, f.Action) {
		return f, &InvalidAuditFilterError{Field: "action"}
	}
	if raw := strings.TrimSpace(q.ActorID); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			return f, &InvalidAuditFilterError{Field: "actor_id"}
		}
		f.ActorID = &id
	}
	var err error
	if f.From, err = parseAuditTime(q.From, false); err != nil {
		return f, &InvalidAuditFilterError{Field: "from"}
	}
	if f.To, err = parseAuditTime(q.To, true); err != nil {
		return f, &InvalidAuditFilterError{Field: "to"}
	}
	if f.From != nil && f.To != nil && f.From.After(*f.To) {
		return f, &InvalidAuditFilterError{Field: "from"}
	}
	return f, nil
}

// parseAuditTime: RFC3339 hoặc YYYY-MM-DD. Rỗng -> nil. endOfDay chỉ áp cho ngày thuần: "to" =
// hết ngày đó (23:59:59.999999, độ chính xác microsecond của Postgres) để khoảng [from, to] đóng.
func parseAuditTime(raw string, endOfDay bool) (*time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return &t, nil
	}
	d, err := time.ParseInLocation("2006-01-02", raw, vnZone)
	if err != nil {
		return nil, err
	}
	if endOfDay {
		d = d.AddDate(0, 0, 1).Add(-time.Microsecond)
	}
	return &d, nil
}

func toAuditItemDTO(r repository.AuditLogRow) (dto.AuditLogItemDTO, error) {
	item := dto.AuditLogItemDTO{
		ID:         r.ID,
		CreatedAt:  r.CreatedAt,
		Action:     r.Action,
		TargetType: r.TargetType,
		TargetID:   r.TargetID,
		StatusCode: r.StatusCode,
		IP:         r.IP,
	}
	// Actor null khi user không còn trong bảng users (LEFT JOIN không khớp).
	if r.ActorEmail != nil {
		name := ""
		if r.ActorName != nil {
			name = *r.ActorName
		}
		actorID := r.ActorID
		item.Actor = &dto.AuditActorDTO{ID: &actorID, Name: name, Email: *r.ActorEmail}
	}
	if len(r.Metadata) > 0 {
		var meta map[string]any
		if err := json.Unmarshal(r.Metadata, &meta); err != nil {
			return item, fmt.Errorf("audit metadata của %s: %w", r.ID, err)
		}
		item.Metadata = meta
	}
	return item, nil
}

// sanitizeAuditMetadata trả bản sao đã bỏ mọi khoá nhạy cảm, kể cả trong map lồng nhau và trong phần tử của slice.
func sanitizeAuditMetadata(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		if auditSensitiveKey.MatchString(k) {
			continue
		}
		out[k] = sanitizeAuditValue(v)
	}
	return out
}

// sanitizeAuditValue làm sạch một giá trị metadata: map/slice được duyệt (và sao chép) đệ quy, giá trị vô hướng và
// slice thuần vô hướng ([]string, []int...) giữ nguyên.
func sanitizeAuditValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		return sanitizeAuditMetadata(t)
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = sanitizeAuditValue(e)
		}
		return out
	case []map[string]any:
		out := make([]map[string]any, len(t))
		for i, e := range t {
			out[i] = sanitizeAuditMetadata(e)
		}
		return out
	default:
		return v
	}
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

package middleware

import (
	"context"
	"encoding/json"
	"log"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// AuditRecorder là phần của AuditLogService mà middleware cần (service.AuditLogService thoả mãn).
type AuditRecorder interface {
	Record(ctx context.Context, entry model.AuditEntry) error
}

// AuditTargetNamer là phần TUỲ CHỌN của recorder (service.AuditLogService thoả mãn): tra tên người đọc được của đối tượng
// đích để ghi metadata `target_name` (QA5-A02, contract C4). Recorder không có thì dòng nhật ký không có target_name.
type AuditTargetNamer interface {
	AuditTargetName(ctx context.Context, targetType, targetID string) (string, error)
}

// AuditTargetNameKey: khoá metadata chứa tên đối tượng đích.
const AuditTargetNameKey = "target_name"

type auditLocalsKey struct{}

// auditState sống trong c.Locals suốt một request: handler dùng SetAudit* để chỉnh nội dung dòng
// nhật ký mà middleware sẽ ghi SAU khi handler xong.
type auditState struct {
	action   string
	targetID string
	meta     map[string]any
	// recordOnFailure: handler đã chủ động đánh dấu "ghi cả khi response không phải 2xx" (xem
	// SetAuditRecordOnFailure). Mặc định false: D6 chỉ ghi 2xx.
	recordOnFailure bool
	// skip: handler xác định request này không phải hành động quản trị (xem SkipAudit).
	skip bool
	// orgID (GD0 B0c): tổ chức của dòng nhật ký; nil = hành động hệ thống/cá nhân. Chỉ AuditOrg (URL param đã được phân
	// quyền) hoặc SetAuditOrganization (handler biết tổ chức từ chính đối tượng) đặt giá trị này — KHÔNG BAO GIỜ đọc
	// active_org_id của token: hành động cá nhân lúc đang chọn một tổ chức phải để NULL.
	orgID *uuid.UUID
}

// Audit ghi một dòng nhật ký quản trị khi handler phía sau THÀNH CÔNG (plan D5/D6, contract C2).
//
// Đặt SAU AuthMiddleware và RequirePermissions trong chuỗi route (cần actor `user_id`, và request
// bị 401/403 không bao giờ chạm tới đây). targetParam là tên URL param chứa id đối tượng ("" =
// route không có đối tượng đích, dùng SetAuditTarget nếu cần).
//
// Quy tắc ghi: chỉ khi c.Next() trả nil VÀ status 2xx. App không có ErrorHandler tuỳ biến, nên
// khi handler trả Go error thì status trên response CHƯA phải status cuối cùng (Fiber xử lý error
// sau khi cả chuỗi middleware thoát ra) — đọc status lúc đó sẽ cho kết quả sai; vì vậy lỗi thì
// trả nguyên và KHÔNG ghi. Không bao giờ lưu body của request.
//
// Ghi nhật ký lỗi (DB hỏng, entry sai, thậm chí panic của recorder) chỉ log lớn tiếng — hành
// động quản trị đã commit rồi, không được biến thành lỗi cho người dùng (D5).
func Audit(rec AuditRecorder, action, targetType, targetParam string) fiber.Handler {
	return audit(rec, action, targetType, targetParam, "")
}

// AuditOrg như Audit nhưng gắn organization_id lấy từ URL param orgParam (GD0 B0c). Chỉ dùng khi orgParam ĐÃ được middleware
// phân quyền trước đó kiểm tra (vd RequireOrgPermission(orgParam, ...)): giá trị trên URL khi đó chính là tổ chức mà người
// gọi được phép hành động. Param không phải UUID thì dòng nhật ký không có tổ chức (handler sẽ trả 400 trước đó).
// Handler vẫn có thể ghi đè bằng SetAuditOrganization.
func AuditOrg(rec AuditRecorder, action, targetType, targetParam, orgParam string) fiber.Handler {
	return audit(rec, action, targetType, targetParam, orgParam)
}

func audit(rec AuditRecorder, action, targetType, targetParam, orgParam string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		st := &auditState{action: action}
		if orgParam != "" {
			if id, err := uuid.Parse(c.Params(orgParam)); err == nil && id != uuid.Nil {
				st.orgID = &id
			}
		}
		c.Locals(auditLocalsKey{}, st)

		// Tra tên TRƯỚC khi handler chạy: đối tượng bị xoá cứng bởi handler thì sau đó không tra được nữa.
		// Sau handler tra lại (tên mới sau khi sửa); nếu không ra thì dùng tên đã tra trước.
		var preName string
		if targetParam != "" {
			preName = lookupAuditTargetName(c.UserContext(), rec, targetType, c.Params(targetParam))
		}

		if err := c.Next(); err != nil {
			return err
		}
		if st.skip {
			return nil
		}
		status := c.Response().StatusCode()
		if (status < fiber.StatusOK || status >= fiber.StatusMultipleChoices) && !st.recordOnFailure {
			return nil
		}

		actor, ok := c.Locals("user_id").(uuid.UUID)
		if !ok || actor == uuid.Nil {
			log.Printf("[Audit] KHÔNG ghi được %q %s %s: request không có actor user_id (middleware Audit đặt trước AuthMiddleware?)",
				st.action, c.Method(), c.Path())
			return nil
		}
		targetID := st.targetID
		if targetID == "" && targetParam != "" {
			targetID = c.Params(targetParam)
		}
		meta := st.meta
		if name, _ := meta[AuditTargetNameKey].(string); name == "" {
			lookupID := targetID
			if lookupID == "" {
				// Route tạo mới không có id trên URL: lấy id từ response ({"id"} hoặc {"data":{"id"}}) chỉ để tra tên.
				lookupID = responseEntityID(c.Response().Body())
			}
			name = lookupAuditTargetName(c.UserContext(), rec, targetType, lookupID)
			if name == "" {
				name = preName
			}
			if name != "" {
				meta = copyMeta(meta)
				meta[AuditTargetNameKey] = name
			}
		}
		entry := model.AuditEntry{
			ActorID:        actor,
			OrganizationID: st.orgID,
			Action:         st.action,
			TargetType:     targetType,
			TargetID:       targetID,
			StatusCode:     status,
			IP:             c.IP(),
			Metadata:       meta,
		}
		recordAudit(c.UserContext(), rec, entry)
		return nil
	}
}

func copyMeta(src map[string]any) map[string]any {
	out := make(map[string]any, len(src)+1)
	for k, v := range src {
		out[k] = v
	}
	return out
}

// lookupAuditTargetName tra tên đối tượng qua recorder (nếu hỗ trợ). Mọi lỗi/panic chỉ log: thiếu tên thì web rơi về id,
// không bao giờ làm hỏng response của hành động quản trị đã commit (D5).
func lookupAuditTargetName(ctx context.Context, rec AuditRecorder, targetType, id string) (name string) {
	namer, ok := rec.(AuditTargetNamer)
	if !ok || targetType == "" || id == "" {
		return ""
	}
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[Audit] PANIC khi tra tên đối tượng %s/%s: %v", targetType, id, r)
			name = ""
		}
	}()
	name, err := namer.AuditTargetName(ctx, targetType, id)
	if err != nil {
		log.Printf("[Audit] KHÔNG tra được tên đối tượng %s/%s: %v", targetType, id, err)
		return ""
	}
	return name
}

// responseEntityID đọc id đối tượng từ body JSON của response tạo mới: {"id":...} hoặc {"data":{"id":...}}.
func responseEntityID(body []byte) string {
	var env struct {
		ID   string `json:"id"`
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if len(body) == 0 || json.Unmarshal(body, &env) != nil {
		return ""
	}
	if env.Data.ID != "" {
		return env.Data.ID
	}
	return env.ID
}

// recordAudit gọi recorder và nuốt (có log) mọi lỗi/panic — xem D5.
func recordAudit(ctx context.Context, rec AuditRecorder, entry model.AuditEntry) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[Audit] PANIC khi ghi %q actor=%s target=%s/%s: %v", entry.Action, entry.ActorID, entry.TargetType, entry.TargetID, r)
		}
	}()
	if err := rec.Record(ctx, entry); err != nil {
		log.Printf("[Audit] KHÔNG ghi được %q actor=%s target=%s/%s: %v", entry.Action, entry.ActorID, entry.TargetType, entry.TargetID, err)
	}
}

func auditStateOf(c *fiber.Ctx) *auditState {
	st, _ := c.Locals(auditLocalsKey{}).(*auditState)
	return st
}

// SetAuditAction đổi mã hành động của request hiện tại (vd user.lock / user.unlock trên cùng một
// route). No-op khi route không gắn middleware Audit.
func SetAuditAction(c *fiber.Ctx, action string) {
	if st := auditStateOf(c); st != nil {
		st.action = action
	}
}

// SetAuditRecordOnFailure cho phép dòng nhật ký được ghi dù response KHÔNG phải 2xx (ngoại lệ hẹp so với
// D6, chỉ handler đã đánh dấu mới được hưởng). Dùng cho hành động có tác dụng phụ dở dang không hoàn
// tác được, vd broadcast gửi tới một phần người nhận rồi lỗi (500 BROADCAST_PARTIAL): thiếu dòng nhật
// ký thì quản trị viên không biết đã có bao nhiêu người nhận. Handler trả Go error vẫn KHÔNG được ghi.
// No-op khi route không gắn middleware Audit.
func SetAuditRecordOnFailure(c *fiber.Ctx) {
	if st := auditStateOf(c); st != nil {
		st.recordOnFailure = true
	}
}

// SkipAudit bỏ ghi nhật ký cho request hiện tại: dùng khi một route dùng chung cho cả quản trị viên và
// chủ sở hữu (vd DELETE /courses/:id), và người gọi lần này KHÔNG hành động với tư cách quản trị.
// No-op khi route không gắn middleware Audit.
func SkipAudit(c *fiber.Ctx) {
	if st := auditStateOf(c); st != nil {
		st.skip = true
	}
}

// SetAuditMeta gộp thêm khoá vào metadata của dòng nhật ký (khoá nhạy cảm bị service loại).
func SetAuditMeta(c *fiber.Ctx, meta map[string]any) {
	st := auditStateOf(c)
	if st == nil {
		return
	}
	if st.meta == nil {
		st.meta = make(map[string]any, len(meta))
	}
	for k, v := range meta {
		st.meta[k] = v
	}
}

// SetAuditTarget đặt id đối tượng đích khi nó không phải URL param (vd id nằm trong response).
func SetAuditTarget(c *fiber.Ctx, id string) {
	if st := auditStateOf(c); st != nil {
		st.targetID = id
	}
}

// AuditRecording: route này có gắn middleware Audit/AuditOrg, tức handler có thể chỉnh dòng nhật ký (SetAudit*). Handler dùng để
// chỉ tra thêm dữ liệu cho nhật ký khi thật sự có nhật ký để ghi.
func AuditRecording(c *fiber.Ctx) bool {
	return auditStateOf(c) != nil
}

// SetAuditOrganization gắn tổ chức cho dòng nhật ký khi handler biết tổ chức từ chính đối tượng (vd role.OrganizationID,
// organization_id trong body đã được service đối chiếu). Chỉ gọi SAU khi thao tác đã được phân quyền trong tổ chức đó.
// uuid.Nil bị bỏ qua. No-op khi route không gắn middleware Audit/AuditOrg.
func SetAuditOrganization(c *fiber.Ctx, orgID uuid.UUID) {
	if orgID == uuid.Nil {
		return
	}
	if st := auditStateOf(c); st != nil {
		id := orgID
		st.orgID = &id
	}
}

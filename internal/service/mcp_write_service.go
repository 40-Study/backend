package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/dto"
)

// Thao tác ghi qua MCP, hai bước:
//  1. Tool chuẩn bị (send_message, review_absence_request...): kiểm quyền và dựng thao tác bằng đúng bộ kiểm thẻ hành động
//     của trợ lý AI trên web, lưu bản nháp vào Redis (10 phút, gắn với token + người dùng), trả bản xem trước + confirmation_id.
//  2. confirm_action: lấy-và-xoá bản nháp (dùng một lần), token phải còn phạm vi của tool, kiểm quyền LẠI từ đầu với đúng tham
//     số đã lưu (quan hệ/lịch có thể đổi trong lúc chờ) và bản xem trước phải không đổi, rồi gọi đúng service nghiệp vụ mà API
//     web gọi. Mỗi người dùng tối đa mcpWriteHourlyLimit thao tác thực hiện mỗi giờ (mọi token cộng lại).
// Không có Redis thì không có thao tác ghi (tool ghi bị ẩn).

const (
	mcpPendingTTL       = 10 * time.Minute
	mcpWriteHourlyLimit = 30
	mcpPendingPrefix    = "mcp_pending_action:"
	mcpWriteRatePrefix  = "mcp_write_rate:"
)

// MCPActionPlanner: bộ kiểm thẻ hành động (AIPlatformToolService.PlanMCPAction).
type MCPActionPlanner interface {
	PlanMCPAction(ctx context.Context, actor AIActor, kind, target, text string, payload map[string]interface{}) (dto.AIChatAction, bool)
}

// PlanMCPAction: kiểm một thao tác như thẻ hành động của trợ lý AI (cùng luật quyền), trả thẻ chuẩn hoá.
func (s *AIPlatformToolService) PlanMCPAction(ctx context.Context, actor AIActor, kind, target, text string, payload map[string]interface{}) (dto.AIChatAction, bool) {
	return s.validateAction(ctx, actor, kind, strings.TrimSpace(target), aiClip(strings.TrimSpace(text), aiActionTextMaxRune), aiToolArgs(payload))
}

// mcpPendingAction: bản nháp chờ xác nhận. Lưu tham số GỐC (không phải payload đã chuẩn hoá) để kiểm lại y như lúc chuẩn bị.
type mcpPendingAction struct {
	UserID  uuid.UUID              `json:"user_id"`
	TokenID uuid.UUID              `json:"token_id"` // token cá nhân; với OAuth là grant (token truy cập xoay vòng mỗi giờ)
	Role    string                 `json:"role"`
	Tool    string                 `json:"tool"`
	Kind    string                 `json:"kind"`
	Target  string                 `json:"target"`
	Text    string                 `json:"text"`
	Payload map[string]interface{} `json:"payload"`
	Label   string                 `json:"label"`
}

type MCPWriteService struct {
	planner MCPActionPlanner
	actions *MCPActionServices
	rdb     *redis.Client
}

func NewMCPWriteService(planner MCPActionPlanner, actions *MCPActionServices, rdb *redis.Client) *MCPWriteService {
	return &MCPWriteService{planner: planner, actions: actions, rdb: rdb}
}

func (w *MCPWriteService) enabled() bool {
	return w != nil && w.planner != nil && w.actions != nil && w.rdb != nil
}

func mcpPendingKey(id string) string {
	sum := sha256.Sum256([]byte(id))
	return mcpPendingPrefix + hex.EncodeToString(sum[:])
}

// mcpWriteResult: kết quả trả agent (văn bản JSON) + mã cho nhật ký.
type mcpWriteResult struct {
	text    string
	isError bool
	code    string
}

func mcpWriteJSON(v map[string]interface{}) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func mcpWriteFail(code, msg string) mcpWriteResult {
	return mcpWriteResult{text: msg, isError: true, code: code}
}

// Prepare: bước 1. args đã là object (server kiểm trước).
func (w *MCPWriteService) Prepare(ctx context.Context, p *MCPPrincipal, tool string, args map[string]interface{}) mcpWriteResult {
	def, ok := mcpWriteTools[tool]
	if !ok {
		return mcpWriteFail("unknown_tool", "Không có thao tác này.")
	}
	args = mcpBoundedArgs(tool, args)
	a := aiToolArgs(args)
	target, text := "", ""
	if def.targetOf != "" {
		target = a.str(def.targetOf)
	}
	if def.textOf != "" {
		text = a.str(def.textOf)
	}
	payload := map[string]interface{}{}
	for _, key := range def.payload {
		if v, ok := args[key]; ok {
			payload[key] = v
		}
	}
	actor := AIActor{UserID: p.UserID, Role: p.Role, RunID: "mcp:" + p.TokenID.String()}
	for _, kind := range def.kinds(p.Role, a) {
		action, ok := w.planner.PlanMCPAction(ctx, actor, kind, target, text, payload)
		if !ok {
			continue
		}
		id := "fxa_" + strings.ReplaceAll(uuid.NewString(), "-", "") + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
		pending := mcpPendingAction{UserID: p.UserID, TokenID: mcpDraftOwner(p), Role: p.Role, Tool: tool, Kind: kind,
			Target: target, Text: text, Payload: payload, Label: action.Label}
		raw, _ := json.Marshal(pending)
		if err := w.rdb.Set(ctx, mcpPendingKey(id), raw, mcpPendingTTL).Err(); err != nil {
			return mcpWriteFail("unavailable", aiToolUnavailableMessage)
		}
		return mcpWriteResult{text: mcpWriteJSON(map[string]interface{}{
			"status": "needs_confirmation", "summary": action.Label, "details": mcpActionDetails(action),
			"confirmation_id": id, "expires_in_seconds": int(mcpPendingTTL.Seconds()),
			"next_step": "CHƯA thực hiện. Đọc nguyên văn summary và details cho người dùng; chỉ khi họ đồng ý rõ ràng mới gọi confirm_action với confirmation_id này. Không tự xác nhận thay người dùng.",
		})}
	}
	return mcpWriteFail("not_allowed", "Không chuẩn bị được thao tác: mã không đúng, bạn không có quyền với đối tượng này, hoặc tham số không hợp lệ. "+def.hint)
}

// mcpActionDetails: phần chi tiết của bản xem trước (nội dung sẽ gửi, giờ mới...), bỏ trường nội bộ.
func mcpActionDetails(a dto.AIChatAction) map[string]interface{} {
	out := map[string]interface{}{}
	for k, v := range a.Payload {
		out[k] = v
	}
	if a.Text != "" {
		out["text"] = a.Text
	}
	return out
}

// Confirm: bước 2.
func (w *MCPWriteService) Confirm(ctx context.Context, p *MCPPrincipal, confirmationID string) (string, mcpWriteResult) {
	confirmationID = strings.TrimSpace(confirmationID)
	if !strings.HasPrefix(confirmationID, "fxa_") || len(confirmationID) > 80 {
		return "", mcpWriteFail("invalid_confirmation", "confirmation_id không hợp lệ.")
	}
	key := mcpPendingKey(confirmationID)
	raw, err := w.rdb.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return "", mcpWriteFail("invalid_confirmation", "confirmation_id không tồn tại, đã dùng hoặc đã hết hạn (10 phút). Hãy chuẩn bị lại thao tác và hỏi lại người dùng.")
	}
	if err != nil {
		return "", mcpWriteFail("unavailable", aiToolUnavailableMessage)
	}
	var pa mcpPendingAction
	// Bản nháp của token/người dùng khác: trả như không tồn tại (không lộ là có).
	if json.Unmarshal(raw, &pa) != nil || pa.UserID != p.UserID || pa.TokenID != mcpDraftOwner(p) || pa.Role != p.Role {
		return "", mcpWriteFail("invalid_confirmation", "confirmation_id không tồn tại, đã dùng hoặc đã hết hạn (10 phút). Hãy chuẩn bị lại thao tác và hỏi lại người dùng.")
	}
	tool := pa.Tool
	// Token có thể đã bị thu hẹp quyền... (principal đọc lại mỗi request): vẫn phải còn phạm vi của tool.
	if scope := mcpToolScope(p.Role, tool); scope == "" || !p.HasScope(scope) {
		return tool, mcpWriteFail("insufficient_scope", "Token này không còn quyền thực hiện thao tác này.")
	}
	if !w.allowRate(ctx, p.UserID) { // bản nháp còn nguyên: hết giới hạn thì xác nhận lại sau được
		return tool, mcpWriteFail("rate_limited", "Đã đạt giới hạn "+strconv.Itoa(mcpWriteHourlyLimit)+" thao tác mỗi giờ qua AI agent. Hãy thử lại sau hoặc làm trực tiếp trên web.")
	}
	// Dùng một lần: chỉ lượt xoá được bản nháp mới thực hiện (hai lời gọi song song cùng id chỉ một lượt qua).
	if n, err := w.rdb.Del(ctx, key).Result(); err != nil || n != 1 {
		return tool, mcpWriteFail("invalid_confirmation", "confirmation_id đã được dùng.")
	}
	actor := AIActor{UserID: p.UserID, Role: p.Role, RunID: "mcp:" + p.TokenID.String()}
	action, ok := w.planner.PlanMCPAction(ctx, actor, pa.Kind, pa.Target, pa.Text, pa.Payload)
	if !ok {
		return tool, mcpWriteFail("not_allowed", "Thao tác không còn hợp lệ (quyền, lịch hoặc trạng thái đã thay đổi). Không có gì được thực hiện.")
	}
	if action.Label != pa.Label {
		return tool, mcpWriteFail("changed", "Dữ liệu đã thay đổi so với bản xem trước (\""+action.Label+"\"). Không có gì được thực hiện; hãy chuẩn bị lại và hỏi lại người dùng.")
	}
	result, err := w.actions.execute(ctx, p.UserID, action)
	if err != nil {
		code, msg := mcpActionError(err)
		return tool, mcpWriteFail(code, msg)
	}
	out := map[string]interface{}{"status": "done", "summary": action.Label}
	for k, v := range result {
		out[k] = v
	}
	return tool, mcpWriteResult{text: mcpWriteJSON(out)}
}

// allowRate đếm thao tác đã thực hiện theo giờ; Redis lỗi thì từ chối (đóng an toàn).
func (w *MCPWriteService) allowRate(ctx context.Context, userID uuid.UUID) bool {
	key := mcpWriteRatePrefix + userID.String() + ":" + strconv.FormatInt(time.Now().Unix()/3600, 10)
	pipe := w.rdb.TxPipeline()
	incr := pipe.Incr(ctx, key)
	pipe.Expire(ctx, key, 2*time.Hour)
	if _, err := pipe.Exec(ctx); err != nil {
		return false
	}
	return incr.Val() <= mcpWriteHourlyLimit
}

// mcpDraftOwner: bản nháp gắn với grant OAuth (token truy cập đổi mỗi lần refresh) hoặc với token cá nhân.
func mcpDraftOwner(p *MCPPrincipal) uuid.UUID {
	if p.GrantID != nil {
		return *p.GrantID
	}
	return p.TokenID
}

// mcpBoundedArgs: chỉ giữ tham số có trong lược đồ của tool, kiểu chuỗi/số/bool, chuỗi cắt theo maxLength của lược đồ, để
// bản nháp lưu Redis luôn nhỏ (agent gửi chuỗi 250 KB hay object lồng nhau cũng không phình bộ nhớ).
func mcpBoundedArgs(tool string, args map[string]interface{}) map[string]interface{} {
	out := map[string]interface{}{}
	for key, prop := range mcpToolDefs[tool].props {
		switch v := args[key].(type) {
		case string:
			if max, ok := prop["maxLength"].(int); ok {
				v = aiClip(v, max)
			}
			out[key] = v
		case float64, bool:
			out[key] = v
		}
	}
	return out
}

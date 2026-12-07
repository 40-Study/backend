package service

import (
	"context"
	"encoding/json"
	"strings"
)

// Máy chủ MCP (Model Context Protocol) của nền tảng: JSON-RPC 2.0 qua Streamable HTTP, KHÔNG giữ phiên (stateless):
// mỗi POST mang một thông điệp, phản hồi là application/json. Chỉ khai báo năng lực "tools"; mọi tool đều chỉ đọc và
// chạy qua AIPlatformToolService với danh tính lấy từ token (không từ tham số agent gửi).

// Phiên bản giao thức hỗ trợ, mới nhất trước. Client xin bản không có trong danh sách thì nhận bản mới nhất.
var MCPProtocolVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26"}

const (
	mcpServerName    = "fortex"
	mcpServerTitle   = "ForteX – học tập"
	mcpServerVersion = "1.0.0"

	rpcParseError     = -32700
	rpcInvalidRequest = -32600
	rpcMethodNotFound = -32601
	rpcInvalidParams  = -32602
	rpcInternalError  = -32603
)

const mcpInstructions = "Máy chủ MCP của nền tảng học tập ForteX. Các công cụ đọc dữ liệu của chính chủ token " +
	"(học sinh: việc học của mình; phụ huynh: việc học của các con đã liên kết, theo quyền con cho phép; giáo viên: các lớp mình dạy). " +
	"Nếu token có quyền thao tác, các công cụ thao tác (gửi tin, duyệt đơn, sửa lịch...) chỉ CHUẨN BỊ và trả bản xem trước kèm " +
	"confirmation_id; phải đọc bản xem trước cho người dùng và chỉ gọi confirm_action khi họ đồng ý rõ ràng. " +
	"Mã (id) như child_id, class_id lấy từ các công cụ liệt kê (list_my_children, get_my_classes). Khi công cụ trả lỗi quyền, " +
	"hãy nói lại nguyên văn thông báo cho người dùng thay vì đoán dữ liệu. Ngày giờ theo giờ Việt Nam."

// MCPToolCaller: phần của AIPlatformToolService mà máy chủ MCP dùng (tách interface để test).
type MCPToolCaller interface {
	Call(ctx context.Context, actor AIActor, tool string, rawArgs json.RawMessage) AIToolResult
}

// MCPCallLogger ghi nhật ký lời gọi tool.
type MCPCallLogger interface {
	LogCall(ctx context.Context, p *MCPPrincipal, tool string, ok bool, errorCode string)
}

type MCPServer struct {
	tools  MCPToolCaller
	logger MCPCallLogger
	writes *MCPWriteService // nil = không có thao tác ghi (tool ghi bị ẩn)
}

// WithWrites bật các tool thao tác (mcp_write_service.go).
func (m *MCPServer) WithWrites(w *MCPWriteService) *MCPServer {
	if w.enabled() {
		m.writes = w
	}
	return m
}

func NewMCPServer(tools MCPToolCaller, logger MCPCallLogger) *MCPServer {
	return &MCPServer{tools: tools, logger: logger}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  interface{}     `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// MCPReply: kết quả xử lý một thông điệp. Body nil = thông điệp là notification/response, HTTP trả 202 không thân.
type MCPReply struct {
	Body []byte
}

func rpcErr(id json.RawMessage, code int, msg string) MCPReply {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	b, _ := json.Marshal(rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: msg}})
	return MCPReply{Body: b}
}

func rpcOK(id json.RawMessage, result interface{}) MCPReply {
	b, err := json.Marshal(rpcResponse{JSONRPC: "2.0", ID: id, Result: result})
	if err != nil {
		return rpcErr(id, rpcInternalError, "internal error")
	}
	return MCPReply{Body: b}
}

// NegotiateMCPVersion: trả bản client xin nếu hỗ trợ, ngược lại bản mới nhất.
func NegotiateMCPVersion(requested string) string {
	for _, v := range MCPProtocolVersions {
		if v == requested {
			return v
		}
	}
	return MCPProtocolVersions[0]
}

// MCPVersionSupported: header MCP-Protocol-Version (nếu có) phải là bản được hỗ trợ.
func MCPVersionSupported(v string) bool {
	for _, s := range MCPProtocolVersions {
		if s == v {
			return true
		}
	}
	return false
}

// Handle xử lý một thông điệp JSON-RPC từ client đã xác thực.
func (m *MCPServer) Handle(ctx context.Context, p *MCPPrincipal, body []byte) MCPReply {
	trimmed := strings.TrimSpace(string(body))
	if strings.HasPrefix(trimmed, "[") {
		return rpcErr(nil, rpcInvalidRequest, "batch requests are not supported")
	}
	var req rpcRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return rpcErr(nil, rpcParseError, "parse error")
	}
	if req.JSONRPC != "2.0" {
		return rpcErr(req.ID, rpcInvalidRequest, "invalid request")
	}
	if req.Method == "" {
		// Phản hồi của client cho một request của server: server này không gửi request nào nên chỉ nhận và bỏ qua.
		return MCPReply{}
	}
	isNotification := len(req.ID) == 0 || string(req.ID) == "null"
	if isNotification {
		return MCPReply{} // notifications/initialized, notifications/cancelled...: không cần làm gì
	}
	switch req.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &params)
		return rpcOK(req.ID, map[string]interface{}{
			"protocolVersion": NegotiateMCPVersion(params.ProtocolVersion),
			"capabilities":    map[string]interface{}{"tools": map[string]interface{}{"listChanged": false}},
			"serverInfo":      map[string]interface{}{"name": mcpServerName, "title": mcpServerTitle, "version": mcpServerVersion},
			"instructions":    mcpInstructions,
		})
	case "ping":
		return rpcOK(req.ID, map[string]interface{}{})
	case "tools/list":
		return rpcOK(req.ID, map[string]interface{}{"tools": m.listTools(p)})
	case "tools/call":
		return m.callTool(ctx, p, req)
	default:
		return rpcErr(req.ID, rpcMethodNotFound, "method not found")
	}
}

var mcpReadOnlyAnnotations = map[string]interface{}{
	"readOnlyHint": true, "destructiveHint": false, "idempotentHint": true, "openWorldHint": false,
}

// visibleMCPTools: tool mà token thấy được = có mô tả MCP, mở cho vai trò của token, token có phạm vi tương ứng, và
// hợp đồng tool nền tảng cho vai trò đó gọi.
func (m *MCPServer) visibleMCPTools(p *MCPPrincipal) []string {
	var out []string
	for _, name := range mcpToolNamesSorted() {
		if m.mcpToolCallable(p, name) == "" {
			out = append(out, name)
		}
	}
	return out
}

// mcpToolCallable trả "" nếu token gọi được tool, ngược lại lý do: "unknown" (không có/không mở cho vai trò) hoặc tên
// phạm vi còn thiếu.
func (m *MCPServer) mcpToolCallable(p *MCPPrincipal, name string) string {
	if _, ok := mcpToolDefs[name]; !ok {
		return "unknown"
	}
	if mcpIsWriteTool(name) {
		if m.writes == nil {
			return "unknown"
		}
		if name == mcpConfirmTool {
			if !mcpHasWriteScope(p) {
				return "unknown"
			}
			return ""
		}
		scope := mcpToolScope(p.Role, name)
		if scope == "" {
			return "unknown"
		}
		if !p.HasScope(scope) {
			return scope
		}
		return ""
	}
	spec, ok := aiPlatformTools[name]
	if !ok || !aiToolRoleAllowed(spec, p.Role) {
		return "unknown"
	}
	scope := mcpToolScope(p.Role, name)
	if scope == "" {
		return "unknown"
	}
	if !p.HasScope(scope) {
		return scope
	}
	return ""
}

func (m *MCPServer) listTools(p *MCPPrincipal) []map[string]interface{} {
	names := m.visibleMCPTools(p)
	out := make([]map[string]interface{}, 0, len(names))
	for _, name := range names {
		def := mcpToolDefs[name]
		annotations := mcpReadOnlyAnnotations
		switch {
		case name == mcpConfirmTool:
			annotations = mcpConfirmAnnotations
		case mcpIsWriteTool(name):
			annotations = mcpWriteAnnotations
		}
		out = append(out, map[string]interface{}{
			"name": name, "title": def.title, "description": def.description,
			"inputSchema": mcpInputSchema(def), "annotations": annotations,
		})
	}
	return out
}

func mcpToolText(text string, isError bool) map[string]interface{} {
	return map[string]interface{}{
		"content": []map[string]interface{}{{"type": "text", "text": text}},
		"isError": isError,
	}
}

func (m *MCPServer) callTool(ctx context.Context, p *MCPPrincipal, req rpcRequest) MCPReply {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil || params.Name == "" {
		return rpcErr(req.ID, rpcInvalidParams, "invalid params")
	}
	insufficient := func(scope string) MCPReply {
		m.log(ctx, p, params.Name, false, "insufficient_scope")
		label := mcpScopeText[scope].label
		return rpcOK(req.ID, mcpToolText("Token này chưa được cấp quyền \""+label+"\" ("+scope+"). Chủ tài khoản có thể cấp thêm quyền này trong Cài đặt > Kết nối AI (tạo token mới, hoặc ngắt rồi kết nối lại ứng dụng và chọn quyền này).", true))
	}
	switch reason := m.mcpToolCallable(p, params.Name); reason {
	case "":
	case "unknown":
		return rpcErr(req.ID, rpcInvalidParams, "unknown tool: "+params.Name)
	default:
		return insufficient(reason)
	}
	var args map[string]interface{}
	if len(params.Arguments) > 0 && string(params.Arguments) != "null" {
		if json.Unmarshal(params.Arguments, &args) != nil || args == nil {
			return rpcErr(req.ID, rpcInvalidParams, "arguments must be an object")
		}
	}
	if mcpIsWriteTool(params.Name) {
		return m.callWriteTool(ctx, p, req.ID, params.Name, args)
	}
	// search_courses nhận for_child_id: kết quả kèm tên, tuổi và khoá con đang học, tức dữ liệu của con. Token chỉ có
	// courses:read (không có children:read) không được dùng tham số này.
	if childRef, _ := args["for_child_id"].(string); params.Name == "search_courses" && childRef != "" && !p.HasScope(MCPScopeChildren) {
		return insufficient(MCPScopeChildren)
	}
	res := m.tools.Call(ctx, AIActor{UserID: p.UserID, Role: p.Role, RunID: "mcp:" + p.TokenID.String()}, params.Name, params.Arguments)
	if !res.OK {
		code, msg := AIToolUnavailable, aiToolUnavailableMessage
		if res.Error != nil {
			code, msg = res.Error.Code, res.Error.Message
		}
		m.log(ctx, p, params.Name, false, code)
		return rpcOK(req.ID, mcpToolText(msg, true))
	}
	m.log(ctx, p, params.Name, true, "")
	text, err := json.Marshal(res.Data)
	if err != nil {
		return rpcOK(req.ID, mcpToolText(aiToolUnavailableMessage, true))
	}
	return rpcOK(req.ID, mcpToolText(string(text), false))
}

func (m *MCPServer) log(ctx context.Context, p *MCPPrincipal, tool string, ok bool, code string) {
	if m.logger != nil {
		m.logger.LogCall(ctx, p, tool, ok, code)
	}
}

// callWriteTool: chuẩn bị (tool thao tác) hoặc thực hiện (confirm_action). Nhật ký ghi "confirm_action:<tool>" cho lần thực
// hiện để chủ token thấy agent đã LÀM gì, khác với lần chỉ chuẩn bị.
func (m *MCPServer) callWriteTool(ctx context.Context, p *MCPPrincipal, id json.RawMessage, name string, args map[string]interface{}) MCPReply {
	var res mcpWriteResult
	logName := name
	if name == mcpConfirmTool {
		confirmationID, _ := args["confirmation_id"].(string)
		var tool string
		tool, res = m.writes.Confirm(ctx, p, confirmationID)
		if tool != "" {
			logName = mcpConfirmTool + ":" + tool
		}
	} else {
		res = m.writes.Prepare(ctx, p, name, args)
	}
	m.log(ctx, p, logName, !res.isError, res.code)
	return rpcOK(id, mcpToolText(res.text, res.isError))
}

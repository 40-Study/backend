package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// Bảng phạm vi phải khớp hợp đồng tool nền tảng: mọi tool mở qua MCP tồn tại, được vai trò đó gọi, có mô tả MCP; mọi
// tool có mô tả MCP đều được mở cho ít nhất một vai trò.
func TestMCPToolScopesMatchPlatformContract(t *testing.T) {
	mapped := map[string]bool{}
	for role, tools := range mcpToolScopes {
		for name, scope := range tools {
			if mcpIsWriteTool(name) {
				if _, ok := mcpWriteTools[name]; !ok {
					t.Errorf("%s/%s: tool ghi không có cách dựng thao tác", role, name)
				}
				if !mcpScopeText[scope].write {
					t.Errorf("%s/%s: tool ghi phải dùng phạm vi ghi, gặp %q", role, name, scope)
				}
				mapped[name] = true
				continue
			}
			spec, ok := aiPlatformTools[name]
			if !ok {
				t.Errorf("%s/%s: không có trong aiPlatformTools", role, name)
				continue
			}
			if !aiToolRoleAllowed(spec, role) {
				t.Errorf("%s/%s: hợp đồng tool không cho vai trò này gọi", role, name)
			}
			if _, ok := mcpToolDefs[name]; !ok {
				t.Errorf("%s: thiếu mô tả MCP", name)
			}
			if _, ok := mcpScopeText[scope]; !ok {
				t.Errorf("%s/%s: phạm vi lạ %q", role, name, scope)
			}
			if !strings.HasSuffix(scope, ":read") || mcpScopeText[scope].write {
				t.Errorf("%s: tool đọc phải dùng phạm vi chỉ đọc, gặp %q", name, scope)
			}
			mapped[name] = true
		}
	}
	for name := range mcpToolDefs {
		if !mapped[name] && name != mcpConfirmTool {
			t.Errorf("%s có mô tả MCP nhưng không mở cho vai trò nào", name)
		}
	}
	if _, ok := mcpToolScopes["ADMIN"]; ok || MCPRoleAllowed("ADMIN") || len(MCPScopesForRole("ADMIN")) != 0 {
		t.Error("ADMIN không được tạo token MCP")
	}
}

func TestNormalizeMCPScopes(t *testing.T) {
	got, ok := normalizeMCPScopes("PARENT", []string{MCPScopeTuition, MCPScopeChildren, MCPScopeChildren})
	if !ok || strings.Join(got, ",") != MCPScopeChildren+","+MCPScopeTuition {
		t.Fatalf("got %v %v", got, ok)
	}
	// Phụ huynh không được xin quyền lớp dạy hay ví của giáo viên.
	if _, ok := normalizeMCPScopes("PARENT", []string{MCPScopeChildren, MCPScopeTeaching}); ok {
		t.Fatal("phạm vi ngoài vai trò phải bị từ chối")
	}
	if _, ok := normalizeMCPScopes("STUDENT", nil); ok {
		t.Fatal("rỗng phải bị từ chối")
	}
	if _, ok := normalizeMCPScopes("ADMIN", []string{MCPScopeCourses}); ok {
		t.Fatal("ADMIN không có phạm vi nào")
	}
}

type fakeMCPCaller struct {
	calls []string
	actor AIActor
	res   AIToolResult
}

func (f *fakeMCPCaller) Call(_ context.Context, actor AIActor, tool string, _ json.RawMessage) AIToolResult {
	f.calls = append(f.calls, tool)
	f.actor = actor
	return f.res
}

type fakeMCPLogger struct{ entries []string }

func (l *fakeMCPLogger) LogCall(_ context.Context, _ *MCPPrincipal, tool string, ok bool, code string) {
	s := tool + ":" + code
	if ok {
		s = tool + ":ok"
	}
	l.entries = append(l.entries, s)
}

func rpc(t *testing.T, srv *MCPServer, p *MCPPrincipal, body string) map[string]interface{} {
	t.Helper()
	reply := srv.Handle(context.Background(), p, []byte(body))
	if reply.Body == nil {
		return nil
	}
	var out map[string]interface{}
	if err := json.Unmarshal(reply.Body, &out); err != nil {
		t.Fatalf("phản hồi không phải JSON: %s", reply.Body)
	}
	return out
}

func TestMCPServerProtocol(t *testing.T) {
	caller := &fakeMCPCaller{res: AIToolResult{OK: true, Data: map[string]interface{}{"children": []string{"An"}}}}
	logger := &fakeMCPLogger{}
	srv := NewMCPServer(caller, logger)
	parent := &MCPPrincipal{TokenID: uuid.New(), UserID: uuid.New(), Role: "PARENT", Scopes: []string{MCPScopeChildren}}

	t.Run("initialize thương lượng phiên bản", func(t *testing.T) {
		out := rpc(t, srv, parent, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)
		res := out["result"].(map[string]interface{})
		if res["protocolVersion"] != "2025-06-18" || res["capabilities"].(map[string]interface{})["tools"] == nil {
			t.Fatalf("initialize: %v", res)
		}
		out = rpc(t, srv, parent, `{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`)
		if out["result"].(map[string]interface{})["protocolVersion"] != MCPProtocolVersions[0] {
			t.Fatal("bản lạ phải nhận bản mới nhất")
		}
	})

	t.Run("notification không có phản hồi", func(t *testing.T) {
		if out := rpc(t, srv, parent, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); out != nil {
			t.Fatalf("notification phải trả 202 rỗng, nhận %v", out)
		}
	})

	t.Run("tools/list chỉ có tool trong phạm vi", func(t *testing.T) {
		out := rpc(t, srv, parent, `{"jsonrpc":"2.0","id":3,"method":"tools/list"}`)
		tools := out["result"].(map[string]interface{})["tools"].([]interface{})
		names := map[string]bool{}
		for _, raw := range tools {
			tool := raw.(map[string]interface{})
			names[tool["name"].(string)] = true
			if tool["annotations"].(map[string]interface{})["readOnlyHint"] != true {
				t.Errorf("%s phải readOnlyHint", tool["name"])
			}
			if tool["inputSchema"].(map[string]interface{})["type"] != "object" {
				t.Errorf("%s: inputSchema phải là object", tool["name"])
			}
		}
		if !names["list_my_children"] || !names["get_child_grades"] {
			t.Fatalf("thiếu tool của con: %v", names)
		}
		for _, hidden := range []string{"get_child_tuition", "search_courses", "get_my_grades", "get_my_wallet"} {
			if names[hidden] {
				t.Errorf("%s không được hiện với token chỉ có children:read", hidden)
			}
		}
	})

	t.Run("gọi tool thiếu phạm vi: lỗi tool, không chạy service", func(t *testing.T) {
		caller.calls = nil
		out := rpc(t, srv, parent, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"get_child_tuition","arguments":{"child_id":"x"}}}`)
		res := out["result"].(map[string]interface{})
		if res["isError"] != true || len(caller.calls) != 0 {
			t.Fatalf("phải chặn trước service: %v calls=%v", res, caller.calls)
		}
		if !strings.Contains(res["content"].([]interface{})[0].(map[string]interface{})["text"].(string), MCPScopeTuition) {
			t.Error("thông báo phải nêu phạm vi còn thiếu")
		}
	})

	t.Run("tool của vai trò khác hoặc không tồn tại: invalid params", func(t *testing.T) {
		for _, name := range []string{"get_my_wallet", "get_my_grades", "drop_database"} {
			out := rpc(t, srv, parent, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"`+name+`"}}`)
			if out["error"].(map[string]interface{})["code"].(float64) != rpcInvalidParams {
				t.Errorf("%s: %v", name, out)
			}
		}
	})

	t.Run("gọi tool hợp lệ: danh tính từ token", func(t *testing.T) {
		caller.calls = nil
		out := rpc(t, srv, parent, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"list_my_children","arguments":{}}}`)
		res := out["result"].(map[string]interface{})
		if res["isError"] != false || len(caller.calls) != 1 {
			t.Fatalf("%v", res)
		}
		if caller.actor.UserID != parent.UserID || caller.actor.Role != "PARENT" {
			t.Fatalf("actor phải lấy từ token: %+v", caller.actor)
		}
		if !strings.Contains(res["content"].([]interface{})[0].(map[string]interface{})["text"].(string), "An") {
			t.Error("thiếu dữ liệu tool")
		}
	})

	t.Run("lỗi nghiệp vụ trả isError với câu an toàn", func(t *testing.T) {
		caller.res = AIToolResult{Error: aiToolErr(AIToolNotLinked, "Tài khoản của bạn chưa liên kết với học sinh này.")}
		out := rpc(t, srv, parent, `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"get_child_grades","arguments":{"child_id":"x"}}}`)
		res := out["result"].(map[string]interface{})
		if res["isError"] != true || !strings.Contains(res["content"].([]interface{})[0].(map[string]interface{})["text"].(string), "chưa liên kết") {
			t.Fatalf("%v", res)
		}
	})

	t.Run("tham số không phải object, batch, method lạ", func(t *testing.T) {
		out := rpc(t, srv, parent, `{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"list_my_children","arguments":[1]}}`)
		if out["error"] == nil {
			t.Error("arguments mảng phải bị từ chối")
		}
		if out := rpc(t, srv, parent, `[{"jsonrpc":"2.0","id":9,"method":"ping"}]`); out["error"] == nil {
			t.Error("batch phải bị từ chối")
		}
		if out := rpc(t, srv, parent, `{"jsonrpc":"2.0","id":10,"method":"resources/list"}`); out["error"].(map[string]interface{})["code"].(float64) != rpcMethodNotFound {
			t.Error("method lạ phải -32601")
		}
		if out := rpc(t, srv, parent, `not json`); out["error"].(map[string]interface{})["code"].(float64) != rpcParseError {
			t.Error("JSON hỏng phải -32700")
		}
	})

	t.Run("search_courses với for_child_id cần children:read", func(t *testing.T) {
		coursesOnly := &MCPPrincipal{TokenID: uuid.New(), UserID: parent.UserID, Role: "PARENT", Scopes: []string{MCPScopeCourses}}
		caller.calls = nil
		caller.res = AIToolResult{OK: true, Data: map[string]interface{}{}}
		out := rpc(t, srv, coursesOnly, `{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"search_courses","arguments":{"query":"python","for_child_id":"c1"}}}`)
		if out["result"].(map[string]interface{})["isError"] != true || len(caller.calls) != 0 {
			t.Fatalf("for_child_id không có children:read phải bị chặn: %v", out)
		}
		out = rpc(t, srv, coursesOnly, `{"jsonrpc":"2.0","id":12,"method":"tools/call","params":{"name":"search_courses","arguments":{"query":"python"}}}`)
		if out["result"].(map[string]interface{})["isError"] != false || len(caller.calls) != 1 {
			t.Fatalf("tìm khoá thường phải chạy: %v", out)
		}
	})

	want := []string{"get_child_tuition:insufficient_scope", "list_my_children:ok", "get_child_grades:not_linked", "search_courses:insufficient_scope", "search_courses:ok"}
	if strings.Join(logger.entries, "|") != strings.Join(want, "|") {
		t.Fatalf("nhật ký: %v", logger.entries)
	}
}

func TestValidRedirectURI(t *testing.T) {
	ok := []string{"https://claude.ai/api/mcp/auth_callback", "http://127.0.0.1:33418/callback", "http://localhost:6274/oauth/callback", "cursor://anysphere.cursor-retrieval/oauth/callback", "vscode://vscode.github-authentication/did-authenticate"}
	bad := []string{"", "http://evil.com/cb", "javascript:alert(1)", "data:text/html,x", "https://x.com/cb#frag", "file:///etc/passwd", "https:///nohost", "/relative"}
	for _, u := range ok {
		if !validRedirectURI(u) {
			t.Errorf("phải hợp lệ: %s", u)
		}
	}
	for _, u := range bad {
		if validRedirectURI(u) {
			t.Errorf("phải bị từ chối: %s", u)
		}
	}
}

package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/model"
)

// Vòng đời token MCP trên Postgres thật: tạo theo vai trò, xác thực, thu hồi, khoá tài khoản, mất vai trò, giới hạn số
// token; rồi gọi tool thật qua máy chủ MCP với quyền phụ huynh–con.
func TestMCPAccessTokenLifecyclePostgres(t *testing.T) {
	w := newAIToolWorld(t)
	ctx := context.Background()
	svc := NewMCPAccessTokenService(w.db)

	if _, err := svc.Create(ctx, w.parent.ID, "PARENT", CreateMCPTokenInput{Name: "x", Scopes: []string{MCPScopeTeaching}, ExpiryDays: 30}); !errors.Is(err, ErrMCPInvalidScopes) {
		t.Fatalf("phụ huynh xin teaching:read phải bị từ chối, nhận %v", err)
	}
	if _, err := svc.Create(ctx, w.parent.ID, "TEACHER", CreateMCPTokenInput{Name: "x", Scopes: []string{MCPScopeTeaching}, ExpiryDays: 30}); !errors.Is(err, ErrMCPRoleNotAllowed) {
		t.Fatalf("vai trò trong JWT mà DB không có phải bị từ chối, nhận %v", err)
	}
	if _, err := svc.Create(ctx, w.parent.ID, "PARENT", CreateMCPTokenInput{Name: "x", Scopes: []string{MCPScopeChildren}, ExpiryDays: 0}); !errors.Is(err, ErrMCPInvalidExpiry) {
		t.Fatalf("không có token vĩnh viễn, nhận %v", err)
	}

	created, err := svc.Create(ctx, w.parent.ID, "parent", CreateMCPTokenInput{Name: " Claude của mẹ ", Scopes: []string{MCPScopeChildren}, ExpiryDays: 30})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(created.Plaintext, MCPTokenPrefix) || created.Token.TokenHash == created.Plaintext || strings.Contains(created.Token.TokenPrefix, created.Plaintext[8:30]) {
		t.Fatal("chỉ lưu băm, gợi ý không lộ token")
	}
	var stored model.MCPAccessToken
	w.must(w.db.First(&stored, "id = ?", created.Token.ID).Error)
	if stored.TokenHash != hashMCPToken(created.Plaintext) || stored.Name != "Claude của mẹ" || stored.Role != "PARENT" {
		t.Fatalf("token lưu sai: %+v", stored)
	}

	p, err := svc.Authenticate(ctx, created.Plaintext)
	if err != nil || p.UserID != w.parent.ID || p.Role != "PARENT" || !p.HasScope(MCPScopeChildren) {
		t.Fatalf("xác thực: %+v %v", p, err)
	}
	for _, bad := range []string{"", "fxm_short", created.Plaintext + "x", "Bearer " + created.Plaintext} {
		if _, err := svc.Authenticate(ctx, bad); !errors.Is(err, ErrMCPUnauthorized) {
			t.Errorf("token sai %q phải bị từ chối", bad)
		}
	}

	// Gọi tool thật: phụ huynh chưa liên kết con -> lỗi nghiệp vụ; liên kết nhưng không cho xem điểm -> bị chặn.
	srv := NewMCPServer(w.tools, svc)
	call := func(tool, args string) (bool, string) {
		reply := srv.Handle(ctx, p, []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+tool+`","arguments":`+args+`}}`))
		var out struct {
			Result struct {
				IsError bool `json:"isError"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		w.must(json.Unmarshal(reply.Body, &out))
		return !out.Result.IsError, out.Result.Content[0].Text
	}
	w.link(false, true)
	if ok, text := call("list_my_children", `{}`); !ok || !strings.Contains(text, w.child.ID.String()) {
		t.Fatalf("list_my_children: %v %s", ok, text)
	}
	if ok, text := call("get_child_grades", `{"child_id":"`+w.child.ID.String()+`"}`); ok || !strings.Contains(text, "quyền") {
		t.Fatalf("con chưa cho xem điểm thì phải bị chặn: %v %s", ok, text)
	}
	if ok, _ := call("get_child_overview", `{"child_id":"`+w.other.ID.String()+`"}`); ok {
		t.Fatal("học sinh không liên kết phải bị chặn")
	}
	var logs int64
	w.must(w.db.Model(&model.MCPToolCallLog{}).Where("token_id = ?", p.TokenID).Count(&logs).Error)
	if logs != 3 {
		t.Fatalf("phải ghi 3 dòng nhật ký, có %d", logs)
	}
	calls, err := svc.RecentCalls(ctx, w.parent.ID, created.Token.ID, 50)
	if err != nil || len(calls) != 3 {
		t.Fatalf("RecentCalls: %d %v", len(calls), err)
	}
	if _, err := svc.RecentCalls(ctx, w.child.ID, created.Token.ID, 50); !errors.Is(err, ErrMCPTokenNotFound) {
		t.Fatal("người khác không xem được nhật ký token")
	}

	// Mất vai trò phụ huynh -> token chết; trả lại vai trò -> sống lại.
	w.must(w.db.Model(&model.UserSystemRole{}).Where("user_id = ?", w.parent.ID).Update("status", "revoked").Error)
	if _, err := svc.Authenticate(ctx, created.Plaintext); !errors.Is(err, ErrMCPUnauthorized) {
		t.Fatal("mất vai trò thì token phải bị từ chối")
	}
	w.must(w.db.Model(&model.UserSystemRole{}).Where("user_id = ?", w.parent.ID).Update("status", "active").Error)
	// Tài khoản bị khoá -> token chết.
	now := time.Now()
	w.must(w.db.Model(&model.User{}).Where("id = ?", w.parent.ID).Updates(map[string]interface{}{"is_active": false, "locked_at": now}).Error)
	if _, err := svc.Authenticate(ctx, created.Plaintext); !errors.Is(err, ErrMCPUnauthorized) {
		t.Fatal("tài khoản khoá thì token phải bị từ chối")
	}
	w.must(w.db.Model(&model.User{}).Where("id = ?", w.parent.ID).Updates(map[string]interface{}{"is_active": true, "locked_at": nil}).Error)

	// Người khác không thu hồi được; chủ thu hồi -> chết ngay (không cache).
	if err := svc.Revoke(ctx, w.child.ID, created.Token.ID); !errors.Is(err, ErrMCPTokenNotFound) {
		t.Fatal("thu hồi token của người khác phải not found")
	}
	w.must(svc.Revoke(ctx, w.parent.ID, created.Token.ID))
	if _, err := svc.Authenticate(ctx, created.Plaintext); !errors.Is(err, ErrMCPUnauthorized) {
		t.Fatal("token đã thu hồi phải bị từ chối")
	}

	// Hết hạn -> chết.
	svc.now = func() time.Time { return time.Now().Add(-29 * 24 * time.Hour) }
	old, err := svc.Create(ctx, w.parent.ID, "PARENT", CreateMCPTokenInput{Name: "cũ", Scopes: []string{MCPScopeChildren}, ExpiryDays: 7})
	w.must(err)
	svc.now = time.Now
	if _, err := svc.Authenticate(ctx, old.Plaintext); !errors.Is(err, ErrMCPUnauthorized) {
		t.Fatal("token hết hạn phải bị từ chối")
	}

	// Tối đa 10 token đang hoạt động.
	for i := 0; i < MCPMaxActiveTokens; i++ {
		if _, err := svc.Create(ctx, w.parent.ID, "PARENT", CreateMCPTokenInput{Name: "t", Scopes: []string{MCPScopeCourses}, ExpiryDays: 7}); err != nil {
			t.Fatalf("token %d: %v", i, err)
		}
	}
	if _, err := svc.Create(ctx, w.parent.ID, "PARENT", CreateMCPTokenInput{Name: "t", Scopes: []string{MCPScopeCourses}, ExpiryDays: 7}); !errors.Is(err, ErrMCPTooManyTokens) {
		t.Fatalf("token thứ 11 phải bị từ chối, nhận %v", err)
	}
	// 10 token đang hoạt động + token "cũ" đã hết hạn (chưa thu hồi) cũng được đánh dấu thu hồi.
	if n, err := svc.RevokeAll(ctx, w.parent.ID); err != nil || n != MCPMaxActiveTokens+1 {
		t.Fatalf("RevokeAll: %d %v", n, err)
	}
}

// Luồng OAuth đầy đủ: DCR -> đồng ý -> đổi mã (PKCE) -> gọi MCP -> refresh xoay vòng -> phát lại refresh/mã thì thu hồi grant.
func TestMCPOAuthFlowPostgres(t *testing.T) {
	w := newAIToolWorld(t)
	ctx := context.Background()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	tokens := NewMCPAccessTokenService(w.db)
	oauth := NewMCPOAuthService(w.db, rdb, tokens)
	const issuer, resource = "https://api.example.test", "https://api.example.test/api/mcp"
	redirect := "https://claude.ai/api/mcp/auth_callback"

	if _, err := oauth.RegisterClient(ctx, "x", []string{"http://evil.example/cb"}, "none"); err == nil {
		t.Fatal("redirect http không phải loopback phải bị từ chối")
	}
	if _, err := oauth.RegisterClient(ctx, "x", []string{redirect}, "client_secret_post"); err == nil {
		t.Fatal("chỉ nhận client công khai")
	}
	client, err := oauth.RegisterClient(ctx, "Claude", []string{redirect}, "none")
	w.must(err)

	verifier := strings.Repeat("v", 50)
	req := MCPAuthorizeRequest{ClientID: client.ID, RedirectURI: redirect, ResponseType: "code", CodeChallenge: pkceS256(verifier),
		CodeChallengeMethod: "S256", State: "st-1", Scope: "children:read tuition:read teaching:read", Resource: resource}

	bad := req
	bad.RedirectURI = "https://claude.ai/other"
	if _, err := oauth.AuthorizeInfo(ctx, bad, "PARENT", resource); err == nil {
		t.Fatal("redirect_uri không khớp phải bị từ chối (không chuyển hướng)")
	}
	bad = req
	bad.CodeChallengeMethod = "plain"
	if _, err := oauth.AuthorizeInfo(ctx, bad, "PARENT", resource); err == nil {
		t.Fatal("PKCE plain phải bị từ chối")
	}
	info, err := oauth.AuthorizeInfo(ctx, req, "PARENT", resource)
	w.must(err)
	if info.ClientName != "Claude" || info.RedirectHost != "https://claude.ai" || strings.Join(info.RequestedScopes, " ") != "children:read tuition:read" {
		t.Fatalf("info: %+v", info) // teaching:read không thuộc phụ huynh nên bị bỏ
	}
	if _, err := oauth.Approve(ctx, req, w.parent.ID, "PARENT", "PARENT", []string{MCPScopeTeaching}, issuer, resource); !errors.Is(err, ErrMCPInvalidScopes) {
		t.Fatal("đồng ý phạm vi ngoài vai trò phải bị từ chối")
	}
	// Ứng dụng xin children+tuition: không được tick thêm courses:read (chỉ thu hẹp).
	if _, err := oauth.Approve(ctx, req, w.parent.ID, "PARENT", "PARENT", []string{MCPScopeChildren, MCPScopeCourses}, issuer, resource); !errors.Is(err, ErrMCPInvalidScopes) {
		t.Fatalf("mở rộng quá phạm vi ứng dụng xin phải bị từ chối, nhận %v", err)
	}
	// Trang hiện vai trò khác vai trò đang hoạt động (đổi vai ở tab khác) -> từ chối.
	if _, err := oauth.Approve(ctx, req, w.parent.ID, "PARENT", "STUDENT", []string{MCPScopeChildren}, issuer, resource); !errors.Is(err, ErrMCPRoleChanged) {
		t.Fatalf("vai trò lệch phải bị từ chối, nhận %v", err)
	}
	denied, err := oauth.Deny(ctx, req, issuer)
	w.must(err)
	if !strings.Contains(denied, "error=access_denied") || !strings.Contains(denied, "state=st-1") {
		t.Fatalf("deny: %s", denied)
	}

	to, err := oauth.Approve(ctx, req, w.parent.ID, "PARENT", "PARENT", []string{MCPScopeChildren}, issuer, resource)
	w.must(err)
	u, _ := url.Parse(to)
	code := u.Query().Get("code")
	if u.Host != "claude.ai" || code == "" || u.Query().Get("state") != "st-1" || u.Query().Get("iss") != issuer {
		t.Fatalf("redirect: %s", to)
	}
	if _, err := oauth.ExchangeCode(ctx, client.ID, code, redirect, strings.Repeat("w", 50), "", resource); err == nil {
		t.Fatal("sai code_verifier phải bị từ chối")
	}
	// Mã đã bị tiêu ở lần sai trên (GETDEL): xin mã mới.
	to, _ = oauth.Approve(ctx, req, w.parent.ID, "PARENT", "PARENT", []string{MCPScopeChildren}, issuer, resource)
	u, _ = url.Parse(to)
	code = u.Query().Get("code")
	tok, err := oauth.ExchangeCode(ctx, client.ID, code, redirect, verifier, resource, resource)
	w.must(err)
	if tok.TokenType != "Bearer" || tok.ExpiresIn != 3600 || tok.Scope != MCPScopeChildren || !strings.HasPrefix(tok.RefreshToken, MCPRefreshTokenPrefix) {
		t.Fatalf("token: %+v", tok)
	}
	p, err := tokens.Authenticate(ctx, tok.AccessToken)
	if err != nil || p.GrantID == nil || p.UserID != w.parent.ID || !p.HasScope(MCPScopeChildren) || p.HasScope(MCPScopeTuition) {
		t.Fatalf("access token OAuth: %+v %v", p, err)
	}
	if list, _ := tokens.List(ctx, w.parent.ID); len(list) != 0 {
		t.Fatal("token OAuth không hiện trong danh sách token cá nhân")
	}
	if grants, _ := oauth.ListGrants(ctx, w.parent.ID); len(grants) != 1 || grants[0].ClientName != "Claude" {
		t.Fatalf("grants: %+v", grants)
	}

	// Refresh xoay vòng; refresh cũ gửi lại -> thu hồi cả grant (kể cả access token mới).
	next, err := oauth.Refresh(ctx, client.ID, tok.RefreshToken)
	w.must(err)
	if next.RefreshToken == tok.RefreshToken {
		t.Fatal("refresh token phải xoay vòng")
	}
	if _, err := oauth.Refresh(ctx, "fxc_other", next.RefreshToken); err == nil {
		t.Fatal("client khác không được dùng refresh token")
	}
	if _, err := oauth.Refresh(ctx, client.ID, tok.RefreshToken); err == nil {
		t.Fatal("refresh cũ phải bị từ chối")
	}
	if _, err := tokens.Authenticate(ctx, next.AccessToken); !errors.Is(err, ErrMCPUnauthorized) {
		t.Fatal("phát lại refresh cũ phải thu hồi mọi token của grant")
	}
	if grants, _ := oauth.ListGrants(ctx, w.parent.ID); len(grants) != 0 {
		t.Fatal("grant phải bị thu hồi")
	}

	// Phát lại mã đã đổi -> thu hồi grant mới cấp từ mã đó.
	to, _ = oauth.Approve(ctx, req, w.parent.ID, "PARENT", "PARENT", []string{MCPScopeChildren}, issuer, resource)
	u, _ = url.Parse(to)
	code = u.Query().Get("code")
	tok2, err := oauth.ExchangeCode(ctx, client.ID, code, redirect, verifier, "", resource)
	w.must(err)
	if _, err := oauth.ExchangeCode(ctx, client.ID, code, redirect, verifier, "", resource); err == nil {
		t.Fatal("mã đã dùng phải bị từ chối")
	}
	if _, err := tokens.Authenticate(ctx, tok2.AccessToken); !errors.Is(err, ErrMCPUnauthorized) {
		t.Fatal("phát lại mã phải thu hồi grant")
	}

	// Ngắt kết nối từ trang cài đặt.
	to, _ = oauth.Approve(ctx, req, w.parent.ID, "PARENT", "PARENT", []string{MCPScopeChildren}, issuer, resource)
	u, _ = url.Parse(to)
	tok3, err := oauth.ExchangeCode(ctx, client.ID, u.Query().Get("code"), redirect, verifier, "", resource)
	w.must(err)
	grants, _ := oauth.ListGrants(ctx, w.parent.ID)
	if err := oauth.RevokeGrant(ctx, w.child.ID, grants[0].ID); !errors.Is(err, ErrMCPTokenNotFound) {
		t.Fatal("người khác không ngắt được ứng dụng")
	}
	w.must(oauth.RevokeGrant(ctx, w.parent.ID, grants[0].ID))
	// Nhật ký của grant vẫn đọc được qua RecentCalls(grant id) sau khi ngắt.
	if _, err := tokens.RecentCalls(ctx, w.parent.ID, grants[0].ID, 10); err != nil {
		t.Fatalf("nhật ký grant: %v", err)
	}
	if _, err := tokens.Authenticate(ctx, tok3.AccessToken); !errors.Is(err, ErrMCPUnauthorized) {
		t.Fatal("ngắt ứng dụng phải thu hồi token")
	}
	if _, err := oauth.Refresh(ctx, client.ID, tok3.RefreshToken); err == nil {
		t.Fatal("ngắt ứng dụng phải vô hiệu refresh token")
	}
}

// Mỗi người dùng giữ tối đa MCPMaxActiveGrants ứng dụng; vượt thì ngắt ứng dụng cũ nhất.
func TestMCPOAuthGrantCapPostgres(t *testing.T) {
	w := newAIToolWorld(t)
	oauth := NewMCPOAuthService(w.db, nil, NewMCPAccessTokenService(w.db))
	client := model.MCPOAuthClient{ID: "fxc_cap", Name: "x", RedirectURIs: []string{"https://x.test/cb"}}
	w.must(w.db.Create(&client).Error)
	base := time.Now().Add(-time.Hour)
	var oldest model.MCPOAuthGrant
	for i := 0; i < MCPMaxActiveGrants+1; i++ {
		g := model.MCPOAuthGrant{UserID: w.parent.ID, ClientID: client.ID, ClientName: "x", Role: "PARENT", Scopes: []string{MCPScopeChildren},
			RefreshHash: hashMCPToken(string(rune('a'+i)) + "-refresh"), RefreshExpiresAt: base.Add(48 * time.Hour), AbsoluteExpiresAt: base.Add(72 * time.Hour),
			CreatedAt: base.Add(time.Duration(i) * time.Minute)}
		w.must(w.db.Create(&g).Error)
		if i == 0 {
			oldest = g
		}
	}
	w.must(oauth.capGrants(w.db, w.parent.ID))
	var active int64
	w.must(w.db.Model(&model.MCPOAuthGrant{}).Where("user_id = ? AND revoked_at IS NULL", w.parent.ID).Count(&active).Error)
	var reloaded model.MCPOAuthGrant
	w.must(w.db.First(&reloaded, "id = ?", oldest.ID).Error)
	if active != MCPMaxActiveGrants || reloaded.RevokedAt == nil {
		t.Fatalf("active=%d, oldest revoked=%v", active, reloaded.RevokedAt != nil)
	}
}

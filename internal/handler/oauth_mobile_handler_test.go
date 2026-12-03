package handler

// Đăng nhập Google/Facebook từ app mobile (04/12/2026): handler chỉ redirect về deep link trong allowlist, chỉ mang mã
// một lần hoặc mã lỗi cố định; luồng web giữ nguyên. Dùng miniredis + repo/provider giả, không cần Postgres.

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
	"study.com/v1/internal/thirdparty/oauth"
)

const (
	hMobileRedirect = "com.duong.fortystudy://oauth/callback"
	hFrontendURL    = "https://web.test"
)

type hOAuthProvider struct{}

func (hOAuthProvider) Name() string { return "google" }
func (hOAuthProvider) GetAuthURL(state string) string {
	return "https://provider.test/auth?state=" + url.QueryEscape(state)
}
func (hOAuthProvider) ExchangeCode(string) (string, error) { return "provider-token", nil }
func (hOAuthProvider) GetUserInfo(string) (*oauth.OAuthUserInfo, error) {
	email := "hs@40study.test"
	return &oauth.OAuthUserInfo{ProviderUserID: "g-1", Email: &email, EmailVerified: true}, nil
}

type hOAuthRepo struct {
	repository.OAuthProviderRepositoryInterface
}

func (hOAuthRepo) FindByProviderAndProviderUserID(context.Context, string, string) (*model.UserOAuthProvider, error) {
	return nil, nil
}
func (hOAuthRepo) Create(context.Context, *model.UserOAuthProvider) error { return nil }

type hUserRepo struct {
	repository.UserRepositoryInterface
	user *model.User
}

func (r hUserRepo) FindUserByEmail(context.Context, string) (*model.User, error) { return r.user, nil }
func (r hUserRepo) FindUserByID(context.Context, uuid.UUID) (*model.User, error) { return r.user, nil }

// webLoginOAuthService giữ mọi hành vi thật, chỉ thay bước đăng nhập web (cần Postgres/JWT) bằng kết quả cố định.
type webLoginOAuthService struct {
	*service.OAuthService
	webCalls int
	// exchangeResp khác nil: thay bước đổi mã (cần Postgres/JWT để đăng nhập thật) bằng kết quả cố định.
	exchangeResp *dto.LoginResponseDto
}

func (s *webLoginOAuthService) ExchangeMobileCode(ctx context.Context, req dto.OAuthExchangeRequestDto) (*dto.LoginResponseDto, error) {
	if s.exchangeResp != nil {
		return s.exchangeResp, nil
	}
	return s.OAuthService.ExchangeMobileCode(ctx, req)
}

func (s *webLoginOAuthService) HandleCallback(context.Context, *dto.OAuthState, string) (*dto.LoginResponseDto, error) {
	s.webCalls++
	return &dto.LoginResponseDto{Completed: true, AccessToken: "web-at", RefreshToken: "web-rt"}, nil
}

type oauthHandlerFixture struct {
	app  *fiber.App
	mr   *miniredis.Miniredis
	user *model.User
	svc  *webLoginOAuthService
}

func newOAuthHandlerFixture(t *testing.T) *oauthHandlerFixture {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	cfg := &config.Config{FrontendURL: hFrontendURL, MobileOAuthRedirectURIs: hMobileRedirect}
	user := &model.User{BaseModel: model.BaseModel{ID: uuid.New()}, Email: "hs@40study.test", IsVerified: true, IsActive: true}
	real := service.NewOAuthService(cfg, rdb, hUserRepo{user: user}, hOAuthRepo{}, nil, nil, nil,
		map[string]oauth.OAuthProvider{"google": hOAuthProvider{}})
	svc := &webLoginOAuthService{OAuthService: real}
	h := NewOAuthHandler(svc, cfg)
	app := fiber.New()
	app.Get("/api/auth/oauth/:provider", h.RedirectToProvider)
	app.Get("/api/auth/oauth/:provider/callback", h.ProviderCallback)
	app.Post("/api/auth/oauth/exchange", h.ExchangeMobileCode)
	return &oauthHandlerFixture{app: app, mr: mr, user: user, svc: svc}
}

func (f *oauthHandlerFixture) get(t *testing.T, target string) *http.Response {
	t.Helper()
	resp, err := f.app.Test(httptest.NewRequest(http.MethodGet, target, nil))
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func hPKCE() (verifier, challenge string) {
	verifier = strings.Repeat("k", 50)
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:])
}

func mobileStartURL(challenge string, extra string) string {
	return "/api/auth/oauth/google?redirect_uri=" + url.QueryEscape(hMobileRedirect) +
		"&code_challenge=" + challenge + "&code_challenge_method=S256" + extra
}

// startState trả state mà backend gửi cho provider.
func startState(t *testing.T, resp *http.Response) string {
	t.Helper()
	if resp.StatusCode != fiber.StatusTemporaryRedirect {
		t.Fatalf("status=%d, muốn 307 tới provider", resp.StatusCode)
	}
	loc, _ := url.Parse(resp.Header.Get("Location"))
	if loc.Host != "provider.test" {
		t.Fatalf("Location=%s, muốn tới provider", loc)
	}
	return loc.Query().Get("state")
}

func appLocation(t *testing.T, resp *http.Response) url.Values {
	t.Helper()
	loc := resp.Header.Get("Location")
	if resp.StatusCode != fiber.StatusTemporaryRedirect || !strings.HasPrefix(loc, hMobileRedirect+"?") {
		t.Fatalf("status=%d Location=%q, muốn redirect về deep link của app", resp.StatusCode, loc)
	}
	u, _ := url.Parse(loc)
	return u.Query()
}

func TestOAuthHandler_Mobile_CallbackTraMaMotLanKhongTraToken(t *testing.T) {
	f := newOAuthHandlerFixture(t)
	_, challenge := hPKCE()
	state := startState(t, f.get(t, mobileStartURL(challenge, "")))

	resp := f.get(t, "/api/auth/oauth/google/callback?code=pc&state="+url.QueryEscape(state))
	q := appLocation(t, resp)
	code := q.Get("code")
	if code == "" || len(q) != 1 {
		t.Fatalf("deep link chỉ được mang code, got %v", q)
	}
	if strings.Contains(resp.Header.Get("Location"), "access_token") || len(resp.Cookies()) != 0 {
		t.Fatal("luồng app không được đặt token vào URL hay cookie")
	}
	if resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("redirect chứa mã một lần phải no-store")
	}
	if f.svc.webCalls != 0 {
		t.Fatal("luồng app không được đi nhánh đăng nhập web")
	}

	// Đổi mã với verifier sai → 400 ERR_OAUTH_INVALID_GRANT (mã cũng bị huỷ).
	body := `{"code":"` + code + `","code_verifier":"` + strings.Repeat("z", 43) + `","redirect_uri":"` + hMobileRedirect + `"}`
	req := httptest.NewRequest(http.MethodPost, "/api/auth/oauth/exchange", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r2, _ := f.app.Test(req)
	raw, _ := io.ReadAll(r2.Body)
	if r2.StatusCode != fiber.StatusBadRequest || !strings.Contains(string(raw), "ERR_OAUTH_INVALID_GRANT") {
		t.Fatalf("status=%d body=%s, muốn 400 ERR_OAUTH_INVALID_GRANT", r2.StatusCode, raw)
	}
}

func TestOAuthHandler_Mobile_RedirectURILa_400KhongRedirect(t *testing.T) {
	f := newOAuthHandlerFixture(t)
	_, challenge := hPKCE()
	for _, uri := range []string{"evil://oauth/callback", "https://evil.test/steal", hMobileRedirect + "x"} {
		resp := f.get(t, "/api/auth/oauth/google?redirect_uri="+url.QueryEscape(uri)+"&code_challenge="+challenge+"&code_challenge_method=S256")
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != fiber.StatusBadRequest || resp.Header.Get("Location") != "" || !strings.Contains(string(raw), "ERR_OAUTH_INVALID_REDIRECT_URI") {
			t.Fatalf("uri=%q status=%d Location=%q body=%s, muốn 400 không redirect", uri, resp.StatusCode, resp.Header.Get("Location"), raw)
		}
	}
	// redirect_uri lạ kèm mode=link (lỗi khác) vẫn không được redirect về URI lạ.
	resp := f.get(t, "/api/auth/oauth/google?redirect_uri="+url.QueryEscape("evil://x")+"&mode=link")
	if resp.StatusCode != fiber.StatusBadRequest || resp.Header.Get("Location") != "" {
		t.Fatalf("status=%d Location=%q, muốn 400 không redirect", resp.StatusCode, resp.Header.Get("Location"))
	}
	if keys := f.mr.Keys(); len(keys) != 0 {
		t.Fatalf("không được lưu state, keys=%v", keys)
	}
}

func TestOAuthHandler_Mobile_LoiVeDeepLinkChiMangMaLoi(t *testing.T) {
	f := newOAuthHandlerFixture(t)
	_, challenge := hPKCE()

	// Thiếu PKCE → invalid_request.
	if q := appLocation(t, f.get(t, "/api/auth/oauth/google?redirect_uri="+url.QueryEscape(hMobileRedirect))); q.Get("error") != "invalid_request" {
		t.Fatalf("thiếu PKCE: %v", q)
	}
	// mode=link → link_unsupported (không lặng lẽ đăng nhập).
	if q := appLocation(t, f.get(t, mobileStartURL(challenge, "&mode=link"))); q.Get("error") != "link_unsupported" {
		t.Fatalf("mode=link: %v", q)
	}
	// Người dùng bấm huỷ ở Google → access_denied, không mang error_description thô.
	state := startState(t, f.get(t, mobileStartURL(challenge, "")))
	resp := f.get(t, "/api/auth/oauth/google/callback?error=access_denied&error_description=User+denied&state="+url.QueryEscape(state))
	q := appLocation(t, resp)
	if q.Get("error") != "access_denied" || len(q) != 1 {
		t.Fatalf("huỷ: %v", q)
	}
	// Email đã có tài khoản chưa xác thực → account_not_verified, không phải câu lỗi tiếng Anh.
	f.user.IsVerified = false
	state = startState(t, f.get(t, mobileStartURL(challenge, "")))
	q = appLocation(t, f.get(t, "/api/auth/oauth/google/callback?code=pc&state="+url.QueryEscape(state)))
	if q.Get("error") != "account_not_verified" || len(q) != 1 {
		t.Fatalf("chưa xác thực: %v", q)
	}
}

func TestOAuthHandler_StateBiSua_VeTrangDangNhapWeb(t *testing.T) {
	f := newOAuthHandlerFixture(t)
	_, challenge := hPKCE()
	state := startState(t, f.get(t, mobileStartURL(challenge, "")))

	resp := f.get(t, "/api/auth/oauth/google/callback?code=pc&state="+url.QueryEscape(state+"x"))
	loc := resp.Header.Get("Location")
	if !strings.HasPrefix(loc, hFrontendURL+"/login?error=") || strings.HasPrefix(loc, hMobileRedirect) {
		t.Fatalf("Location=%q, state giả thì không biết app nào → về web login", loc)
	}
	// State thật dùng được đúng một lần.
	q := appLocation(t, f.get(t, "/api/auth/oauth/google/callback?code=pc&state="+url.QueryEscape(state)))
	if q.Get("code") == "" {
		t.Fatalf("state thật: %v", q)
	}
	loc = f.get(t, "/api/auth/oauth/google/callback?code=pc&state="+url.QueryEscape(state)).Header.Get("Location")
	if !strings.HasPrefix(loc, hFrontendURL+"/login?error=") {
		t.Fatalf("dùng lại state: Location=%q", loc)
	}
}

func TestOAuthHandler_Web_KhongDoi(t *testing.T) {
	f := newOAuthHandlerFixture(t)
	state := startState(t, f.get(t, "/api/auth/oauth/google?device_id=d&device_name=Chrome&os=macOS"))

	resp := f.get(t, "/api/auth/oauth/google/callback?code=pc&state="+url.QueryEscape(state))
	want := hFrontendURL + "/oauth/callback?status=success&access_token=web-at"
	if resp.StatusCode != fiber.StatusTemporaryRedirect || resp.Header.Get("Location") != want {
		t.Fatalf("status=%d Location=%q, muốn %q như cũ", resp.StatusCode, resp.Header.Get("Location"), want)
	}
	cookies := map[string]string{}
	for _, c := range resp.Cookies() {
		cookies[c.Name] = c.Value
	}
	if cookies["accessToken"] != "web-at" || cookies["rfToken"] != "web-rt" {
		t.Fatalf("cookie web=%v, muốn accessToken/rfToken như cũ", cookies)
	}
	// Lỗi provider ở luồng web vẫn về /login?error=<error_description> như cũ.
	state = startState(t, f.get(t, "/api/auth/oauth/google"))
	loc := f.get(t, "/api/auth/oauth/google/callback?error=access_denied&error_description=User+denied&state="+url.QueryEscape(state)).Header.Get("Location")
	if loc != hFrontendURL+"/login?error="+url.QueryEscape("User denied") {
		t.Fatalf("Location=%q", loc)
	}
	// Provider không hỗ trợ: như cũ.
	loc = f.get(t, "/api/auth/oauth/twitter").Header.Get("Location")
	if loc != hFrontendURL+"/login?error="+url.QueryEscape("unsupported oauth provider: twitter") {
		t.Fatalf("Location=%q", loc)
	}
}

func TestOAuthHandler_Exchange_ThieuTruong_400Validation(t *testing.T) {
	f := newOAuthHandlerFixture(t)
	req := httptest.NewRequest(http.MethodPost, "/api/auth/oauth/exchange", strings.NewReader(`{"code":"abc"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := f.app.Test(req)
	var body map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&body)
	if resp.StatusCode != fiber.StatusBadRequest || body["code"] != "ERR_VALIDATION" {
		t.Fatalf("status=%d body=%v, muốn 400 ERR_VALIDATION", resp.StatusCode, body)
	}
}

// Review bảo mật 04/12/2026: phản hồi chứa token không được cache.
func TestOAuthHandler_Exchange_ThanhCong_KhongChoCache(t *testing.T) {
	f := newOAuthHandlerFixture(t)
	f.svc.exchangeResp = &dto.LoginResponseDto{Completed: true, AccessToken: "at", RefreshToken: "rt"}
	body := `{"code":"abc","code_verifier":"` + strings.Repeat("k", 43) + `","redirect_uri":"` + hMobileRedirect + `"}`
	req := httptest.NewRequest(http.MethodPost, "/api/auth/oauth/exchange", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := f.app.Test(req)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("status=%d", resp.StatusCode)
	}
	if resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("Pragma") != "no-cache" {
		t.Fatalf("Cache-Control=%q Pragma=%q, muốn no-store/no-cache", resp.Header.Get("Cache-Control"), resp.Header.Get("Pragma"))
	}
	var out struct {
		Data dto.LoginResponseDto `json:"data"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if out.Data.AccessToken != "at" {
		t.Fatalf("data=%+v, muốn cùng dạng /auth/login", out.Data)
	}
}

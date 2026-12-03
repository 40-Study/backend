package service

// Đăng nhập Google/Facebook từ app mobile (04/12/2026): callback trả mã một lần qua deep link trong allowlist, app đổi
// mã + code_verifier (PKCE S256) lấy phiên đăng nhập. Test chỉ dùng miniredis + repo giả, không cần Postgres.

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/config"
	"study.com/v1/internal/constants"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/thirdparty/oauth"
)

const testMobileRedirect = "com.duong.fortystudy://oauth/callback"

type oauthMobileFakeProvider struct {
	email           string
	exchangeOK      bool
	emailUnverified bool
}

func (p *oauthMobileFakeProvider) Name() string { return "google" }
func (p *oauthMobileFakeProvider) GetAuthURL(state string) string {
	return "https://provider.test/auth?state=" + url.QueryEscape(state)
}
func (p *oauthMobileFakeProvider) ExchangeCode(code string) (string, error) {
	if !p.exchangeOK {
		return "", errors.New("bad code")
	}
	return "provider-token", nil
}
func (p *oauthMobileFakeProvider) GetUserInfo(string) (*oauth.OAuthUserInfo, error) {
	email := p.email
	return &oauth.OAuthUserInfo{ProviderUserID: "g-1", Email: &email, EmailVerified: !p.emailUnverified}, nil
}

type oauthMobileFakeOAuthRepo struct {
	repository.OAuthProviderRepositoryInterface
	links map[string]*model.UserOAuthProvider
}

func (r *oauthMobileFakeOAuthRepo) FindByProviderAndProviderUserID(_ context.Context, provider, id string) (*model.UserOAuthProvider, error) {
	return r.links[provider+":"+id], nil
}
func (r *oauthMobileFakeOAuthRepo) Create(_ context.Context, p *model.UserOAuthProvider) error {
	r.links[p.Provider+":"+p.ProviderUserID] = p
	return nil
}

type oauthMobileFakeUserRepo struct {
	repository.UserRepositoryInterface
	users map[uuid.UUID]*model.User
}

func (r *oauthMobileFakeUserRepo) FindUserByID(_ context.Context, id uuid.UUID) (*model.User, error) {
	return r.users[id], nil
}
func (r *oauthMobileFakeUserRepo) FindUserByEmail(_ context.Context, email string) (*model.User, error) {
	for _, u := range r.users {
		if u.Email == email {
			return u, nil
		}
	}
	return nil, nil
}

type oauthMobileFixtureLinks = map[string]*model.UserOAuthProvider

type oauthMobileFixture struct {
	links    oauthMobileFixtureLinks
	svc      *OAuthService
	mr       *miniredis.Miniredis
	user     *model.User
	provider *oauthMobileFakeProvider
	logins   int
}

func newOAuthMobileFixture(t *testing.T) *oauthMobileFixture {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	user := &model.User{BaseModel: model.BaseModel{ID: uuid.New()}, Email: "hs@40study.test", IsVerified: true, IsActive: true}
	f := &oauthMobileFixture{mr: mr, user: user, provider: &oauthMobileFakeProvider{email: user.Email, exchangeOK: true}, links: oauthMobileFixtureLinks{}}
	f.svc = NewOAuthService(
		&config.Config{MobileOAuthRedirectURIs: testMobileRedirect},
		rdb,
		&oauthMobileFakeUserRepo{users: map[uuid.UUID]*model.User{user.ID: user}},
		&oauthMobileFakeOAuthRepo{links: f.links},
		nil, nil, nil,
		map[string]oauth.OAuthProvider{"google": f.provider},
	)
	f.svc.loginFn = func(_ context.Context, u *model.User, d dto.DeviceInfoDTO) (*dto.LoginResponseDto, error) {
		f.logins++
		return &dto.LoginResponseDto{Completed: true, AccessToken: "at-" + u.ID.String(), RefreshToken: "rt", CurrentDevice: &dto.DeviceSessionDto{DeviceName: d.DeviceName}}, nil
	}
	return f
}

func pkcePair() (verifier, challenge string) {
	verifier = strings.Repeat("v", 20) + "-._~" + strings.Repeat("A", 30)
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:])
}

func stateFromAuthURL(t *testing.T, authURL string) string {
	t.Helper()
	u, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query().Get("state")
}

// startMobile chạy đủ bước bắt đầu + callback, trả mã một lần mà app nhận qua deep link.
func (f *oauthMobileFixture) startMobile(t *testing.T, challenge string) string {
	t.Helper()
	ctx := context.Background()
	authURL, err := f.svc.GetAuthURL(ctx, "google", &dto.DeviceInfoDTO{DeviceName: "Pixel 8", OS: "Android 15"}, dto.OAuthStartOptions{
		RedirectURI: testMobileRedirect, CodeChallenge: challenge, CodeChallengeMethod: "S256",
	})
	if err != nil {
		t.Fatalf("GetAuthURL: %v", err)
	}
	st, err := f.svc.ConsumeState(ctx, "google", stateFromAuthURL(t, authURL))
	if err != nil {
		t.Fatalf("ConsumeState: %v", err)
	}
	code, err := f.svc.HandleMobileCallback(ctx, st, "provider-code")
	if err != nil {
		t.Fatalf("HandleMobileCallback: %v", err)
	}
	return code
}

func wantInvalidGrant(t *testing.T, err error) {
	t.Helper()
	var known *apperr.KnownError
	if !errors.As(err, &known) || known.Status != http.StatusBadRequest || known.Code != "ERR_OAUTH_INVALID_GRANT" {
		t.Fatalf("err=%v, muốn 400 ERR_OAUTH_INVALID_GRANT", err)
	}
}

func TestOAuthMobile_LuongDayDu_DoiMaLayPhienDangNhap(t *testing.T) {
	f := newOAuthMobileFixture(t)
	verifier, challenge := pkcePair()
	code := f.startMobile(t, challenge)

	if len(code) < 43 {
		t.Fatalf("mã một lần quá ngắn (%d ký tự), muốn >= 32 byte ngẫu nhiên", len(code))
	}
	if f.logins != 0 {
		t.Fatal("callback của app KHÔNG được tạo phiên/token; chỉ tạo khi đổi mã có verifier")
	}
	// Redis chỉ giữ hash của mã, không có mã thô, và TTL ~60 giây.
	if f.mr.Exists(constants.KeyOAuthMobileCode(code)) {
		t.Fatal("Redis không được lưu mã thô làm key")
	}
	key := constants.KeyOAuthMobileCode(hashOAuthMobileCode(code))
	if ttl := f.mr.TTL(key); ttl <= 0 || ttl > OAuthMobileCodeTTL {
		t.Fatalf("TTL mã = %v, muốn trong (0, %v]", ttl, OAuthMobileCodeTTL)
	}
	if raw, _ := f.mr.Get(key); strings.Contains(raw, "at-") {
		t.Fatal("bản ghi mã không được chứa token")
	}

	resp, err := f.svc.ExchangeMobileCode(context.Background(), dto.OAuthExchangeRequestDto{Code: code, CodeVerifier: verifier, RedirectURI: testMobileRedirect})
	if err != nil {
		t.Fatalf("ExchangeMobileCode: %v", err)
	}
	if !resp.Completed || resp.AccessToken != "at-"+f.user.ID.String() || f.logins != 1 {
		t.Fatalf("resp=%+v logins=%d, muốn đăng nhập đúng user một lần", resp, f.logins)
	}
	if resp.CurrentDevice == nil || resp.CurrentDevice.DeviceName != "Pixel 8" {
		t.Fatalf("thiết bị lúc bắt đầu phải được giữ tới lúc đăng nhập, got %+v", resp.CurrentDevice)
	}
}

func TestOAuthMobile_MaChiDungMotLan(t *testing.T) {
	f := newOAuthMobileFixture(t)
	verifier, challenge := pkcePair()
	code := f.startMobile(t, challenge)
	req := dto.OAuthExchangeRequestDto{Code: code, CodeVerifier: verifier, RedirectURI: testMobileRedirect}
	if _, err := f.svc.ExchangeMobileCode(context.Background(), req); err != nil {
		t.Fatalf("lần 1: %v", err)
	}
	_, err := f.svc.ExchangeMobileCode(context.Background(), req)
	wantInvalidGrant(t, err)
	if f.logins != 1 {
		t.Fatalf("logins=%d, mã dùng lại không được đăng nhập lần nữa", f.logins)
	}
}

func TestOAuthMobile_MaHetHanSau60Giay(t *testing.T) {
	f := newOAuthMobileFixture(t)
	verifier, challenge := pkcePair()
	code := f.startMobile(t, challenge)
	f.mr.FastForward(OAuthMobileCodeTTL + time.Second)
	_, err := f.svc.ExchangeMobileCode(context.Background(), dto.OAuthExchangeRequestDto{Code: code, CodeVerifier: verifier, RedirectURI: testMobileRedirect})
	wantInvalidGrant(t, err)
	if f.logins != 0 {
		t.Fatal("mã hết hạn không được đăng nhập")
	}
}

func TestOAuthMobile_SaiCodeVerifier_TuChoiVaHuyMa(t *testing.T) {
	f := newOAuthMobileFixture(t)
	verifier, challenge := pkcePair()
	code := f.startMobile(t, challenge)

	// Kẻ chặn deep link có mã nhưng không có verifier thật.
	_, err := f.svc.ExchangeMobileCode(context.Background(), dto.OAuthExchangeRequestDto{Code: code, CodeVerifier: strings.Repeat("x", 43), RedirectURI: testMobileRedirect})
	wantInvalidGrant(t, err)
	// Mã đã bị huỷ ngay lần thử sai: kể cả verifier đúng sau đó cũng không dùng được (không cho thử nhiều verifier).
	_, err = f.svc.ExchangeMobileCode(context.Background(), dto.OAuthExchangeRequestDto{Code: code, CodeVerifier: verifier, RedirectURI: testMobileRedirect})
	wantInvalidGrant(t, err)
	if f.logins != 0 {
		t.Fatal("sai verifier không được đăng nhập")
	}
}

func TestOAuthMobile_SaiRedirectURIKhiDoiMa_TuChoi(t *testing.T) {
	f := newOAuthMobileFixture(t)
	verifier, challenge := pkcePair()
	code := f.startMobile(t, challenge)
	_, err := f.svc.ExchangeMobileCode(context.Background(), dto.OAuthExchangeRequestDto{Code: code, CodeVerifier: verifier, RedirectURI: "evil://cb"})
	wantInvalidGrant(t, err)
}

func TestOAuthMobile_MaKhongTonTai_TuChoi(t *testing.T) {
	f := newOAuthMobileFixture(t)
	verifier, _ := pkcePair()
	_, err := f.svc.ExchangeMobileCode(context.Background(), dto.OAuthExchangeRequestDto{Code: "khong-co", CodeVerifier: verifier, RedirectURI: testMobileRedirect})
	wantInvalidGrant(t, err)
}

func TestOAuthMobile_TaiKhoanBiKhoaTruocKhiDoiMa_401(t *testing.T) {
	f := newOAuthMobileFixture(t)
	verifier, challenge := pkcePair()
	code := f.startMobile(t, challenge)
	f.user.IsActive = false
	_, err := f.svc.ExchangeMobileCode(context.Background(), dto.OAuthExchangeRequestDto{Code: code, CodeVerifier: verifier, RedirectURI: testMobileRedirect})
	var known *apperr.KnownError
	if !errors.As(err, &known) || known.Status != http.StatusUnauthorized || known.Code != "ACCOUNT_LOCKED" {
		t.Fatalf("err=%v, muốn 401 ACCOUNT_LOCKED", err)
	}
	if f.logins != 0 {
		t.Fatal("tài khoản bị khoá không được đăng nhập")
	}
}

func TestOAuthMobile_BatDau_RedirectURIKhongTrongAllowlist_TuChoi(t *testing.T) {
	f := newOAuthMobileFixture(t)
	_, challenge := pkcePair()
	for _, uri := range []string{"evil://oauth/callback", testMobileRedirect + "/x", testMobileRedirect + "?a=1", "https://evil.test/cb", strings.ToUpper(testMobileRedirect)} {
		_, err := f.svc.GetAuthURL(context.Background(), "google", &dto.DeviceInfoDTO{}, dto.OAuthStartOptions{
			RedirectURI: uri, CodeChallenge: challenge, CodeChallengeMethod: "S256",
		})
		if !errors.Is(err, ErrOAuthInvalidRedirectURI) {
			t.Fatalf("redirect_uri=%q: err=%v, muốn ErrOAuthInvalidRedirectURI", uri, err)
		}
	}
	if keys := f.mr.Keys(); len(keys) != 0 {
		t.Fatalf("không được lưu state khi redirect_uri bị từ chối, keys=%v", keys)
	}
}

func TestOAuthMobile_BatDau_ThieuHoacSaiPKCE_InvalidRequest(t *testing.T) {
	f := newOAuthMobileFixture(t)
	_, challenge := pkcePair()
	cases := []dto.OAuthStartOptions{
		{RedirectURI: testMobileRedirect},
		{RedirectURI: testMobileRedirect, CodeChallenge: challenge, CodeChallengeMethod: "plain"},
		{RedirectURI: testMobileRedirect, CodeChallenge: "ngan", CodeChallengeMethod: "S256"},
	}
	for i, opts := range cases {
		_, err := f.svc.GetAuthURL(context.Background(), "google", &dto.DeviceInfoDTO{}, opts)
		if OAuthErrorCode(err) != OAuthErrInvalidRequest {
			t.Fatalf("case %d: err=%v, muốn invalid_request", i, err)
		}
	}
	_, err := f.svc.GetAuthURL(context.Background(), "google", &dto.DeviceInfoDTO{DeviceID: "khong-phai-uuid"}, dto.OAuthStartOptions{
		RedirectURI: testMobileRedirect, CodeChallenge: challenge, CodeChallengeMethod: "S256",
	})
	if OAuthErrorCode(err) != OAuthErrInvalidRequest {
		t.Fatalf("device_id sai: err=%v, muốn invalid_request", err)
	}
}

func TestOAuth_ModeLink_TuChoiRoRangThayViDangNhap(t *testing.T) {
	f := newOAuthMobileFixture(t)
	_, challenge := pkcePair()
	for _, opts := range []dto.OAuthStartOptions{
		{Mode: "link"},
		{Mode: "link", RedirectURI: testMobileRedirect, CodeChallenge: challenge, CodeChallengeMethod: "S256"},
	} {
		_, err := f.svc.GetAuthURL(context.Background(), "google", &dto.DeviceInfoDTO{}, opts)
		if OAuthErrorCode(err) != OAuthErrLinkUnsupported {
			t.Fatalf("opts=%+v: err=%v, muốn link_unsupported", opts, err)
		}
	}
	if _, err := f.svc.GetAuthURL(context.Background(), "google", &dto.DeviceInfoDTO{}, dto.OAuthStartOptions{Mode: "abc"}); OAuthErrorCode(err) != OAuthErrInvalidRequest {
		t.Fatalf("mode lạ: err=%v, muốn invalid_request", err)
	}
}

func TestOAuthState_DungMotLanVaKhongSuaDuoc(t *testing.T) {
	f := newOAuthMobileFixture(t)
	ctx := context.Background()
	_, challenge := pkcePair()
	authURL, err := f.svc.GetAuthURL(ctx, "google", &dto.DeviceInfoDTO{}, dto.OAuthStartOptions{
		RedirectURI: testMobileRedirect, CodeChallenge: challenge, CodeChallengeMethod: "S256",
	})
	if err != nil {
		t.Fatal(err)
	}
	state := stateFromAuthURL(t, authURL)
	// Provider chỉ thấy chuỗi state ngẫu nhiên: redirect_uri/code_challenge không nằm trong URL gửi provider.
	if strings.Contains(authURL, url.QueryEscape(testMobileRedirect)) || strings.Contains(authURL, challenge) {
		t.Fatalf("URL provider không được mang redirect_uri/code_challenge: %s", authURL)
	}

	// State bị sửa (đoán/giả mạo) → invalid_state.
	if _, err := f.svc.ConsumeState(ctx, "google", state+"x"); OAuthErrorCode(err) != OAuthErrInvalidState {
		t.Fatalf("state giả: err=%v, muốn invalid_state", err)
	}
	st, err := f.svc.ConsumeState(ctx, "google", state)
	if err != nil || st.RedirectURI != testMobileRedirect || st.CodeChallenge != challenge {
		t.Fatalf("st=%+v err=%v", st, err)
	}
	if _, err := f.svc.ConsumeState(ctx, "google", state); OAuthErrorCode(err) != OAuthErrInvalidState {
		t.Fatalf("dùng lại state: err=%v, muốn invalid_state", err)
	}
}

func TestOAuthState_SaiProvider_TraStateDeBaoLoiDungNoi(t *testing.T) {
	f := newOAuthMobileFixture(t)
	ctx := context.Background()
	_, challenge := pkcePair()
	authURL, _ := f.svc.GetAuthURL(ctx, "google", &dto.DeviceInfoDTO{}, dto.OAuthStartOptions{
		RedirectURI: testMobileRedirect, CodeChallenge: challenge, CodeChallengeMethod: "S256",
	})
	st, err := f.svc.ConsumeState(ctx, "facebook", stateFromAuthURL(t, authURL))
	if OAuthErrorCode(err) != OAuthErrInvalidState || !st.IsMobile() {
		t.Fatalf("st=%+v err=%v, muốn invalid_state kèm state của app", st, err)
	}
	if !strings.HasPrefix(err.Error(), "state provider mismatch") {
		t.Fatalf("câu lỗi web phải giữ như cũ, got %q", err.Error())
	}
}

func TestOAuthMobile_Callback_EmailChuaXacThuc_MaLoiAccountNotVerified(t *testing.T) {
	f := newOAuthMobileFixture(t)
	f.user.IsVerified = false
	_, challenge := pkcePair()
	ctx := context.Background()
	authURL, _ := f.svc.GetAuthURL(ctx, "google", &dto.DeviceInfoDTO{}, dto.OAuthStartOptions{
		RedirectURI: testMobileRedirect, CodeChallenge: challenge, CodeChallengeMethod: "S256",
	})
	st, _ := f.svc.ConsumeState(ctx, "google", stateFromAuthURL(t, authURL))
	_, err := f.svc.HandleMobileCallback(ctx, st, "provider-code")
	if OAuthErrorCode(err) != OAuthErrAccountNotVerified {
		t.Fatalf("err=%v, muốn account_not_verified", err)
	}
	if keys := f.mr.Keys(); len(keys) != 0 {
		t.Fatalf("lỗi thì không được cấp mã, keys=%v", keys)
	}
}

func TestOAuthWeb_StateKhongMangThongTinApp(t *testing.T) {
	f := newOAuthMobileFixture(t)
	ctx := context.Background()
	authURL, err := f.svc.GetAuthURL(ctx, "google", &dto.DeviceInfoDTO{DeviceID: "d", DeviceName: "Chrome", OS: "macOS"}, dto.OAuthStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := f.mr.Get(constants.KeyOAuthState(stateFromAuthURL(t, authURL)))
	var st dto.OAuthState
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		t.Fatal(err)
	}
	if st.IsMobile() || st.Provider != "google" || st.DeviceName != "Chrome" {
		t.Fatalf("state web=%+v, muốn như cũ và không phải luồng app", st)
	}
	if ttl := f.mr.TTL(constants.KeyOAuthState(stateFromAuthURL(t, authURL))); ttl != 10*time.Minute {
		t.Fatalf("TTL state=%v, muốn 10 phút như cũ", ttl)
	}
}

// Review bảo mật 04/12/2026: provider chưa xác thực email thì không được tự liên kết vào tài khoản có sẵn theo email
// (chiếm tài khoản) và cũng không được tạo tài khoản mới; cả web lẫn app nhận mã cố định email_unverified.
func TestOAuth_EmailChuaDuocProviderXacThuc_KhongTuLienKetKhongDangNhap(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name      string
		emailOfUs string // email người dùng lấy từ provider
	}{
		{"trùng email tài khoản đã có", "hs@40study.test"},
		{"email mới (không tạo tài khoản)", "moi@40study.test"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newOAuthMobileFixture(t)
			f.provider.email = tc.emailOfUs
			f.provider.emailUnverified = true
			st := &dto.OAuthState{Provider: "google"}

			// Web: không đăng nhập. userRepo giả không cài CreateUser — tạo user sẽ panic, nên test cũng bắt nhánh tạo mới.
			if _, err := f.svc.HandleCallback(ctx, st, "provider-code"); OAuthErrorCode(err) != OAuthErrEmailUnverified {
				t.Fatalf("web: err=%v, muốn email_unverified", err)
			}
			if f.logins != 0 || len(f.links) != 0 {
				t.Fatalf("logins=%d links=%d, không được đăng nhập hay tạo liên kết", f.logins, len(f.links))
			}

			// App: không cấp mã.
			_, challenge := pkcePair()
			mst := &dto.OAuthState{Provider: "google", RedirectURI: testMobileRedirect, CodeChallenge: challenge}
			if _, err := f.svc.HandleMobileCallback(ctx, mst, "provider-code"); OAuthErrorCode(err) != OAuthErrEmailUnverified {
				t.Fatalf("app: err=%v, muốn email_unverified", err)
			}
			if keys := f.mr.Keys(); len(keys) != 0 || len(f.links) != 0 {
				t.Fatalf("không được cấp mã/tạo liên kết, keys=%v links=%d", keys, len(f.links))
			}
		})
	}
}

func TestOAuth_EmailDaXacThuc_VanTuLienKetTaiKhoanDaCo(t *testing.T) {
	f := newOAuthMobileFixture(t)
	resp, err := f.svc.HandleCallback(context.Background(), &dto.OAuthState{Provider: "google"}, "provider-code")
	if err != nil || resp.AccessToken != "at-"+f.user.ID.String() {
		t.Fatalf("resp=%+v err=%v", resp, err)
	}
	if l := f.links["google:g-1"]; l == nil || l.UserID != f.user.ID {
		t.Fatalf("phải tạo liên kết với user có sẵn, links=%v", f.links)
	}
}

package handler

import (
	"errors"
	"log"
	"net/url"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/config"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

func isSecureRequestOAuth(c *fiber.Ctx) bool {
	forwardedProto := strings.ToLower(c.Get("X-Forwarded-Proto"))
	if forwardedProto == "https" {
		return true
	}
	return strings.EqualFold(c.Protocol(), "https")
}

func getCookieDomainOAuth(c *fiber.Ctx) string {
	host := strings.ToLower(c.Hostname())
	if strings.HasSuffix(host, "fortex.ai.vn") {
		return ".fortex.ai.vn"
	}
	return ""
}

func getCookieSameSiteOAuth(c *fiber.Ctx) string {
	if getCookieDomainOAuth(c) != "" && isSecureRequestOAuth(c) {
		return "None"
	}
	return "Lax"
}

type OAuthHandler struct {
	oauthService service.OAuthServiceInterface
	cfg          *config.Config
}

func NewOAuthHandler(oauthService service.OAuthServiceInterface, cfg *config.Config) *OAuthHandler {
	return &OAuthHandler{
		oauthService: oauthService,
		cfg:          cfg,
	}
}

// RedirectToProvider xử lý GET /auth/oauth/:provider
// Tạo URL redirect tới provider (GitHub/Google/Facebook) rồi 302 redirect browser
// Frontend gọi bằng cách: window.location.href = "/api/auth/oauth/github?device_id=...&device_name=...&os=..."
// App mobile thêm redirect_uri (deep link trong allowlist) + code_challenge + code_challenge_method=S256 — xem
// service/oauth_mobile.go.
func (h *OAuthHandler) RedirectToProvider(c *fiber.Ctx) error {
	providerName := c.Params("provider") // "github", "google", "facebook"

	// Lấy device info từ query params (frontend truyền qua URL)
	deviceInfo := &dto.DeviceInfoDTO{
		DeviceID:   c.Query("device_id"),
		DeviceName: c.Query("device_name"),
		OS:         c.Query("os"),
	}
	opts := dto.OAuthStartOptions{
		RedirectURI:         c.Query("redirect_uri"),
		CodeChallenge:       c.Query("code_challenge"),
		CodeChallengeMethod: c.Query("code_challenge_method"),
		Mode:                c.Query("mode"),
	}

	// redirect_uri lạ: trả lỗi tại chỗ, TUYỆT ĐỐI không redirect về nó (open redirect, RFC 9700 §4.1). Kiểm trước mọi
	// lỗi khác để không có nhánh nào lỡ redirect về URI chưa qua allowlist.
	if opts.RedirectURI != "" && !h.oauthService.IsAllowedMobileRedirectURI(opts.RedirectURI) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"code":    "ERR_OAUTH_INVALID_REDIRECT_URI",
			"message": "redirect_uri không nằm trong danh sách được phép",
		})
	}

	// Gọi service tạo auth URL (bao gồm tạo state + lưu Redis)
	authURL, err := h.oauthService.GetAuthURL(c.Context(), providerName, deviceInfo, opts)
	if err != nil {
		if errors.Is(err, service.ErrOAuthInvalidRedirectURI) {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"code":    "ERR_OAUTH_INVALID_REDIRECT_URI",
				"message": "redirect_uri không nằm trong danh sách được phép",
			})
		}
		if opts.RedirectURI != "" {
			return h.redirectMobileError(c, opts.RedirectURI, err)
		}
		// Nếu provider không hỗ trợ hoặc lỗi khác → redirect về frontend với error
		return c.Redirect(h.cfg.FrontendURL+"/login?error="+url.QueryEscape(err.Error()), fiber.StatusTemporaryRedirect)
	}

	// 302 redirect tới provider (GitHub/Google/Facebook)
	return c.Redirect(authURL, fiber.StatusTemporaryRedirect)
}

// ProviderCallback xử lý GET /auth/oauth/:provider/callback
// Đây là endpoint mà provider (GitHub/Google/Facebook) redirect về sau khi user authorize
// Browser sẽ navigate trực tiếp tới URL này, KHÔNG phải AJAX call
func (h *OAuthHandler) ProviderCallback(c *fiber.Ctx) error {
	providerName := c.Params("provider")
	code := c.Query("code")
	state := c.Query("state")

	// Thiếu state: không biết lượt này của app hay web → về trang đăng nhập web như trước.
	if state == "" {
		errorMsg := c.Query("error_description", c.Query("error", "missing code or state"))
		return c.Redirect(h.cfg.FrontendURL+"/login?error="+url.QueryEscape(errorMsg), fiber.StatusTemporaryRedirect)
	}

	// Lấy + xoá state (một lần, nguyên tử) TRƯỚC mọi nhánh khác để biết phải trả kết quả/lỗi về app hay web.
	// redirect_uri trong state đã qua allowlist lúc bắt đầu và nằm phía server, client không sửa được.
	st, stateErr := h.oauthService.ConsumeState(c.Context(), providerName, state)

	// Thiếu code: người dùng từ chối/huỷ ở trang provider, hoặc provider báo lỗi.
	if code == "" {
		if st.IsMobile() {
			errCode := service.OAuthErrProvider
			if c.Query("error") == "access_denied" {
				errCode = service.OAuthErrAccessDenied
			}
			return h.redirectMobile(c, st.RedirectURI, url.Values{"error": {errCode}})
		}
		errorMsg := c.Query("error_description", c.Query("error", "missing code or state"))
		return c.Redirect(h.cfg.FrontendURL+"/login?error="+url.QueryEscape(errorMsg), fiber.StatusTemporaryRedirect)
	}

	if stateErr != nil {
		if st.IsMobile() {
			return h.redirectMobileError(c, st.RedirectURI, stateErr)
		}
		return c.Redirect(h.cfg.FrontendURL+"/login?error="+url.QueryEscape(stateErr.Error()), fiber.StatusTemporaryRedirect)
	}

	// Luồng app: chỉ trả MÃ MỘT LẦN qua deep link, không bao giờ đặt token vào URL/cookie.
	if st.IsMobile() {
		appCode, err := h.oauthService.HandleMobileCallback(c.Context(), st, code)
		if err != nil {
			return h.redirectMobileError(c, st.RedirectURI, err)
		}
		return h.redirectMobile(c, st.RedirectURI, url.Values{"code": {appCode}})
	}

	// Gọi service xử lý callback: exchange code, tìm/tạo user, login
	result, err := h.oauthService.HandleCallback(c.Context(), st, code)
	if err != nil {
		return c.Redirect(h.cfg.FrontendURL+"/login?error="+url.QueryEscape(err.Error()), fiber.StatusTemporaryRedirect)
	}

	// Nếu login thành công (completed = true, có tokens)
	if result.Completed && result.AccessToken != "" {
		secure := isSecureRequestOAuth(c)
		domain := getCookieDomainOAuth(c)
		sameSite := getCookieSameSiteOAuth(c)

		// Set cookies — dùng chung logic với auth_handler
		c.Cookie(&fiber.Cookie{
			Name:     "accessToken",
			Value:    result.AccessToken,
			Path:     "/",
			Domain:   domain,
			Expires:  time.Now().Add(h.cfg.JWTAccessExpiration),
			HTTPOnly: true,
			Secure:   secure,
			SameSite: sameSite,
		})
		c.Cookie(&fiber.Cookie{
			Name:     "rfToken",
			Value:    result.RefreshToken,
			Path:     "/",
			Domain:   domain,
			Expires:  time.Now().Add(h.cfg.JWTRefreshExpiration),
			HTTPOnly: true,
			Secure:   secure,
			SameSite: sameSite,
		})

		// Redirect về frontend với access_token — FE lưu vào store.
		// Rủi ro đã biết (04/12/2026): token nằm trong URL (lịch sử trình duyệt, log proxy, Referer). Chưa chuyển web
		// sang đổi mã như app vì cần sửa cả web; cookie HttpOnly ở trên đã đủ cho web nên nên bỏ token khỏi URL sau.
		return c.Redirect(
			h.cfg.FrontendURL+"/oauth/callback?status=success&access_token="+url.QueryEscape(result.AccessToken),
			fiber.StatusTemporaryRedirect,
		)
	}

	// User mới chưa có role → redirect sang chọn role đăng ký
	if result.NeedsRoleRegistration && result.SessionToken != "" {
		return c.Redirect(
			h.cfg.FrontendURL+"/oauth/callback?status=needs_role&session_token="+url.QueryEscape(result.SessionToken),
			fiber.StatusTemporaryRedirect,
		)
	}

	// Nếu cần chọn role (multi-role user) → redirect về trang chọn role
	if result.SessionToken != "" {
		return c.Redirect(
			h.cfg.FrontendURL+"/oauth/callback?status=select_role&session_token="+url.QueryEscape(result.SessionToken),
			fiber.StatusTemporaryRedirect,
		)
	}

	// Fallback — không nên xảy ra, nếu có lỗi thì redirect về frontend với error
	return c.Redirect(h.cfg.FrontendURL+"/login?error=unexpected_oauth_result", fiber.StatusTemporaryRedirect)
}

// ExchangeMobileCode xử lý POST /auth/oauth/exchange: app mobile đổi mã một lần (nhận qua deep link) + code_verifier
// lấy phản hồi đăng nhập, CÙNG dạng POST /auth/login ({message, data: LoginResponseDto}). Không đặt cookie: app dùng
// token trong body.
func (h *OAuthHandler) ExchangeMobileCode(c *fiber.Ctx) error {
	var req dto.OAuthExchangeRequestDto
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"code":    "ERR_INVALID_REQUEST",
			"message": "Invalid request body",
		})
	}
	if errs := utils.ValidateStruct(req); len(errs) > 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"code":    "ERR_VALIDATION",
			"message": "Validation failed",
			"errors":  errs,
		})
	}

	response, err := h.oauthService.ExchangeMobileCode(c.Context(), req)
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}
	// Phản hồi chứa access/refresh token: cấm mọi cache (proxy, HTTP cache của client) lưu lại.
	c.Set(fiber.HeaderCacheControl, "no-store")
	c.Set(fiber.HeaderPragma, "no-cache")
	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Login successful",
		"data":    response,
	})
}

// redirectMobileError: lỗi luồng app về deep link chỉ mang MÃ lỗi cố định, không mang câu lỗi thô của service.
func (h *OAuthHandler) redirectMobileError(c *fiber.Ctx, redirectURI string, err error) error {
	errCode := service.OAuthErrorCode(err)
	if errCode == service.OAuthErrServer {
		log.Printf("[ERROR] OAuth mobile %s %s: %v", c.Method(), c.Path(), err)
	}
	return h.redirectMobile(c, redirectURI, url.Values{"error": {errCode}})
}

// redirectMobile ghép tham số vào redirect_uri. Phòng thủ chiều sâu: kiểm lại allowlist ngay trước khi redirect, kể cả
// khi redirect_uri lấy từ state phía server.
func (h *OAuthHandler) redirectMobile(c *fiber.Ctx, redirectURI string, params url.Values) error {
	if !h.oauthService.IsAllowedMobileRedirectURI(redirectURI) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"code":    "ERR_OAUTH_INVALID_REDIRECT_URI",
			"message": "redirect_uri không nằm trong danh sách được phép",
		})
	}
	u, err := url.Parse(redirectURI)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"code":    "ERR_OAUTH_INVALID_REDIRECT_URI",
			"message": "redirect_uri không nằm trong danh sách được phép",
		})
	}
	q := u.Query()
	for k, vs := range params {
		for _, v := range vs {
			q.Set(k, v)
		}
	}
	u.RawQuery = q.Encode()
	// Không cho trang trung gian/trình duyệt lưu URL chứa mã một lần.
	c.Set(fiber.HeaderCacheControl, "no-store")
	c.Set("Referrer-Policy", "no-referrer")
	return c.Redirect(u.String(), fiber.StatusTemporaryRedirect)
}

// ListEnabledProviders xử lý GET /auth/oauth/providers (public): tên các provider OAuth server đã cấu hình đủ.
// Không trả client ID hay bất kỳ cấu hình nào khác.
func (h *OAuthHandler) ListEnabledProviders(c *fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "public, max-age=300")
	return c.JSON(fiber.Map{
		"message": "OAuth providers fetched successfully",
		"data":    fiber.Map{"providers": h.oauthService.EnabledProviders()},
	})
}

// ListLinkedAccounts xử lý GET /auth/linked-accounts
// Trả về danh sách các OAuth provider đã liên kết với user hiện tại
func (h *OAuthHandler) ListLinkedAccounts(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"error": "unauthorized",
		})
	}

	accounts, err := h.oauthService.ListLinkedAccounts(c.Context(), userID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to fetch linked accounts",
			"error":   err.Error(),
		})
	}

	return c.JSON(fiber.Map{
		"message": "Linked accounts fetched successfully",
		"data":    accounts,
	})
}

// DisconnectProvider xử lý DELETE /auth/linked-accounts/:provider
// Ngắt liên kết OAuth provider khỏi tài khoản user
func (h *OAuthHandler) DisconnectProvider(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"error": "unauthorized",
		})
	}

	providerName := c.Params("provider")
	if providerName == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "provider is required",
		})
	}

	if err := h.oauthService.DisconnectProvider(c.Context(), userID, providerName); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Failed to disconnect provider",
			"error":   err.Error(),
		})
	}

	return c.JSON(fiber.Map{
		"message": "Provider disconnected successfully",
	})
}

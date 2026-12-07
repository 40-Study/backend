package app

import (
	"log"
	"net/http"
	"sort"
	"strings"

	"study.com/v1/internal/config"
	"study.com/v1/internal/thirdparty/oauth"
)

// buildOAuthProviders đăng ký provider OAuth nào được cấu hình ĐỦ (client ID, client secret, redirect URL).
// Thiếu một trong ba thì provider không dùng được (đổi code thất bại hoặc provider từ chối redirect), nên bỏ qua và
// ghi cảnh báo nêu TÊN biến thiếu (không bao giờ ghi giá trị). Thêm provider mới: tạo file trong thirdparty/oauth/ rồi
// thêm một nhánh ở đây.
func buildOAuthProviders(cfg *config.Config, httpClient *http.Client) map[string]oauth.OAuthProvider {
	providers := make(map[string]oauth.OAuthProvider)

	if oauthConfigComplete("github", map[string]string{
		"GITHUB_CLIENT_ID":     cfg.GitHub.ClientID,
		"GITHUB_CLIENT_SECRET": cfg.GitHub.ClientSecret,
		"GITHUB_REDIRECT_URL":  cfg.GitHub.RedirectURL,
	}) {
		providers["github"] = oauth.NewGitHubProvider(&cfg.GitHub, httpClient)
	}
	if oauthConfigComplete("google", map[string]string{
		"GOOGLE_CLIENT_ID":     cfg.Google.ClientID,
		"GOOGLE_CLIENT_SECRET": cfg.Google.ClientSecret,
		"GOOGLE_REDIRECT_URL":  cfg.Google.RedirectURL,
	}) {
		providers["google"] = oauth.NewGoogleProvider(&oauth.GoogleOAuthConfig{
			ClientID:     cfg.Google.ClientID,
			ClientSecret: cfg.Google.ClientSecret,
			RedirectURL:  cfg.Google.RedirectURL,
		}, httpClient)
	}
	if oauthConfigComplete("facebook", map[string]string{
		"FACEBOOK_CLIENT_ID":     cfg.Facebook.ClientID,
		"FACEBOOK_CLIENT_SECRET": cfg.Facebook.ClientSecret,
		"FACEBOOK_REDIRECT_URL":  cfg.Facebook.RedirectURL,
	}) {
		providers["facebook"] = oauth.NewFacebookProvider(&oauth.FacebookOAuthConfig{
			ClientID:     cfg.Facebook.ClientID,
			ClientSecret: cfg.Facebook.ClientSecret,
			RedirectURL:  cfg.Facebook.RedirectURL,
		}, httpClient)
	}
	return providers
}

// oauthConfigComplete: true khi mọi biến đều có giá trị. Không biến nào có giá trị = provider cố ý tắt, im lặng;
// có một phần = cấu hình dở, cảnh báo tên các biến còn thiếu.
func oauthConfigComplete(provider string, vars map[string]string) bool {
	var missing []string
	for name, value := range vars {
		if strings.TrimSpace(value) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		return true
	}
	if len(missing) < len(vars) {
		sort.Strings(missing)
		log.Printf("Warning: OAuth %s disabled, missing %s", provider, strings.Join(missing, ", "))
	}
	return false
}

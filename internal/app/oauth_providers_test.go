package app

import (
	"net/http"
	"testing"

	"study.com/v1/internal/config"
)

func TestBuildOAuthProvidersRegistersOnlyFullyConfiguredProviders(t *testing.T) {
	cfg := &config.Config{}
	cfg.Google.ClientID = "google-id"
	cfg.Google.ClientSecret = "google-secret"
	cfg.Google.RedirectURL = "http://localhost:5001/api/auth/oauth/google/callback"
	// Facebook cấu hình dở: có ID nhưng thiếu secret -> không được bật.
	cfg.Facebook.ClientID = "fb-id"
	cfg.Facebook.RedirectURL = "http://localhost:5001/api/auth/oauth/facebook/callback"
	// GitHub để trống hoàn toàn -> tắt.

	providers := buildOAuthProviders(cfg, http.DefaultClient)

	if _, ok := providers["google"]; !ok {
		t.Fatalf("google đủ cấu hình phải được bật")
	}
	if _, ok := providers["facebook"]; ok {
		t.Fatalf("facebook thiếu secret không được bật")
	}
	if _, ok := providers["github"]; ok {
		t.Fatalf("github không cấu hình không được bật")
	}
	if len(providers) != 1 {
		t.Fatalf("muốn 1 provider, có %d", len(providers))
	}
}

func TestOAuthConfigCompleteTreatsWhitespaceAsMissing(t *testing.T) {
	if oauthConfigComplete("x", map[string]string{"A": "a", "B": "  "}) {
		t.Fatalf("giá trị chỉ có khoảng trắng phải tính là thiếu")
	}
	if !oauthConfigComplete("x", map[string]string{"A": "a", "B": "b"}) {
		t.Fatalf("đủ biến phải trả true")
	}
}

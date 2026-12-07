package handler

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/config"
	"study.com/v1/internal/service"
	"study.com/v1/internal/thirdparty/oauth"
)

// Route /oauth/providers phải đăng ký trước /oauth/:provider; test dựng đúng thứ tự đó như auth_router.go.
func TestListEnabledProvidersReturnsOnlyRegisteredNamesSorted(t *testing.T) {
	svc := service.NewOAuthService(&config.Config{}, nil, nil, nil, nil, nil, nil, map[string]oauth.OAuthProvider{
		"google":   hOAuthProvider{},
		"facebook": hOAuthProvider{},
	})
	h := NewOAuthHandler(svc, &config.Config{FrontendURL: hFrontendURL})
	app := fiber.New()
	app.Get("/auth/oauth/providers", h.ListEnabledProviders)
	app.Get("/auth/oauth/:provider", h.RedirectToProvider)

	resp, err := app.Test(httptest.NewRequest("GET", "/auth/oauth/providers", nil))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("status = %d, muốn 200", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	var got struct {
		Data struct {
			Providers []string `json:"providers"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("json: %v (%s)", err, body)
	}
	if len(got.Data.Providers) != 2 || got.Data.Providers[0] != "facebook" || got.Data.Providers[1] != "google" {
		t.Fatalf("providers = %v, muốn [facebook google]", got.Data.Providers)
	}
}

func TestListEnabledProvidersIsEmptyListWhenNothingConfigured(t *testing.T) {
	svc := service.NewOAuthService(&config.Config{}, nil, nil, nil, nil, nil, nil, map[string]oauth.OAuthProvider{})
	h := NewOAuthHandler(svc, &config.Config{})
	app := fiber.New()
	app.Get("/auth/oauth/providers", h.ListEnabledProviders)

	resp, err := app.Test(httptest.NewRequest("GET", "/auth/oauth/providers", nil))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	if string(body) == "" || !json.Valid(body) {
		t.Fatalf("body không hợp lệ: %s", body)
	}
	var got map[string]map[string][]string
	_ = json.Unmarshal(body, &got)
	if p, ok := got["data"]["providers"]; !ok || p == nil || len(p) != 0 {
		t.Fatalf("muốn providers = [] (không null), có %s", body)
	}
}

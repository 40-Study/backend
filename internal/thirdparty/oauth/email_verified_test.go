package oauth

// Review bảo mật 04/12/2026: OAuthUserInfo.EmailVerified quyết định service có được tự liên kết/tạo tài khoản theo
// email hay không. Dùng RoundTripper giả thay API thật, không gọi mạng.

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"study.com/v1/internal/config"
)

type fakeRoundTripper map[string]string // path → body JSON (200)

func (f fakeRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	body, ok := f[r.URL.Path]
	status := http.StatusOK
	if !ok {
		status, body = http.StatusNotFound, `{}`
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
}

func TestGoogleUserToOAuthInfo_EmailVerifiedTheoVerifiedEmail(t *testing.T) {
	if info := googleUserToOAuthInfo(googleUserResponse{ID: "g", Email: "a@x.test", VerifiedEmail: false}); info.EmailVerified {
		t.Fatal("verified_email=false phải là chưa xác thực")
	}
	if info := googleUserToOAuthInfo(googleUserResponse{ID: "g", Email: "a@x.test", VerifiedEmail: true}); !info.EmailVerified {
		t.Fatal("verified_email=true phải là đã xác thực")
	}
	if info := googleUserToOAuthInfo(googleUserResponse{ID: "g", VerifiedEmail: true}); info.EmailVerified {
		t.Fatal("không có email thì không thể là đã xác thực")
	}
}

func newGitHubTest(rt fakeRoundTripper) *GitHubProvider {
	return NewGitHubProvider(&config.GithubOAuthConfig{}, &http.Client{Transport: rt})
}

func TestGitHub_EmailCongKhaiChuaVerified_KhongDanhDauDaXacThuc(t *testing.T) {
	p := newGitHubTest(fakeRoundTripper{
		"/user":        `{"id":1,"login":"a","email":"pub@x.test"}`,
		"/user/emails": `[{"email":"pub@x.test","primary":false,"verified":false},{"email":"main@x.test","primary":true,"verified":true}]`,
	})
	info, err := p.GetUserInfo("tok")
	if err != nil || info.EmailVerified || *info.Email != "pub@x.test" {
		t.Fatalf("info=%+v err=%v, email công khai chưa verified phải EmailVerified=false", info, err)
	}
}

func TestGitHub_EmailCongKhaiDaVerified_DanhDauDaXacThuc(t *testing.T) {
	p := newGitHubTest(fakeRoundTripper{
		"/user":        `{"id":1,"login":"a","email":"Pub@x.test"}`,
		"/user/emails": `[{"email":"pub@x.test","primary":true,"verified":true}]`,
	})
	info, err := p.GetUserInfo("tok")
	if err != nil || !info.EmailVerified {
		t.Fatalf("info=%+v err=%v", info, err)
	}
}

func TestGitHub_EmailCongKhai_KhongDocDuocDanhSachEmail_CoiNhuChuaXacThuc(t *testing.T) {
	p := newGitHubTest(fakeRoundTripper{"/user": `{"id":1,"login":"a","email":"pub@x.test"}`})
	info, err := p.GetUserInfo("tok")
	if err != nil || info.EmailVerified {
		t.Fatalf("info=%+v err=%v", info, err)
	}
}

func TestGitHub_EmailAn_LayPrimaryVerified(t *testing.T) {
	p := newGitHubTest(fakeRoundTripper{
		"/user":        `{"id":1,"login":"a","email":null}`,
		"/user/emails": `[{"email":"x@x.test","primary":true,"verified":true}]`,
	})
	info, err := p.GetUserInfo("tok")
	if err != nil || !info.EmailVerified || *info.Email != "x@x.test" {
		t.Fatalf("info=%+v err=%v", info, err)
	}
}

func TestFacebook_CoEmail_CoiNhuDaXacThuc_KhongCoEmail_Khong(t *testing.T) {
	p := NewFacebookProvider(&FacebookOAuthConfig{}, &http.Client{Transport: fakeRoundTripper{"/me": `{"id":"1","name":"A","email":"a@x.test"}`}})
	info, err := p.GetUserInfo("tok")
	if err != nil || !info.EmailVerified {
		t.Fatalf("info=%+v err=%v", info, err)
	}
	p = NewFacebookProvider(&FacebookOAuthConfig{}, &http.Client{Transport: fakeRoundTripper{"/me": `{"id":"1","name":"A"}`}})
	info, err = p.GetUserInfo("tok")
	if err != nil || info.EmailVerified || info.Email != nil {
		t.Fatalf("info=%+v err=%v", info, err)
	}
}

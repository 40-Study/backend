package utils

import (
	"errors"
	"fmt"
	"net/textproto"
	"testing"

	"study.com/v1/internal/config"
)

func TestIsReservedEmailDomain(t *testing.T) {
	cases := map[string]bool{
		"a@example.com":           true,
		"a@EXAMPLE.NET":           true,
		"a@example.org":           true,
		"a@mail.example.com":      true,
		"a@foo.test":              true,
		"a@foo.invalid":           true,
		"a@foo.localhost":         true,
		"a@localhost":             true,
		"a@foo.example":           true,
		"a@example.com.":          true,
		"a@gmail.com":             false,
		"a@notexample.com":        false,
		"a@example.com.vn":        false,
		"a@contest.org":           false,
		"a@40study.edu.vn":        false,
		"no-at-sign":              false,
		"a@testing.com":           false,
		"qa10-inv-1@example.com ": true,
	}
	for email, want := range cases {
		if got := IsReservedEmailDomain(email); got != want {
			t.Errorf("IsReservedEmailDomain(%q) = %v, want %v", email, got, want)
		}
	}
}

func TestIsPermanentEmailError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"too many logins 454", &textproto.Error{Code: 454, Msg: "Too many login attempts"}, false},
		{"mailbox busy 450", &textproto.Error{Code: 450}, false},
		{"unknown recipient 550", &textproto.Error{Code: 550, Msg: "no such user"}, true},
		{"invalid address 553", &textproto.Error{Code: 553}, true},
		{"wrapped 5xx", fmt.Errorf("send: %w", &textproto.Error{Code: 551}), true},
		{"gmail daily quota 550 5.4.5", &textproto.Error{Code: 550, Msg: "5.4.5 Daily user sending quota exceeded."}, false},
		{"auth rejected 535", &textproto.Error{Code: 535}, false},
		{"auth required 530", &textproto.Error{Code: 530}, false},
		{"network error", errors.New("dial tcp: i/o timeout"), false},
		{"reserved domain", ErrReservedEmailDomain, true},
		{"invalid address", ErrInvalidEmailAddress, true},
	}
	for _, c := range cases {
		if got := IsPermanentEmailError(c.err); got != c.want {
			t.Errorf("%s: IsPermanentEmailError = %v, want %v", c.name, got, c.want)
		}
	}
}

// Địa chỉ dành riêng bị từ chối trước khi mở kết nối SMTP: host bất khả dụng mà vẫn trả đúng lỗi, ngay lập tức.
func TestSendInvitationEmail_RejectsUndeliverableBeforeSMTP(t *testing.T) {
	cfg := &config.Config{SMTPHost: "smtp.invalid", SMTPPort: 1}
	if err := SendInvitationEmail(cfg, "x@example.com", "S", "parent", "tok"); !errors.Is(err, ErrReservedEmailDomain) {
		t.Errorf("reserved: err = %v", err)
	}
	if err := SendInvitationEmail(cfg, "not-an-email", "S", "parent", "tok"); !errors.Is(err, ErrInvalidEmailAddress) {
		t.Errorf("invalid: err = %v", err)
	}
}

package utils

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestOrgOwnerTransferAcceptURL(t *testing.T) {
	org := uuid.MustParse("11111111-2222-3333-4444-555555555555")
	if got := OrgOwnerTransferAcceptURL("https://app.fortex.vn/", org); got != "https://app.fortex.vn/ownership-transfer/accept?org="+org.String() {
		t.Fatalf("link = %q", got)
	}
	if got := OrgOwnerTransferAcceptURL("  ", org); got != "" {
		t.Fatalf("FRONTEND_URL rỗng phải không có link, got %q", got)
	}
}

func TestOrgOwnerTransferOTPBody_LinkEscaped(t *testing.T) {
	body := orgOwnerTransferOTPBody("<b>Org</b>", "A&B", "123456", `https://x.test/ownership-transfer/accept?org=1&"x"`, 15)
	if !strings.Contains(body, `href="https://x.test/ownership-transfer/accept?org=1&amp;&#34;x&#34;"`) {
		t.Fatalf("link phải được escape trong href: %s", body)
	}
	if strings.Contains(body, "<b>Org</b>") || !strings.Contains(body, "&lt;b&gt;Org&lt;/b&gt;") {
		t.Fatal("tên tổ chức phải được escape")
	}
	if strings.Contains(orgOwnerTransferOTPBody("Org", "A", "123456", "", 15), "<a ") {
		t.Fatal("không có acceptURL thì không chèn link")
	}
}

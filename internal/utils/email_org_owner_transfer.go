package utils

import (
	"fmt"
	"html"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"study.com/v1/internal/config"
)

// OrgOwnerTransferAcceptURL (GD0 B0d) dựng link màn nhận quyền sở hữu trên web:
// <FRONTEND_URL>/ownership-transfer/accept?org=<orgID>. FRONTEND_URL rỗng thì trả "" (email không có link).
func OrgOwnerTransferAcceptURL(frontendURL string, orgID uuid.UUID) string {
	base := strings.TrimRight(strings.TrimSpace(frontendURL), "/")
	if base == "" {
		return ""
	}
	return base + "/ownership-transfer/accept?org=" + url.QueryEscape(orgID.String())
}

// SendOrgOwnerTransferOTP (GD0 B0d) gửi mã xác nhận NHẬN quyền sở hữu tổ chức tới người được chuyển. Tên tổ chức và người
// chuyển do người dùng đặt nên được escape trước khi chèn vào HTML; acceptURL (OrgOwnerTransferAcceptURL) cũng được escape,
// rỗng thì bỏ đoạn link. Không log mã.
func SendOrgOwnerTransferOTP(cfg *config.Config, to, orgName, fromName, otp, acceptURL string, ttlMinutes int) error {
	subject := "Mã xác nhận nhận quyền sở hữu tổ chức trên forteX"
	return SendEmail(cfg, []string{to}, subject, orgOwnerTransferOTPBody(orgName, fromName, otp, acceptURL, ttlMinutes))
}

func orgOwnerTransferOTPBody(orgName, fromName, otp, acceptURL string, ttlMinutes int) string {
	link := ""
	if acceptURL != "" {
		escaped := html.EscapeString(acceptURL)
		link = fmt.Sprintf(`<p style="margin:0 0 20px;"><a href="%s" style="color:#1a73e8;">Mở màn hình nhận quyền sở hữu</a> (%s)</p>
    `, escaped, escaped)
	}
	return fmt.Sprintf(`<!DOCTYPE html>
<html lang="vi"><head><meta charset="UTF-8"></head>
<body style="margin:0;padding:20px;background:#f8f9fa;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Arial,sans-serif;color:#202124;font-size:14px;line-height:1.5;">
  <div style="max-width:600px;margin:0 auto;background:#ffffff;border-radius:3px;padding:20px;">
    <h2 style="margin:0 0 20px;font-size:20px;">Nhận quyền sở hữu tổ chức</h2>
    <p style="margin:0 0 20px;">%s muốn chuyển quyền sở hữu tổ chức <strong>%s</strong> cho bạn. Mã xác nhận của bạn là:</p>
    <p style="margin:0 0 20px;font-size:28px;font-weight:bold;letter-spacing:6px;">%s</p>
    <p style="margin:0 0 20px;">Mã có hiệu lực trong %d phút. Nhập mã ở màn hình nhận quyền sở hữu tổ chức để trở thành chủ tổ chức.</p>
    %s<p style="margin:0;color:#5f6368;">Nếu bạn không muốn nhận, hãy bỏ qua email này: yêu cầu sẽ tự hết hạn.</p>
  </div>
</body></html>`, html.EscapeString(fromName), html.EscapeString(orgName), otp, ttlMinutes, link)
}

// SendOrgOwnerTransferNotice (GD0 B0d, review M2) báo cho chủ tổ chức (người chuyển và các chủ khác) khi có yêu cầu chuyển
// quyền sở hữu (accepted=false) hoặc khi quyền đã được chuyển (accepted=true). Không chứa OTP. Tên do người dùng đặt được
// escape.
func SendOrgOwnerTransferNotice(cfg *config.Config, to, orgName, fromName, toName string, accepted bool) error {
	subject := "Có yêu cầu chuyển quyền sở hữu tổ chức trên forteX"
	title := "Yêu cầu chuyển quyền sở hữu tổ chức"
	line := fmt.Sprintf("%s vừa tạo yêu cầu chuyển quyền sở hữu tổ chức <strong>%s</strong> cho %s. Người nhận cần nhập mã xác nhận gửi tới email của họ để hoàn tất.",
		html.EscapeString(fromName), html.EscapeString(orgName), html.EscapeString(toName))
	if accepted {
		subject = "Quyền sở hữu tổ chức trên forteX đã được chuyển"
		title = "Quyền sở hữu tổ chức đã được chuyển"
		line = fmt.Sprintf("Quyền sở hữu tổ chức <strong>%s</strong> đã được chuyển từ %s sang %s.",
			html.EscapeString(orgName), html.EscapeString(fromName), html.EscapeString(toName))
	}
	body := fmt.Sprintf(`<!DOCTYPE html>
<html lang="vi"><head><meta charset="UTF-8"></head>
<body style="margin:0;padding:20px;background:#f8f9fa;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Arial,sans-serif;color:#202124;font-size:14px;line-height:1.5;">
  <div style="max-width:600px;margin:0 auto;background:#ffffff;border-radius:3px;padding:20px;">
    <h2 style="margin:0 0 20px;font-size:20px;">%s</h2>
    <p style="margin:0 0 20px;">%s</p>
    <p style="margin:0;color:#5f6368;">Nếu bạn không biết về thay đổi này, hãy đổi mật khẩu, đăng xuất khỏi các thiết bị lạ và liên hệ quản trị hệ thống ngay.</p>
  </div>
</body></html>`, title, line)
	return SendEmail(cfg, []string{to}, subject, body)
}

// SendOrgOwnerTransferInitiatorOTP (GD0 B0d, review verify) gửi mã xác nhận cho NGƯỜI CHUYỂN có tài khoản chưa đặt mật khẩu
// (thay cho bước nhập mật khẩu). Tên do người dùng đặt được escape. Không log mã.
func SendOrgOwnerTransferInitiatorOTP(cfg *config.Config, to, orgName, toName, otp string, ttlMinutes int) error {
	subject := "Mã xác nhận chuyển quyền sở hữu tổ chức trên forteX"
	return SendEmail(cfg, []string{to}, subject, orgOwnerTransferInitiatorOTPBody(orgName, toName, otp, ttlMinutes))
}

func orgOwnerTransferInitiatorOTPBody(orgName, toName, otp string, ttlMinutes int) string {
	return fmt.Sprintf(`<!DOCTYPE html>
<html lang="vi"><head><meta charset="UTF-8"></head>
<body style="margin:0;padding:20px;background:#f8f9fa;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Arial,sans-serif;color:#202124;font-size:14px;line-height:1.5;">
  <div style="max-width:600px;margin:0 auto;background:#ffffff;border-radius:3px;padding:20px;">
    <h2 style="margin:0 0 20px;font-size:20px;">Xác nhận chuyển quyền sở hữu tổ chức</h2>
    <p style="margin:0 0 20px;">Bạn đang chuyển quyền sở hữu tổ chức <strong>%s</strong> cho %s. Mã xác nhận của bạn là:</p>
    <p style="margin:0 0 20px;font-size:28px;font-weight:bold;letter-spacing:6px;">%s</p>
    <p style="margin:0 0 20px;">Mã có hiệu lực trong %d phút. Nhập mã ở màn hình chuyển quyền sở hữu để gửi yêu cầu tới người nhận.</p>
    <p style="margin:0;color:#5f6368;">Nếu bạn không thực hiện thao tác này, đừng chia sẻ mã: hãy đăng xuất khỏi các thiết bị lạ và liên hệ quản trị hệ thống ngay.</p>
  </div>
</body></html>`, html.EscapeString(orgName), html.EscapeString(toName), otp, ttlMinutes)
}

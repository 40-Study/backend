package utils

import (
	"fmt"
	"html"

	"study.com/v1/internal/config"
)

// SendOrgOwnerTransferOTP (GD0 B0d) gửi mã xác nhận NHẬN quyền sở hữu tổ chức tới người được chuyển. Tên tổ chức và người
// chuyển do người dùng đặt nên được escape trước khi chèn vào HTML. Không log mã.
func SendOrgOwnerTransferOTP(cfg *config.Config, to, orgName, fromName, otp string, ttlMinutes int) error {
	subject := "Mã xác nhận nhận quyền sở hữu tổ chức trên forteX"
	body := fmt.Sprintf(`<!DOCTYPE html>
<html lang="vi"><head><meta charset="UTF-8"></head>
<body style="margin:0;padding:20px;background:#f8f9fa;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Arial,sans-serif;color:#202124;font-size:14px;line-height:1.5;">
  <div style="max-width:600px;margin:0 auto;background:#ffffff;border-radius:3px;padding:20px;">
    <h2 style="margin:0 0 20px;font-size:20px;">Nhận quyền sở hữu tổ chức</h2>
    <p style="margin:0 0 20px;">%s muốn chuyển quyền sở hữu tổ chức <strong>%s</strong> cho bạn. Mã xác nhận của bạn là:</p>
    <p style="margin:0 0 20px;font-size:28px;font-weight:bold;letter-spacing:6px;">%s</p>
    <p style="margin:0 0 20px;">Mã có hiệu lực trong %d phút. Nhập mã ở màn hình nhận quyền sở hữu tổ chức để trở thành chủ tổ chức.</p>
    <p style="margin:0;color:#5f6368;">Nếu bạn không muốn nhận, hãy bỏ qua email này: yêu cầu sẽ tự hết hạn.</p>
  </div>
</body></html>`, html.EscapeString(fromName), html.EscapeString(orgName), otp, ttlMinutes)
	return SendEmail(cfg, []string{to}, subject, body)
}

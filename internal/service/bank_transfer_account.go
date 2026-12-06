package service

import (
	"os"
	"strings"
	"sync"
)

// Tài khoản nhận chuyển khoản dùng chung cho đơn khoá học, mua xu và phí sàn. App nạp giá trị từ
// Config (viper: file cấu hình + biến môi trường) lúc khởi tạo; khoá nào chưa được nạp thì đọc biến
// môi trường cùng tên (test, công cụ chạy riêng không qua InitServices).
var bankTransferAccount struct {
	sync.RWMutex
	bankName, accountNumber, accountName string
}

// ConfigureBankTransferAccount đặt tài khoản nhận tiền hiện trong hộp thanh toán. Gọi một lần lúc khởi tạo app.
func ConfigureBankTransferAccount(bankName, accountNumber, accountName string) {
	bankTransferAccount.Lock()
	defer bankTransferAccount.Unlock()
	bankTransferAccount.bankName = strings.TrimSpace(bankName)
	bankTransferAccount.accountNumber = strings.TrimSpace(accountNumber)
	bankTransferAccount.accountName = strings.TrimSpace(accountName)
}

func bankTransferAccountInfo() (bankName, accountNumber, accountName string) {
	bankTransferAccount.RLock()
	defer bankTransferAccount.RUnlock()
	pick := func(configured, envKey string) string {
		if configured != "" {
			return configured
		}
		return strings.TrimSpace(os.Getenv(envKey))
	}
	return pick(bankTransferAccount.bankName, "MB_BANK_NAME"),
		pick(bankTransferAccount.accountNumber, "MB_ACCOUNT_NO"),
		pick(bankTransferAccount.accountName, "BANK_ACCOUNT_NAME")
}

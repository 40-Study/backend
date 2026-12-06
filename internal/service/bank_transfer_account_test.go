package service

import "testing"

func TestBankTransferAccountInfo_UuTienConfigRoiMoiDenBienMoiTruong(t *testing.T) {
	t.Cleanup(func() { ConfigureBankTransferAccount("", "", "") })
	t.Setenv("MB_BANK_NAME", "EnvBank")
	t.Setenv("MB_ACCOUNT_NO", "111")
	t.Setenv("BANK_ACCOUNT_NAME", "ENV NAME")

	// Chưa nạp từ Config: đọc biến môi trường.
	ConfigureBankTransferAccount("", "", "")
	if b, n, a := bankTransferAccountInfo(); b != "EnvBank" || n != "111" || a != "ENV NAME" {
		t.Fatalf("env fallback = %q %q %q", b, n, a)
	}

	// Giá trị từ Config (khoá trong file cấu hình khi chạy go run) thắng; khoá trống vẫn rơi về biến môi trường.
	ConfigureBankTransferAccount(" MBBank ", "0123456789", "")
	if b, n, a := bankTransferAccountInfo(); b != "MBBank" || n != "0123456789" || a != "ENV NAME" {
		t.Fatalf("config = %q %q %q", b, n, a)
	}
}

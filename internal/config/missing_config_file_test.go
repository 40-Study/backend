package config

import (
	"errors"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/spf13/viper"
)

// Thiếu file .env (binary chạy ngoài repo, container chỉ có biến môi trường) không được làm hỏng khởi động: viper
// SetConfigFile trả lỗi mở file *fs.PathError, không phải ConfigFileNotFoundError.
func TestIsMissingConfigFile(t *testing.T) {
	_, openErr := os.Open("/definitely/not/here/.env")
	if !isMissingConfigFile(openErr) {
		t.Fatalf("file không tồn tại phải được bỏ qua: %v", openErr)
	}
	if !isMissingConfigFile(viper.ConfigFileNotFoundError{}) {
		t.Fatal("ConfigFileNotFoundError phải được bỏ qua")
	}
	if isMissingConfigFile(errors.New("While parsing config: bad line")) {
		t.Fatal("lỗi đọc / cú pháp file có thật phải được báo")
	}
}

// Chạy chỉ với biến môi trường: mọi khoá cấu hình (kể cả trong struct OAuth lồng nhau) phải được gắn với biến môi
// trường, nếu không Unmarshal bỏ qua JWT_SECRET, DB_HOST... khi không có file .env.
func TestConfigEnvKeysCoverAllFields(t *testing.T) {
	keys := configEnvKeys(reflect.TypeOf(Config{}))
	for _, want := range []string{"JWT_SECRET", "DB_HOST", "TRANSACTION_SERVICE_PORT", "GITHUB_CLIENT_ID", "PAYMENT_RECONCILE_INTERVAL_MINUTES"} {
		if !slices.Contains(keys, want) {
			t.Fatalf("thiếu khoá %s trong %v", want, keys)
		}
	}
	if slices.Contains(keys, "-") || slices.Contains(keys, "") {
		t.Fatalf("khoá rỗng / bị bỏ qua lọt vào danh sách: %v", keys)
	}
}

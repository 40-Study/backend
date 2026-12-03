package apperr

import (
	"errors"
	"testing"
)

// WithFields gọi trên lỗi dùng chung (biến cấp package) không được sửa lỗi gốc: trước đây nó gán Fields vào chính e,
// nên một request gắn khoá phụ sẽ làm mọi request sau nhận lại khoá đó.
func TestWithFields_TraBanSaoKhongSuaLoiGoc(t *testing.T) {
	base := ConflictCode("ERR_X", "lỗi x")
	src := map[string]any{"class_id": "a"}
	withA := base.WithFields(src)
	src["class_id"] = "b" // sửa map của người gọi sau đó không được rò vào lỗi đã tạo

	if base.Fields != nil {
		t.Fatalf("lỗi gốc bị sửa: %+v", base.Fields)
	}
	if withA == base || withA.Fields["class_id"] != "a" || withA.Code != "ERR_X" || withA.Status != base.Status {
		t.Fatalf("bản sao sai: %+v", withA)
	}
	withB := base.WithFields(map[string]any{"class_id": "c"})
	if withA.Fields["class_id"] != "a" || withB.Fields["class_id"] != "c" {
		t.Fatalf("hai bản sao dùng chung Fields: %v %v", withA.Fields, withB.Fields)
	}
	// Sentinel khai báo bằng kết quả WithFields vẫn so được bằng errors.Is.
	var sentinel error = withA
	if !errors.Is(sentinel, withA) {
		t.Fatal("errors.Is với sentinel từ WithFields phải đúng")
	}
}

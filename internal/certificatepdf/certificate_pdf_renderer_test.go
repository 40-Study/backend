package certificatepdf

import (
	"bytes"
	"os"
	"testing"
	"time"

	"golang.org/x/text/unicode/norm"
)

// PDF hợp lệ, nhúng font TrueType (DejaVu, có dấu tiếng Việt) thay vì rơi về font chuẩn không dấu, chỉ nhúng tập con.
// CERT_PDF_DUMP_DIR=<thư mục> để xuất file xem bằng mắt.
func TestRender_PDFNhungFontTiengViet(t *testing.T) {
	out, err := Render(Data{
		RecipientName:     norm.NFD.String("Nguyễn Thị Ánh Dương"), // dạng dấu tổ hợp vẫn phải in được
		CourseTitle:       "Lập trình Go cơ bản: Đặc tả, Ưu tiên & Tối ưu",
		CertificateNumber: "CERT-20261201-abcd1234",
		IssuedAt:          time.Date(2026, 11, 30, 18, 30, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if dir := os.Getenv("CERT_PDF_DUMP_DIR"); dir != "" {
		_ = os.WriteFile(dir+"/sample.pdf", out, 0o644)
	}
	if !bytes.HasPrefix(out, []byte("%PDF-")) || len(out) < 1000 {
		t.Fatalf("không phải PDF hợp lệ (%d byte)", len(out))
	}
	if !bytes.Contains(out, []byte("/FontFile2")) {
		t.Fatal("PDF phải nhúng font TrueType để có dấu tiếng Việt")
	}
	if len(out) > 200<<10 {
		t.Fatalf("PDF phải chỉ nhúng tập con glyph, quá lớn: %d byte", len(out))
	}
}

// 18:30 UTC ngày 30/11 là 01:30 ngày 01/12 ở Việt Nam.
func TestIssuedDate_TheoGioVietNam(t *testing.T) {
	if got := issuedDate(time.Date(2026, 11, 30, 18, 30, 0, 0, time.UTC)); got != "01/12/2026" {
		t.Fatalf("ngày cấp phải theo giờ Việt Nam, nhận %s", got)
	}
}

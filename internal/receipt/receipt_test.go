package receipt

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/ledongthuc/pdf"
	"github.com/shopspring/decimal"
)

func TestFormatMoney(t *testing.T) {
	cases := map[string]string{"0": "0 VND", "999": "999 VND", "1000": "1.000 VND", "1250000": "1.250.000 VND", "-15000": "-15.000 VND", "499999.6": "500.000 VND"}
	for in, want := range cases {
		if got := FormatMoney(decimal.RequireFromString(in), ""); got != want {
			t.Errorf("FormatMoney(%s) = %q, muốn %q", in, got, want)
		}
	}
}

func sampleData() Data {
	return Data{
		OrderNumber: "ORD-TEST-1", PaidAt: time.Date(2026, 11, 29, 3, 5, 0, 0, time.UTC),
		StudentName: "Nguyễn Thị Ánh", StudentEmail: "anh@example.com", PayerName: "Trần Văn Bố",
		PaymentMethod: "qr_transfer",
		Items:         []Line{{Title: "Lập trình Python cơ bản", Amount: decimal.NewFromInt(1250000)}},
		Subtotal:      decimal.NewFromInt(1250000), Discount: decimal.NewFromInt(250000), Total: decimal.NewFromInt(1000000),
		Currency: "VND",
	}
}

// TestRender_IsReadablePDF: file mở lại được bằng một trình đọc PDF độc lập và các trường chữ ASCII (mã đơn, số
// tiền, giờ Việt Nam) đúng. Trình đọc này chỉ giải được byte thấp của ký tự ngoài Latin-1 nên chữ có dấu kiểm ở test
// dưới, trên luồng chữ không nén.
func TestRender_IsReadablePDF(t *testing.T) {
	out, err := Render(sampleData())
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if !bytes.HasPrefix(out, []byte("%PDF-")) {
		t.Fatalf("không phải PDF: %q", out[:8])
	}
	r, err := pdf.NewReader(bytes.NewReader(out), int64(len(out)))
	if err != nil {
		t.Fatalf("đọc lại PDF: %v", err)
	}
	var text strings.Builder
	for i := 1; i <= r.NumPage(); i++ {
		s, err := r.Page(i).GetPlainText(nil)
		if err != nil {
			t.Fatalf("trích chữ trang %d: %v", i, err)
		}
		text.WriteString(s)
	}
	// 03:05 UTC = 10:05 giờ Việt Nam.
	for _, want := range []string{"ORD-TEST-1", "1.000.000 VND", "-250.000 VND", "1.250.000 VND", "10:05 29/11/2026"} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("biên lai thiếu %q; chữ trích được:\n%s", want, text.String())
		}
	}
}

// TestRender_WritesVietnameseCodepoints: font UTF-8 của fpdf ghi chữ dạng UTF-16BE (dấu ngoặc bị escape nên chuỗi tìm không chứa ngoặc); mọi câu tiếng Việt phải nằm
// nguyên trong luồng chữ (không bị thay bằng '?' hay bỏ dấu).
func TestRender_WritesVietnameseCodepoints(t *testing.T) {
	out, err := render(sampleData(), false)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	for _, want := range []string{"BIÊN LAI THANH TOÁN HỌC PHÍ", "Nguyễn Thị Ánh", "Trần Văn Bố", "Lập trình Python cơ bản",
		"Chuyển khoản qua mã QR", "Tổng đã thanh toán", "Người thanh toán", "phụ huynh"} {
		if !bytes.Contains(out, utf16BE(want)) {
			t.Errorf("luồng chữ không chứa %q", want)
		}
	}
}

// TestEmbeddedFontCoversVietnamese: font nhúng có glyph cho mọi chữ cái tiếng Việt (thiếu glyph thì PDF hiện ô
// trống dù codepoint đúng).
func TestEmbeddedFontCoversVietnamese(t *testing.T) {
	letters := "aàáảãạăằắẳẵặâầấẩẫậbcdđeèéẻẽẹêềếểễệghiìíỉĩịklmnoòóỏõọôồốổỗộơờớởỡợpqrstuùúủũụưừứửữựvxyỳýỷỹỵ"
	for name, font := range map[string][]byte{"regular": regularFont, "bold": boldFont} {
		cmap := bmpCmap(t, font)
		if cmap('一') { // chữ Hán: font Latin không có, nên parser trả true ở đây là parser hỏng
			t.Fatalf("font %s: bộ đọc cmap trả có glyph cho U+4E00, kết quả không đáng tin", name)
		}
		for _, r := range letters + strings.ToUpper(letters) {
			if !cmap(r) {
				t.Errorf("font %s thiếu glyph %q (U+%04X)", name, r, r)
			}
		}
	}
}

func utf16BE(s string) []byte {
	var b []byte
	for _, u := range utf16.Encode([]rune(s)) {
		b = append(b, byte(u>>8), byte(u))
	}
	return b
}

// bmpCmap đọc bảng cmap format 4 (Windows, Unicode BMP) của font TrueType; trả hàm "rune có glyph khác 0 không".
func bmpCmap(t *testing.T, font []byte) func(rune) bool {
	t.Helper()
	u16 := func(off int) int { return int(binary.BigEndian.Uint16(font[off:])) }
	u32 := func(off int) int { return int(binary.BigEndian.Uint32(font[off:])) }
	cmapOff := -1
	for i := 0; i < u16(4); i++ {
		rec := 12 + 16*i
		if string(font[rec:rec+4]) == "cmap" {
			cmapOff = u32(rec + 8)
		}
	}
	if cmapOff < 0 {
		t.Fatal("font không có bảng cmap")
	}
	sub := -1
	for i := 0; i < u16(cmapOff+2); i++ {
		rec := cmapOff + 4 + 8*i
		if u16(rec) == 3 && u16(rec+2) == 1 && u16(cmapOff+u32(rec+4)) == 4 {
			sub = cmapOff + u32(rec+4)
		}
	}
	if sub < 0 {
		t.Fatal("font không có cmap (3,1) format 4")
	}
	segX2 := u16(sub + 6)
	ends, starts, deltas, offs := sub+14, sub+16+segX2, sub+16+2*segX2, sub+16+3*segX2
	return func(r rune) bool {
		c := int(r)
		for i := 0; i < segX2; i += 2 {
			if c > u16(ends+i) || c < u16(starts+i) {
				continue
			}
			ro := u16(offs + i)
			if ro == 0 {
				return (c+u16(deltas+i))&0xFFFF != 0
			}
			g := u16(offs + i + ro + 2*(c-u16(starts+i)))
			return g != 0
		}
		return false
	}
}

// TestRender_UnknownPayerShowsDownloaderOnly: không biết ai trả thì in người tải biên lai, không có dòng "Người thanh toán".
func TestRender_UnknownPayerShowsDownloaderOnly(t *testing.T) {
	d := sampleData()
	d.PayerName, d.DownloadedBy = "", "Lê Thị Mẹ"
	out, err := render(d, false)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if !bytes.Contains(out, utf16BE("Người tải biên lai")) || !bytes.Contains(out, utf16BE("Lê Thị Mẹ")) {
		t.Fatal("thiếu dòng người tải biên lai")
	}
	if bytes.Contains(out, utf16BE("Người thanh toán")) {
		t.Fatal("không biết người trả mà vẫn in dòng Người thanh toán")
	}
}

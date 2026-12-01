// Package certificatepdf dựng file PDF chứng nhận hoàn thành khoá học.
//
// Font: Be Vietnam Pro dùng chung với biên lai (receipt.AddVietnameseFonts, SIL OFL 1.1), đủ dấu tiếng Việt. fpdf chỉ
// nhúng tập con glyph thật sự dùng nên mỗi PDF chỉ vài chục KB.
package certificatepdf

import (
	"bytes"
	"fmt"
	"strings"
	"time"

	"github.com/go-pdf/fpdf"
	"golang.org/x/text/unicode/norm"
	"study.com/v1/internal/receipt"
)

const fontFamily = receipt.VietnameseFontFamily

// vietnamZone: ngày cấp in theo giờ Việt Nam (+7 cố định; image alpine không có tzdata nên không LoadLocation).
var vietnamZone = time.FixedZone("ICT", 7*60*60)

// Data: nội dung in lên chứng nhận.
type Data struct {
	RecipientName     string
	CourseTitle       string
	CertificateNumber string
	IssuedAt          time.Time
}

// Render trả về nội dung PDF (A4 ngang). Chuỗi được chuẩn hoá NFC để dấu tiếng Việt dạng tổ hợp (NFD) vẫn in đúng.
func Render(d Data) ([]byte, error) {
	pdf := fpdf.New("L", "mm", "A4", "")
	pdf.SetTitle(nfc("Chứng nhận hoàn thành - "+d.CourseTitle), true)
	pdf.SetCreator("40Study", true)
	receipt.AddVietnameseFonts(pdf)
	pdf.SetAutoPageBreak(false, 0)
	pdf.AddPage()

	w, h := pdf.GetPageSize()
	// Khung viền đôi.
	pdf.SetDrawColor(31, 78, 121)
	pdf.SetLineWidth(1.6)
	pdf.Rect(10, 10, w-20, h-20, "D")
	pdf.SetLineWidth(0.4)
	pdf.Rect(15, 15, w-30, h-30, "D")

	center := func(y float64, style string, size float64, r, g, b int, text string) {
		pdf.SetFont(fontFamily, style, size)
		pdf.SetTextColor(r, g, b)
		pdf.SetXY(25, y)
		pdf.MultiCell(w-50, size*0.5, nfc(text), "", "C", false)
	}

	center(32, "B", 15, 31, 78, 121, "40Study")
	center(48, "B", 32, 31, 78, 121, "CHỨNG NHẬN HOÀN THÀNH")
	center(72, "", 14, 60, 60, 60, "Chứng nhận")
	center(84, "B", 28, 20, 20, 20, strings.TrimSpace(d.RecipientName))
	center(106, "", 14, 60, 60, 60, "đã hoàn thành khoá học")
	center(118, "B", 20, 20, 20, 20, strings.TrimSpace(d.CourseTitle))

	center(158, "", 12, 60, 60, 60, fmt.Sprintf("Ngày cấp: %s", issuedDate(d.IssuedAt)))
	center(167, "", 12, 60, 60, 60, fmt.Sprintf("Mã chứng chỉ: %s", d.CertificateNumber))

	var buf bytes.Buffer
	if err := pdf.Output(&buf); err != nil {
		return nil, fmt.Errorf("render certificate pdf: %w", err)
	}
	return buf.Bytes(), nil
}

func nfc(s string) string { return norm.NFC.String(s) }

// issuedDate: ngày cấp dd/mm/yyyy theo giờ Việt Nam.
func issuedDate(t time.Time) string { return t.In(vietnamZone).Format("02/01/2006") }

// Package receipt dựng biên lai PDF cho đơn đã thanh toán (Discord #8, phụ huynh tải biên lai đơn đã trả hộ con).
//
// Dùng github.com/go-pdf/fpdf (thuần Go, không cần binary ngoài — máy dev bị Smart App Control chặn exe) với font
// Be Vietnam Pro (SIL OFL 1.1, xem fonts/OFL.txt) nhúng bằng go:embed: font lõi PDF (Helvetica...) không có dấu
// tiếng Việt, nên phải nhúng một font TrueType đủ bảng Latin Extended Additional (ạ, ế, ữ...).
package receipt

import (
	"bytes"
	_ "embed"
	"fmt"
	"strings"
	"time"

	"github.com/go-pdf/fpdf"
	"github.com/shopspring/decimal"
)

//go:embed fonts/BeVietnamPro-Regular.ttf
var regularFont []byte

//go:embed fonts/BeVietnamPro-Bold.ttf
var boldFont []byte

const fontFamily = "bevietnampro"

// VietnameseFontFamily: tên họ font AddVietnameseFonts đăng ký (kiểu "" và "B"), dùng với pdf.SetFont.
const VietnameseFontFamily = fontFamily

// AddVietnameseFonts đăng ký Be Vietnam Pro thường + đậm vào pdf. Dùng chung cho mọi PDF có tiếng Việt (biên lai,
// chứng chỉ) để repo chỉ mang một bộ font.
func AddVietnameseFonts(pdf *fpdf.Fpdf) {
	pdf.AddUTF8FontFromBytes(fontFamily, "", regularFont)
	pdf.AddUTF8FontFromBytes(fontFamily, "B", boldFont)
}

// displayZone: giờ Việt Nam cố định (+7, không có giờ mùa hè). FixedZone thay cho LoadLocation vì image alpine của
// backend không có tzdata.
var displayZone = time.FixedZone("ICT", 7*60*60)

// Line — một khoá học trong biên lai.
type Line struct {
	Title  string
	Amount decimal.Decimal
}

// Data — nội dung biên lai. PayerName: phụ huynh đã được ghi nhận là người trả đơn (cấp mã chuyển khoản hoặc báo đã
// chuyển khoản); rỗng = không biết ai trả, biên lai KHÔNG khẳng định người trả mà chỉ in DownloadedBy (người tải).
type Data struct {
	OrderNumber   string
	PaidAt        time.Time
	StudentName   string
	StudentEmail  string
	PayerName     string
	DownloadedBy  string
	PaymentMethod string
	Items         []Line
	Subtotal      decimal.Decimal
	Discount      decimal.Decimal
	Total         decimal.Decimal
	Currency      string
}

// Render trả về bytes của file PDF.
func Render(d Data) ([]byte, error) { return render(d, true) }

// render: compress=false chỉ dùng trong test để đọc được luồng chữ.
func render(d Data, compress bool) ([]byte, error) {
	pdf := fpdf.New("P", "mm", "A4", "")
	pdf.SetCompression(compress)
	pdf.SetTitle("Biên lai "+d.OrderNumber, true)
	pdf.SetCreator("40Study", true)
	AddVietnameseFonts(pdf)
	pdf.SetMargins(18, 18, 18)
	pdf.AddPage()

	pdf.SetFont(fontFamily, "B", 20)
	pdf.CellFormat(0, 10, "40Study", "", 1, "L", false, 0, "")
	pdf.SetFont(fontFamily, "B", 15)
	pdf.CellFormat(0, 9, "BIÊN LAI THANH TOÁN HỌC PHÍ", "", 1, "L", false, 0, "")
	pdf.Ln(3)

	pdf.SetFont(fontFamily, "", 11)
	info := [][2]string{
		{"Mã đơn hàng", d.OrderNumber},
		{"Thời gian thanh toán", d.PaidAt.In(displayZone).Format("15:04 02/01/2006")},
		{"Học viên", joinNonEmpty(d.StudentName, d.StudentEmail)},
	}
	if d.PayerName != "" {
		info = append(info, [2]string{"Người thanh toán", d.PayerName + " (phụ huynh)"})
	} else if d.DownloadedBy != "" {
		info = append(info, [2]string{"Người tải biên lai", d.DownloadedBy})
	}
	if d.PaymentMethod != "" {
		info = append(info, [2]string{"Phương thức", paymentMethodLabel(d.PaymentMethod)})
	}
	for _, row := range info {
		pdf.CellFormat(50, 7, row[0], "", 0, "L", false, 0, "")
		pdf.CellFormat(0, 7, row[1], "", 1, "L", false, 0, "")
	}
	pdf.Ln(4)

	pdf.SetFont(fontFamily, "B", 11)
	pdf.SetFillColor(238, 242, 247)
	pdf.CellFormat(124, 8, "Khoá học", "1", 0, "L", true, 0, "")
	pdf.CellFormat(0, 8, "Thành tiền", "1", 1, "R", true, 0, "")
	pdf.SetFont(fontFamily, "", 11)
	for _, it := range d.Items {
		pdf.CellFormat(124, 8, it.Title, "1", 0, "L", false, 0, "")
		pdf.CellFormat(0, 8, FormatMoney(it.Amount, d.Currency), "1", 1, "R", false, 0, "")
	}
	pdf.Ln(2)

	totals := [][2]string{{"Tạm tính", FormatMoney(d.Subtotal, d.Currency)}}
	if d.Discount.IsPositive() {
		totals = append(totals, [2]string{"Giảm giá", "-" + FormatMoney(d.Discount, d.Currency)})
	}
	for _, row := range totals {
		pdf.CellFormat(124, 7, row[0], "", 0, "R", false, 0, "")
		pdf.CellFormat(0, 7, row[1], "", 1, "R", false, 0, "")
	}
	pdf.SetFont(fontFamily, "B", 12)
	pdf.CellFormat(124, 8, "Tổng đã thanh toán", "", 0, "R", false, 0, "")
	pdf.CellFormat(0, 8, FormatMoney(d.Total, d.Currency), "", 1, "R", false, 0, "")

	pdf.Ln(8)
	pdf.SetFont(fontFamily, "", 9)
	pdf.MultiCell(0, 5, "Biên lai điện tử do hệ thống 40Study tạo cho đơn hàng đã được đối soát thanh toán. "+
		"Biên lai này không thay thế hoá đơn giá trị gia tăng.", "", "L", false)

	if err := pdf.Error(); err != nil {
		return nil, fmt.Errorf("render receipt: %w", err)
	}
	var buf bytes.Buffer
	if err := pdf.Output(&buf); err != nil {
		return nil, fmt.Errorf("write receipt: %w", err)
	}
	return buf.Bytes(), nil
}

// FormatMoney: số nguyên có dấu chấm ngăn nghìn kiểu Việt Nam ("1.250.000 VND"). Học phí VND không có phần lẻ nên
// làm tròn về đồng.
func FormatMoney(amount decimal.Decimal, currency string) string {
	if currency == "" {
		currency = "VND"
	}
	digits := amount.Abs().Round(0).String()
	var b strings.Builder
	for i, ch := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(ch)
	}
	sign := ""
	if amount.IsNegative() {
		sign = "-"
	}
	return sign + b.String() + " " + currency
}

func paymentMethodLabel(method string) string {
	switch method {
	case "qr_transfer":
		return "Chuyển khoản qua mã QR"
	case "bank_transfer":
		return "Chuyển khoản ngân hàng"
	}
	return method
}

func joinNonEmpty(parts ...string) string {
	kept := make([]string, 0, len(parts))
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, " - ")
}

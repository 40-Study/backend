package seeds

import (
	"fmt"
	"math/rand"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// demo_scale_names.go — tên người Việt, số điện thoại, ngân hàng cho bộ seed quy mô lớn.

type scalePerson struct {
	Full, Given, Family string
	Female              bool
}

// Họ phổ biến, trọng số xấp xỉ tỉ lệ thực tế.
var scaleFamilies = []string{"Nguyễn", "Trần", "Lê", "Phạm", "Huỳnh", "Hoàng", "Phan", "Vũ", "Võ", "Đặng", "Bùi", "Đỗ", "Hồ", "Ngô", "Dương", "Lý", "Đinh", "Trịnh", "Lương", "Mai"}
var scaleFamilyWeights = []float64{34, 11, 9.5, 7, 5, 5, 4.5, 4, 3.5, 2.5, 2.5, 2, 1.5, 1.5, 1.2, 1, 1, 1, 0.8, 0.7}

var scaleMaleMiddle = []string{"Văn", "Hữu", "Minh", "Đức", "Quang", "Thành", "Gia", "Tuấn", "Anh", "Công", "Đình", "Xuân", "Bảo", "Hoàng"}
var scaleFemaleMiddle = []string{"Thị", "Ngọc", "Thu", "Thanh", "Hồng", "Khánh", "Phương", "Bảo", "Mai", "Diệu", "Kim", "Tú", "Hà", "Quỳnh"}

var scaleMaleGiven = []string{"Anh", "Bảo", "Cường", "Dũng", "Đạt", "Hải", "Hiếu", "Hoàng", "Huy", "Khánh", "Khoa", "Long", "Minh", "Nam", "Nghĩa", "Phong", "Phúc", "Quân", "Sơn", "Thắng", "Thành", "Tiến", "Trung", "Tuấn", "Việt", "Vinh", "Đức", "Kiên", "Lâm", "Tài", "Hưng", "Duy", "Bách", "Toàn", "Khôi"}
var scaleFemaleGiven = []string{"Anh", "Châu", "Chi", "Dung", "Giang", "Hà", "Hạnh", "Hoa", "Hương", "Lan", "Linh", "Loan", "Mai", "My", "Ngân", "Nhung", "Như", "Oanh", "Phương", "Quỳnh", "Thảo", "Thu", "Thuỷ", "Trang", "Trinh", "Uyên", "Vy", "Yến", "Hằng", "Ly", "Ngọc", "Nhi", "Trâm", "Diệp", "An"}

// scaleNewPerson sinh một họ tên đầy đủ (họ + đệm + tên).
func scaleNewPerson(r *rand.Rand) scalePerson {
	female := r.Intn(100) < 52
	family := scaleFamilies[scaleWeighted(r, scaleFamilyWeights)]
	mid, given := scalePick(r, scaleMaleMiddle), scalePick(r, scaleMaleGiven)
	if female {
		mid, given = scalePick(r, scaleFemaleMiddle), scalePick(r, scaleFemaleGiven)
	}
	return scalePerson{Full: family + " " + mid + " " + given, Given: given, Family: family, Female: female}
}

// scaleASCII bỏ dấu tiếng Việt, đổi chữ thường: "Nguyễn Đức Anh" -> "nguyen duc anh".
func scaleASCII(s string) string {
	s = strings.NewReplacer("Đ", "D", "đ", "d").Replace(s)
	var b strings.Builder
	for _, c := range norm.NFD.String(s) {
		if !unicode.Is(unicode.Mn, c) {
			b.WriteRune(unicode.ToLower(c))
		}
	}
	return b.String()
}

// scaleEmailLocal: phần trước @ gồm tên + họ không dấu và số thứ tự để không trùng: "anh.nguyen042".
func scaleEmailLocal(prefix string, p scalePerson, n int) string {
	return fmt.Sprintf("%s%s.%s%03d", prefix, scaleASCII(p.Given), scaleASCII(p.Family), n)
}

// scalePhone: số di động Việt Nam 10 số (đầu số 03x/05x/07x/08x/09x).
func scalePhone(r *rand.Rand) string {
	heads := []string{"032", "033", "034", "035", "036", "037", "038", "039", "070", "076", "077", "078", "079", "081", "082", "083", "085", "088", "090", "091", "093", "094", "096", "097", "098"}
	return fmt.Sprintf("%s%07d", scalePick(r, heads), r.Intn(10000000))
}

type scaleBank struct{ Name, Prefix string }

var scaleBanks = []scaleBank{
	{"Vietcombank", "0071"}, {"Techcombank", "1903"}, {"MB Bank", "0988"}, {"BIDV", "2111"}, {"VPBank", "1500"},
	{"ACB", "2400"}, {"Sacombank", "0600"}, {"TPBank", "0300"}, {"VietinBank", "1070"}, {"Agribank", "1600"},
}

// scaleBankAccount: ngân hàng, số tài khoản và tên chủ tài khoản (IN HOA không dấu, đúng cách ngân hàng ghi).
func scaleBankAccount(r *rand.Rand, p scalePerson) (bank, number, holder string) {
	b := scalePick(r, scaleBanks)
	return b.Name, fmt.Sprintf("%s%08d", b.Prefix, r.Intn(100000000)), strings.ToUpper(scaleASCII(p.Full))
}

// scaleSchools: trường/đơn vị để mô tả học viên.
var scaleSchools = []string{"ĐH Bách Khoa Hà Nội", "ĐH Công nghệ - ĐHQGHN", "ĐH Khoa học Tự nhiên TP.HCM", "ĐH Bách Khoa TP.HCM", "ĐH FPT", "ĐH Kinh tế Quốc dân", "ĐH Bách Khoa Đà Nẵng", "Học viện Công nghệ Bưu chính Viễn thông", "ĐH Sư phạm Kỹ thuật TP.HCM", "ĐH Cần Thơ", "ĐH Công nghiệp Hà Nội", "ĐH Khoa học Huế"}

package utils

import "testing"

// QA vòng 2 (G5): pattern "chứa chuỗi" phải escape `\`, `%`, `_` để Postgres ILIKE khớp literal.
// Hành vi ILIKE thật được pin ở repository/admin_keyword_escape_pg_test.go.
func TestContainsLikePattern_EscapeKyTuDacBiet(t *testing.T) {
	cases := map[string]string{
		"abc":   "%abc%",
		"%":     `%\%%`,
		"a_b":   `%a\_b%`,
		`c\d`:   `%c\\d%`,
		`\%_`:   `%\\\%\_%`,
		"Toán ": "%Toán %",
	}
	for in, want := range cases {
		if got := ContainsLikePattern(in); got != want {
			t.Fatalf("ContainsLikePattern(%q) = %q, muốn %q", in, got, want)
		}
	}
}

// page_size lớn hơn giới hạn phải bị KẸP về giới hạn, không rơi về mặc định: client xin 100 mà nhận 20 sẽ tưởng
// đã lấy đủ. Thiếu hoặc < 1 mới dùng mặc định.
func TestClampPageSize_KepVeToiDaKhongVeMacDinh(t *testing.T) {
	cases := []struct{ in, def, max, want int }{
		{0, 20, 50, 20},
		{-5, 20, 50, 20},
		{1, 20, 50, 1},
		{50, 20, 50, 50},
		{51, 20, 50, 50},
		{100, 20, 50, 50},
		{1000, 10, 50, 50},
		{30, 10, 50, 30},
	}
	for _, c := range cases {
		if got := ClampPageSize(c.in, c.def, c.max); got != c.want {
			t.Errorf("ClampPageSize(%d, %d, %d) = %d, muốn %d", c.in, c.def, c.max, got, c.want)
		}
	}
}

// NormalizePagination phải trả đúng cặp (page, pageSize) mà ApplyPagination dùng, để service báo metadata khớp.
func TestNormalizePagination_KhopApplyPagination(t *testing.T) {
	cases := []struct{ page, size, wantPage, wantSize int }{
		{0, 0, 1, 20},
		{2, 50, 2, 50},
		{3, 500, 3, 100},
		{MaxPage + 5, -1, MaxPage, 20},
	}
	for _, c := range cases {
		if p, s := NormalizePagination(c.page, c.size); p != c.wantPage || s != c.wantSize {
			t.Errorf("NormalizePagination(%d, %d) = (%d, %d), muốn (%d, %d)", c.page, c.size, p, s, c.wantPage, c.wantSize)
		}
	}
}

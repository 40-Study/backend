package utils

import (
	"strings"

	"gorm.io/gorm"
)

// MaxPage: trang lớn nhất được nhận. Chặn page khổng lồ (vd 9e18) để (page-1)*pageSize không tràn int thành offset âm
// (Postgres báo lỗi -> 500) và không bắt DB bỏ qua hàng tỉ dòng.
const MaxPage = 100000

// ClampPage đưa page về 1..MaxPage.
func ClampPage(page int) int {
	if page < 1 {
		return 1
	}
	if page > MaxPage {
		return MaxPage
	}
	return page
}

// ClampPageSize chuẩn hoá page_size/limit của mọi API phân trang: thiếu hoặc < 1 thì dùng defaultSize, lớn hơn
// maxSize thì KẸP về maxSize. Không được đưa giá trị quá lớn về mặc định: client xin 100 mà nhận 20 (hoặc 10) dòng
// sẽ tưởng đã lấy đủ và bỏ sót dữ liệu (vd số đơn "chờ duyệt" sai).
func ClampPageSize(pageSize, defaultSize, maxSize int) int {
	if pageSize < 1 {
		return defaultSize
	}
	if pageSize > maxSize {
		return maxSize
	}
	return pageSize
}

// Mặc định/tối đa của ApplyPagination.
const (
	DefaultPageSize = 20
	MaxPageSize     = 100
)

// NormalizePagination trả đúng (page, pageSize) mà ApplyPagination sẽ dùng. Service phân trang qua ApplyPagination
// phải gọi hàm này TRƯỚC rồi dùng kết quả cho cả truy vấn lẫn page/page_size trong phản hồi, để metadata khớp số
// dòng thật (không báo page_size 200 khi chỉ trả 100 dòng).
func NormalizePagination(page, pageSize int) (int, int) {
	return ClampPage(page), ClampPageSize(pageSize, DefaultPageSize, MaxPageSize)
}

// ApplyPagination applies OFFSET and LIMIT to a query.
func ApplyPagination(query *gorm.DB, page, pageSize int) *gorm.DB {
	page, pageSize = NormalizePagination(page, pageSize)
	offset := (page - 1) * pageSize
	return query.Offset(offset).Limit(pageSize)
}

// likeKeywordEscaper escape các ký tự wildcard của LIKE/ILIKE (`%`, `_`) và ký tự escape mặc
// định (`\`) để keyword người dùng nhập được khớp LITERAL — nếu không, keyword "%" khớp mọi dòng,
// "a_b" khớp cả "axb" (review-260928-users-pr72-pr28.md finding #3, chuyển từ user_repository.go
// sang đây ở QA vòng 2 G5 để mọi ô tìm kiếm dùng chung). `\` PHẢI đứng đầu vì chính nó là ký tự
// escape; NewReplacer chạy 1 lượt duy nhất qua chuỗi gốc nên không escape lặp ký tự vừa chèn.
var likeKeywordEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// EscapeLikeKeyword trả keyword đã escape cho LIKE/ILIKE (dùng với ESCAPE mặc định `\` của Postgres).
func EscapeLikeKeyword(keyword string) string {
	return likeKeywordEscaper.Replace(keyword)
}

// ContainsLikePattern trả pattern "%<keyword đã escape>%" cho điều kiện "cột ILIKE ?" kiểu
// "chứa chuỗi". Mọi truy vấn tìm theo keyword người dùng phải đi qua hàm này, không tự nối "%".
func ContainsLikePattern(keyword string) string {
	return "%" + EscapeLikeKeyword(keyword) + "%"
}

// ApplyKeywordSearch tìm "chứa chuỗi" trên các cột đã cho (keyword khớp literal), KHÔNG phân biệt hoa/thường và dấu
// tiếng Việt: người Việt thường gõ không dấu, "nguyen" phải ra "Nguyễn" (QA3-08). Là tên ngắn của
// ApplyAccentInsensitiveKeywordSearch để mọi ô tìm kiếm admin dùng chung một cách khớp; xem vietnamese_fold.go.
func ApplyKeywordSearch(query *gorm.DB, keyword string, columns ...string) *gorm.DB {
	return ApplyAccentInsensitiveKeywordSearch(query, keyword, columns...)
}

// ApplySoftDeleteStatus filters by soft-delete status for models using gorm.DeletedAt.
func ApplySoftDeleteStatus(query *gorm.DB, status string) *gorm.DB {
	switch status {
	case "deleted":
		return query.Unscoped().Where("deleted_at IS NOT NULL")
	case "all":
		return query.Unscoped()
	default: // "active" or empty — GORM already excludes soft-deleted
		return query
	}
}

// ApplyActiveStatus filters by is_active column for models using boolean active flag.
// tablePrefix is optional, e.g. "users" to produce "users.is_active".
func ApplyActiveStatus(query *gorm.DB, status string, tablePrefix string) *gorm.DB {
	col := "is_active"
	if tablePrefix != "" {
		col = tablePrefix + ".is_active"
	}

	switch status {
	case "inactive":
		return query.Where(col+" = ?", false)
	case "all":
		return query
	default: // "active" or empty
		return query.Where(col+" = ?", true)
	}
}

// SplitAndTrim splits a string by delimiter and trims whitespace from each part.
func SplitAndTrim(s string, sep string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, sep)
	result := make([]string, 0, len(parts))
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}

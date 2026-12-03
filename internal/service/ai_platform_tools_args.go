package service

import (
	"encoding/json"
	"html"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"study.com/v1/internal/utils"
)

// aiToolArgs: tham số do model sinh ra. Chỉ là ĐẦU VÀO (id, bộ lọc); quyền luôn do service kiểm lại theo actor.
type aiToolArgs map[string]interface{}

func parseAIToolArgs(raw json.RawMessage) (aiToolArgs, error) {
	args := aiToolArgs{}
	if len(raw) == 0 || string(raw) == "null" {
		return args, nil
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, aiToolErr(AIToolInvalidArgs, "Tham số không hợp lệ.")
	}
	return args, nil
}

func (a aiToolArgs) str(key string) string {
	switch v := a[key].(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return ""
}

// intIn đọc số nguyên, thiếu/sai kiểu thì lấy def; ngoài [min,max] thì kẹp về biên (model hay gửi số tròn như 30, 60).
func (a aiToolArgs) intIn(key string, def, min, max int) int {
	v := def
	switch raw := a[key].(type) {
	case float64:
		if !math.IsNaN(raw) && !math.IsInf(raw, 0) {
			v = int(raw)
		}
	case string:
		if i, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil {
			v = i
		}
	}
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}

func (a aiToolArgs) float(key string) *float64 {
	switch raw := a[key].(type) {
	case float64:
		if !math.IsNaN(raw) && !math.IsInf(raw, 0) && raw >= 0 {
			return &raw
		}
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(raw), 64); err == nil && f >= 0 && !math.IsInf(f, 0) {
			return &f
		}
	}
	return nil
}

func (a aiToolArgs) boolean(key string) *bool {
	switch raw := a[key].(type) {
	case bool:
		return &raw
	case string:
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "true":
			v := true
			return &v
		case "false":
			v := false
			return &v
		}
	}
	return nil
}

// id đọc một uuid bắt buộc; thiếu hoặc sai -> invalid_args với tên gọi tiếng Việt của tham số.
func (a aiToolArgs) id(key, label string) (uuid.UUID, error) {
	id, err := uuid.Parse(a.str(key))
	if err != nil || id == uuid.Nil {
		return uuid.Nil, aiToolErr(AIToolInvalidArgs, "Thiếu hoặc sai mã "+label+".")
	}
	return id, nil
}

// ---------------------------------------------------------------------------------------------
// Rút gọn dữ liệu trước khi đưa vào ngữ cảnh model
// ---------------------------------------------------------------------------------------------

// aiToolSensitiveKey: khoá JSON không bao giờ rời backend qua tool (liên hệ, ngân hàng, địa chỉ, URL/đường dẫn tệp,
// mã nguồn mẫu, bí mật). So theo chuỗi con của tên khoá đã hạ chữ thường.
var aiToolSensitiveKeyParts = []string{"email", "phone", "bank", "address", "password", "secret", "token", "avatar", "thumbnail", "_url",
	"starter_code", "date_of_birth", "expected_output", "source_code"}

func aiToolSensitiveKey(key string) bool {
	k := strings.ToLower(key)
	if k == "url" || k == "code" {
		return true
	}
	for _, part := range aiToolSensitiveKeyParts {
		if strings.Contains(k, part) {
			return true
		}
	}
	return false
}

const aiToolTextMaxRunes = 600

// aiCompact chuyển một DTO thành cây map/slice gọn: bỏ khoá nhạy cảm, bỏ null/chuỗi rỗng, cắt chuỗi dài. drop là các
// khoá bỏ thêm riêng cho lời gọi (vd id nội bộ không dùng tiếp được).
func aiCompact(v interface{}, drop ...string) interface{} {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var tree interface{}
	if json.Unmarshal(raw, &tree) != nil {
		return nil
	}
	dropSet := make(map[string]bool, len(drop))
	for _, k := range drop {
		dropSet[k] = true
	}
	return aiCompactNode(tree, dropSet)
}

func aiCompactNode(node interface{}, drop map[string]bool) interface{} {
	switch v := node.(type) {
	case map[string]interface{}:
		out := make(map[string]interface{}, len(v))
		for k, child := range v {
			if drop[k] || aiToolSensitiveKey(k) {
				continue
			}
			c := aiCompactNode(child, drop)
			if c == nil {
				continue
			}
			if s, ok := c.(string); ok && s == "" {
				continue
			}
			out[k] = c
		}
		return out
	case []interface{}:
		out := make([]interface{}, 0, len(v))
		for _, child := range v {
			if c := aiCompactNode(child, drop); c != nil {
				out = append(out, c)
			}
		}
		return out
	case string:
		return aiClip(strings.TrimSpace(v), aiToolTextMaxRunes)
	}
	return node
}

// aiCompactMap như aiCompact nhưng luôn trả map (DTO là object).
func aiCompactMap(v interface{}, drop ...string) map[string]interface{} {
	m, _ := aiCompact(v, drop...).(map[string]interface{})
	if m == nil {
		m = map[string]interface{}{}
	}
	return m
}

// aiRename đổi tên khoá id chung chung thành tên mà tool kế tiếp nhận (vd "id" -> "course_id").
func aiRename(m map[string]interface{}, from, to string) map[string]interface{} {
	if v, ok := m[from]; ok {
		delete(m, from)
		m[to] = v
	}
	return m
}

func aiClip(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	return strings.TrimSpace(string([]rune(s)[:max])) + "…"
}

var (
	aiHTMLBreakRE = regexp.MustCompile(`(?i)</(p|h[1-6]|li|div|tr|blockquote|pre)>|<br\s*/?>`)
	aiHTMLTagRE   = regexp.MustCompile(`(?s)<[^>]*>`)
	aiSpaceRE     = regexp.MustCompile(`[ \t\x{00a0}]+`)
	aiBlankRE     = regexp.MustCompile(`\n\s*\n+`)
)

// aiPlainText bỏ thẻ HTML của bài viết (Tiptap) thành văn bản thuần, giữ ngắt đoạn.
func aiPlainText(body string) string {
	body = aiHTMLBreakRE.ReplaceAllString(body, "\n")
	body = html.UnescapeString(aiHTMLTagRE.ReplaceAllString(body, " "))
	body = aiSpaceRE.ReplaceAllString(body, " ")
	return strings.TrimSpace(aiBlankRE.ReplaceAllString(body, "\n\n"))
}

// aiFoldTokens tách chuỗi thành các từ không dấu, chữ thường, dài từ 2 ký tự (bỏ dấu câu).
func aiFoldTokens(s string) []string {
	fields := strings.FieldsFunc(utils.FoldVietnamese(s), func(r rune) bool {
		return !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '+' && r != '#'
	})
	out := fields[:0]
	for _, f := range fields {
		if utf8.RuneCountInString(f) >= 2 {
			out = append(out, f)
		}
	}
	return out
}

func aiStrPtr(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

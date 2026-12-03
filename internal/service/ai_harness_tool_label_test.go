package service

import (
	"strings"
	"testing"
)

// Mọi tool nền tảng (và propose_action) có nhãn tiếng Việt riêng: bước "đang dùng công cụ" hiện cho người dùng không
// bao giờ chứa tên tool thô.
func TestHarnessToolLabel_PlatformToolsHaveVietnameseLabels(t *testing.T) {
	tools := []string{"propose_action"}
	for name := range aiPlatformTools {
		tools = append(tools, name)
	}
	if len(aiPlatformTools) != 17 {
		t.Fatalf("hợp đồng có 17 tool nền tảng, bảng đang có %d", len(aiPlatformTools))
	}
	seen := map[string]string{}
	for _, tool := range tools {
		label := harnessToolLabel(tool)
		if label == "" || strings.Contains(label, tool) || strings.Contains(label, "_") || strings.HasPrefix(label, "Dùng công cụ") {
			t.Errorf("tool %s chưa có nhãn tiếng Việt riêng: %q", tool, label)
		}
		if other, dup := seen[label]; dup {
			t.Errorf("tool %s và %s dùng chung nhãn %q", tool, other, label)
		}
		seen[label] = tool
	}
	if got := harnessToolLabel("some_new_tool"); got != "Dùng công cụ some_new_tool" {
		t.Errorf("tool chưa biết vẫn dùng nhãn mặc định, nhận %q", got)
	}
}

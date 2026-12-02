package service

import (
	"testing"
)

func TestParsePortfolioChatResponse_ClarifyAndUpdate(t *testing.T) {
	ev := &PortfolioEvidence{
		User: PortfolioUserEvidence{FullName: "Lê Văn C", Email: "student1@demo.com"},
	}

	clarifyRaw := "```json\n" + `{
		"action": "clarify",
		"message": "Bạn muốn thêm mục nào vào Portfolio?",
		"clarification": {
			"question": "Bạn muốn thêm mục nào vào Portfolio? Ví dụ:",
			"options": [
				"Dự án tiêu biểu từ bài tập lập trình",
				"Chứng chỉ và thành tích đạt được",
				"Kỹ năng chuyên môn theo ngôn ngữ đã dùng",
				"Mục tiêu nghề nghiệp thực tập sinh"
			],
			"placeholder": "Nhập câu trả lời..."
		}
	}` + "\n```"
	res, err := parsePortfolioChatResponse(clarifyRaw, ev)
	if err != nil {
		t.Fatalf("clarify parse failed: %v", err)
	}
	if res.Action != "clarify" || res.Clarification == nil || len(res.Clarification.Options) != 4 {
		t.Fatalf("unexpected clarify output: %+v", res)
	}

	updateRaw := `{
		"action": "update",
		"message": "Mình đã tạo bản CV nháp dựa trên dữ liệu học 40Study của bạn.",
		"portfolio": {
			"template": "modern",
			"language": "vi",
			"headline": "Thực tập sinh Lập trình Fullstack",
			"target_role": "Frontend / Backend Intern",
			"summary": "Học viên tích cực hoàn thành nhiều khóa học và bài tập lập trình thực hành trên 40Study.",
			"contact": {"full_name": "", "email": "", "links": []},
			"skills": [{"category": "Ngôn ngữ", "items": ["TypeScript", "Python"], "evidence": "8 bài tập đã hoàn thành"}],
			"projects": [{"title": "Bài tập thuật toán ngăn xếp", "tech_stack": ["Python"], "highlights": ["Đạt 100% test case"], "source": "Xác thực 40Study"}],
			"courses": [{"title": "JavaScript Hiện Đại ES6", "progress": 55.56}],
			"certificates": [{"title": "JavaScript Hiện Đại ES6", "code": "CERT-001", "issued_at": "01/11/2026"}],
			"achievements": [{"title": "Chuỗi học 7 ngày"}],
			"custom_sections": []
		}
	}`
	updated, err := parsePortfolioChatResponse(updateRaw, ev)
	if err != nil {
		t.Fatalf("update parse failed: %v", err)
	}
	if updated.Action != "update" || updated.Portfolio == nil {
		t.Fatalf("unexpected update output: %+v", updated)
	}
	if updated.Portfolio.Contact.FullName != "Lê Văn C" || updated.Portfolio.Contact.Email != "student1@demo.com" {
		t.Fatalf("contact fallback from evidence failed: %+v", updated.Portfolio.Contact)
	}
	if _, err := parsePortfolioChatResponse(`{"action":"clarify","message":"Hi","clarification":{"question":"?","options":["Only one"]}}`, ev); err == nil {
		t.Fatal("should reject clarification with fewer than 2 options")
	}
}

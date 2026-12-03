package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"study.com/v1/internal/config"
	"study.com/v1/internal/model"
)

// Discord bug-report: trợ lý AI portfolio trả action=update là backend lưu đè portfolio ngay, khi người dùng chưa đồng ý.
// Nay mặc định chỉ trả gợi ý; chỉ lưu khi client gửi auto_save=true.
func TestPortfolioChat_KhongTuLuuTruKhiAutoSave(t *testing.T) {
	f := newContestFixture(t)
	ctx := context.Background()
	student := f.user("student")

	content := `{"action":"update","message":"Đã tạo bản nháp.","portfolio":{"template":"modern","language":"vi",` +
		`"headline":"Thực tập sinh Backend","target_role":"Backend Intern","summary":"Học viên 40Study.",` +
		`"contact":{"full_name":"","email":"","links":[]},"skills":[],"projects":[],"courses":[],"certificates":[],` +
		`"achievements":[],"custom_sections":[]}}`
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{
			{"message": map[string]string{"role": "assistant", "content": content}, "finish_reason": "stop"}}})
	}))
	t.Cleanup(llm.Close)
	svc := NewPortfolioService(f.db, &config.Config{ViettelAIAPIKey: "test", ViettelAIModel: "test", ViettelAIBaseURL: llm.URL})

	saved := func() int64 {
		var n int64
		if err := f.db.Model(&model.StudentPortfolio{}).Where("user_id = ?", student).Count(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}

	res, err := svc.Chat(ctx, student, PortfolioChatRequest{Message: "Viết lại phần giới thiệu"})
	if err != nil || res.Action != "update" || res.Portfolio == nil {
		t.Fatalf("chat: err=%v res=%+v", err, res)
	}
	if n := saved(); n != 0 {
		t.Fatalf("không gửi auto_save: portfolio không được lưu, có %d bản", n)
	}

	if _, err := svc.Chat(ctx, student, PortfolioChatRequest{Message: "Viết lại phần giới thiệu", AutoSave: true}); err != nil {
		t.Fatal(err)
	}
	if n := saved(); n != 1 {
		t.Fatalf("auto_save=true: phải lưu 1 bản, có %d", n)
	}
}

package handler

// POST /quizzes/:id/start hết lượt làm: handler phải trả đúng status/code của service.ErrQuizMaxAttempts (400
// ERR_QUIZ_MAX_ATTEMPTS) và giữ khoá error cũ, không nuốt mã vào nhánh 400 {message, error} chung.

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/service"
)

func TestStartQuiz_HetLuotLam_Tra400KemMa(t *testing.T) {
	h := NewQuizHandler(&stubLockedQuizService{err: service.ErrQuizMaxAttempts}, nil)
	app := mountWithCaller("POST", "/quizzes/:id/start", uuid.New(), h.StartQuiz)
	resp, err := app.Test(httptest.NewRequest("POST", "/quizzes/"+uuid.NewString()+"/start", nil))
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	if resp.StatusCode != 400 {
		t.Fatalf("status = %d, muốn 400", resp.StatusCode)
	}
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("đọc body: %v", err)
	}
	if body["code"] != "ERR_QUIZ_MAX_ATTEMPTS" || body["error"] != "max attempts reached" || body["message"] == "" {
		t.Errorf("body sai: %+v", body)
	}
}

package handler_test

// Cổng nội bộ harness -> backend ở tầng HTTP với Postgres thật: chữ ký HMAC, actor token, mã trạng thái theo hợp đồng.

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/aiharness"
	"study.com/v1/internal/database"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
	"study.com/v1/internal/testutil/pgtest"
)

const aiToolTestSecret = "harness-shared-secret-for-test"

type aiToolHTTP struct {
	t   *testing.T
	app *fiber.App
}

// post gửi body với chữ ký tính từ (secret, signedBody, ts); trả mã HTTP và thân JSON.
func (h aiToolHTTP) post(tool string, body, signedBody []byte, secret string, ts time.Time, withHeaders bool) (int, map[string]interface{}) {
	h.t.Helper()
	req := httptest.NewRequest("POST", "/api/internal/ai-tools/"+tool, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if withHeaders {
		stamp, sig := aiharness.Sign(secret, signedBody, ts)
		req.Header.Set("X-Harness-Timestamp", stamp)
		req.Header.Set("X-Harness-Signature", sig)
	}
	res, err := h.app.Test(req, 20000)
	if err != nil {
		h.t.Fatal(err)
	}
	raw, _ := io.ReadAll(res.Body)
	var out map[string]interface{}
	_ = json.Unmarshal(raw, &out)
	return res.StatusCode, out
}

func (h aiToolHTTP) signed(tool, actorToken string, args map[string]interface{}) (int, map[string]interface{}) {
	return h.signedAs(tool, tool, actorToken, args)
}

// signedAs: request ký hợp lệ có body.tool = bodyTool, gửi tới đường dẫn của pathTool.
func (h aiToolHTTP) signedAs(pathTool, bodyTool, actorToken string, args map[string]interface{}) (int, map[string]interface{}) {
	payload := map[string]interface{}{"actor": actorToken, "args": args}
	if bodyTool != "" {
		payload["tool"] = bodyTool
	}
	body, _ := json.Marshal(payload)
	return h.post(pathTool, body, body, aiToolTestSecret, time.Now(), true)
}

func TestAIPlatformTools_HTTP_SignatureAndActorToken_Postgres(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	mk := func(name string) model.User {
		s := uuid.NewString()
		u := model.User{Email: "ai-tool-" + name + "-" + s + "@40study.test", PasswordHash: "x", UserName: "ai-tool-" + name + "-" + s[:8]}
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		return u
	}
	parent, child, stranger := mk("parent"), mk("child"), mk("stranger")
	if err := db.Create(&model.ParentStudentRelation{ParentUserID: parent.ID, StudentUserID: child.ID, Status: model.ParentStudentStatusActive}).Error; err != nil {
		t.Fatal(err)
	}
	parents := repository.NewParentStudentRepository(db)
	tools := service.NewAIPlatformToolService(service.AIPlatformToolDeps{DB: db, ParentStudents: parents,
		ParentDashboard: service.NewParentDashboardService(parents, repository.NewUserRepository(db), repository.NewEnrollmentRepository(db),
			repository.NewGradeRepository(db), repository.NewScheduleRepository(db), repository.NewSubmissionRepository(db), nil)})
	app := fiber.New()
	router.SetupAIPlatformToolRoutes(app.Group("/api"), handler.NewAIPlatformToolHandler(tools).WithSecret(func() string { return aiToolTestSecret }))
	h := aiToolHTTP{t: t, app: app}

	now := time.Now()
	token := func(user model.User, role string) string {
		return service.MintAIActorToken(aiToolTestSecret, user.ID, role, "run-1", 2*time.Minute, now)
	}
	good, _ := json.Marshal(map[string]interface{}{"tool": "list_my_children", "actor": token(parent, "PARENT"), "args": map[string]interface{}{}})

	// 401: thiếu/sai chữ ký, body bị sửa sau khi ký, timestamp quá cũ.
	rejected := map[string]func() (int, map[string]interface{}){
		"thiếu header chữ ký": func() (int, map[string]interface{}) {
			return h.post("list_my_children", good, good, aiToolTestSecret, now, false)
		},
		"ký bằng bí mật khác": func() (int, map[string]interface{}) {
			return h.post("list_my_children", good, good, "wrong-secret", now, true)
		},
		"body bị sửa sau khi ký": func() (int, map[string]interface{}) {
			return h.post("list_my_children", good, []byte(`{"actor":"x"}`), aiToolTestSecret, now, true)
		},
		"timestamp cũ hơn 300 s": func() (int, map[string]interface{}) {
			return h.post("list_my_children", good, good, aiToolTestSecret, now.Add(-301*time.Second), true)
		},
		"timestamp tương lai xa": func() (int, map[string]interface{}) {
			return h.post("list_my_children", good, good, aiToolTestSecret, now.Add(10*time.Minute), true)
		},
	}
	for name, call := range rejected {
		if status, body := call(); status != 401 || body["ok"] != nil || body["data"] != nil {
			t.Errorf("%s: muốn 401 không dữ liệu, nhận %d %v", name, status, body)
		}
	}
	// Chữ ký không phải số / header rỗng cũng 401.
	req := httptest.NewRequest("POST", "/api/internal/ai-tools/list_my_children", bytes.NewReader(good))
	req.Header.Set("X-Harness-Timestamp", "not-a-number")
	req.Header.Set("X-Harness-Signature", strings.Repeat("0", 64))
	if res, _ := app.Test(req, 20000); res.StatusCode != 401 {
		t.Errorf("timestamp hỏng: muốn 401, nhận %d", res.StatusCode)
	}

	// 401: chữ ký đúng nhưng actor token thiếu, bị sửa, hết hạn, hoặc ký bằng bí mật khác.
	valid := token(parent, "PARENT")
	parts := strings.Split(valid, ".")
	adminPayload := strings.Split(service.MintAIActorToken("attacker", stranger.ID, "ADMIN", "run-1", 2*time.Minute, now), ".")[1]
	badTokens := map[string]string{
		"thiếu token": "", "token rác": "abc", "payload đổi sang ADMIN giữ chữ ký cũ": parts[0] + "." + adminPayload + "." + parts[2],
		"token ký bằng bí mật khác": service.MintAIActorToken("attacker", parent.ID, "PARENT", "run-1", 2*time.Minute, now),
		"token hết hạn":             service.MintAIActorToken(aiToolTestSecret, parent.ID, "PARENT", "run-1", time.Minute, now.Add(-3*time.Minute)),
		"payload rác":               "v1." + strconv.Itoa(1) + "." + parts[2],
	}
	for name, bad := range badTokens {
		if status, body := h.signed("list_my_children", bad, nil); status != 401 || body["ok"] != nil {
			t.Errorf("%s: muốn 401, nhận %d %v", name, status, body)
		}
	}

	// 401: tên tool không nằm trong thân đã ký, hoặc request ký cho tool này bị phát lại sang tool khác.
	childArgs := map[string]interface{}{"child_id": child.ID.String()}
	if status, body := h.signedAs("get_child_attendance", "get_child_grades", valid, childArgs); status != 401 || body["ok"] != nil || body["data"] != nil {
		t.Errorf("phát lại request của get_child_grades sang get_child_attendance: muốn 401 không dữ liệu, nhận %d %v", status, body)
	}
	if status, body := h.signedAs("list_my_children", "", valid, nil); status != 401 || body["ok"] != nil {
		t.Errorf("thân không có tên tool: muốn 401, nhận %d %v", status, body)
	}
	if status, body := h.signedAs("run_sql", "list_my_children", valid, nil); status != 401 || body["ok"] != nil {
		t.Errorf("tên tool trong thân khác đường dẫn (tool lạ): muốn 401, nhận %d %v", status, body)
	}

	// 404: tool không có trong hợp đồng (chữ ký và token đều hợp lệ).
	if status, _ := h.signed("run_sql", valid, nil); status != 404 {
		t.Errorf("tool lạ: muốn 404, nhận %d", status)
	}

	// 200 ok=true: đúng danh tính trong token, đọc qua DB thật.
	status, body := h.signed("list_my_children", valid, nil)
	children, _ := body["data"].(map[string]interface{})["children"].([]interface{})
	if status != 200 || body["ok"] != true || len(children) != 1 || children[0].(map[string]interface{})["child_id"] != child.ID.String() {
		t.Fatalf("phụ huynh hợp lệ phải thấy con đã liên kết, nhận %d %v", status, body)
	}
	if raw, _ := json.Marshal(body); strings.Contains(string(raw), "40study.test") {
		t.Fatalf("phản hồi tool không được chứa email: %s", raw)
	}
	// 200 ok=false: sai vai trò, chưa liên kết, tham số tự xưng người khác không có tác dụng.
	expectError := func(name string, status int, body map[string]interface{}, code string) {
		t.Helper()
		errBody, _ := body["error"].(map[string]interface{})
		if status != 200 || body["ok"] != false || errBody["code"] != code || body["data"] != nil {
			t.Errorf("%s: muốn 200 ok=false %s, nhận %d %v", name, code, status, body)
		}
	}
	status, body = h.signed("list_my_children", token(parent, "STUDENT"), nil)
	expectError("vai STUDENT gọi tool phụ huynh", status, body, "permission_denied")
	status, body = h.signed("get_child_overview", token(stranger, "PARENT"), map[string]interface{}{"child_id": child.ID.String(), "parent_id": parent.ID.String()})
	expectError("phụ huynh lạ", status, body, "not_linked")
	status, body = h.signed("get_child_overview", valid, map[string]interface{}{"child_id": "khong-phai-uuid"})
	expectError("child_id sai", status, body, "invalid_args")
	if status, body = h.signed("get_child_overview", valid, map[string]interface{}{"child_id": child.ID.String()}); status != 200 || body["ok"] != true {
		t.Fatalf("phụ huynh đã liên kết phải xem được tổng quan của con, nhận %d %v", status, body)
	}
}

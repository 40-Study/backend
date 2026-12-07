package service

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// Thao tác ghi qua MCP trên Postgres thật + Redis giả: chuẩn bị không ghi gì, chỉ confirm_action mới ghi; confirmation_id
// dùng một lần, gắn đúng token; quyền và dữ liệu được kiểm lại lúc xác nhận; giới hạn theo giờ; thiếu phạm vi thì bị chặn.

type mcpWriteWorld struct {
	*aiToolWorld
	srv    *MCPServer
	rdb    *redis.Client
	logger *fakeMCPLogger
}

func newMCPWriteWorld(t *testing.T) *mcpWriteWorld {
	w := newAIToolWorld(t)
	w.tools.now = time.Now // service ghi dùng giờ thật nên bộ kiểm cũng vậy
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	classes, courses := repository.NewClassRepository(w.db), repository.NewCourseRepository(w.db)
	actions := &MCPActionServices{
		Conversations: newConversationServiceForTest(w.db),
		Sessions:      NewScheduleService(repository.NewScheduleRepository(w.db), classes, courses, nil, nil),
	}
	logger := &fakeMCPLogger{}
	srv := NewMCPServer(w.tools, logger).WithWrites(NewMCPWriteService(w.tools, actions, rdb))
	return &mcpWriteWorld{aiToolWorld: w, srv: srv, rdb: rdb, logger: logger}
}

func (w *mcpWriteWorld) principal(u model.User, role string, scopes ...string) *MCPPrincipal {
	return &MCPPrincipal{TokenID: uuid.New(), UserID: u.ID, Role: role, Scopes: scopes}
}

// tool gọi tools/call, trả (ok, text, object JSON của text nếu có).
func (w *mcpWriteWorld) tool(p *MCPPrincipal, name string, args map[string]interface{}) (bool, string, map[string]interface{}) {
	w.t.Helper()
	raw, _ := json.Marshal(map[string]interface{}{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]interface{}{"name": name, "arguments": args}})
	reply := w.srv.Handle(context.Background(), p, raw)
	var out struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
		Error *rpcError `json:"error"`
	}
	w.must(json.Unmarshal(reply.Body, &out))
	if out.Error != nil {
		return false, out.Error.Message, nil
	}
	text := out.Result.Content[0].Text
	var obj map[string]interface{}
	_ = json.Unmarshal([]byte(text), &obj)
	return !out.Result.IsError, text, obj
}

func (w *mcpWriteWorld) listed(p *MCPPrincipal) map[string]map[string]interface{} {
	w.t.Helper()
	reply := w.srv.Handle(context.Background(), p, []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	var out struct {
		Result struct {
			Tools []map[string]interface{} `json:"tools"`
		} `json:"result"`
	}
	w.must(json.Unmarshal(reply.Body, &out))
	names := map[string]map[string]interface{}{}
	for _, tool := range out.Result.Tools {
		names[tool["name"].(string)] = tool
	}
	return names
}

func (w *mcpWriteWorld) countSessions(classID uuid.UUID) int64 {
	var n int64
	w.must(w.db.Model(&model.ClassSession{}).Where("class_id = ?", classID).Count(&n).Error)
	return n
}

func TestMCPWriteTools_TeacherSchedule_PrepareConfirmPostgres(t *testing.T) {
	w := newMCPWriteWorld(t)
	class := w.class("Lớp Lý 9B", "active", nil)
	day := time.Now().In(sessionDayZone).AddDate(0, 0, 3).Format("2006-01-02")
	args := map[string]interface{}{"class_id": class.ID.String(), "start_at": day + "T19:00", "end_at": day + "T20:30", "topic": "Ôn tập chương 2"}

	// Không có phạm vi ghi: không thấy tool ghi, gọi thì bị chặn vì thiếu phạm vi.
	readOnly := w.principal(w.teacher, "TEACHER", MCPScopeTeaching)
	if tools := w.listed(readOnly); tools["create_class_session"] != nil || tools[mcpConfirmTool] != nil {
		t.Fatal("token chỉ đọc không được thấy tool ghi")
	}
	if ok, text, _ := w.tool(readOnly, "create_class_session", args); ok || !strings.Contains(text, MCPScopeScheduleWrite) {
		t.Fatalf("thiếu phạm vi ghi phải bị chặn: %s", text)
	}

	p := w.principal(w.teacher, "TEACHER", MCPScopeTeaching, MCPScopeScheduleWrite)
	tools := w.listed(p)
	if tools["create_class_session"] == nil || tools[mcpConfirmTool] == nil || tools["send_message"] != nil {
		t.Fatalf("tool thấy được sai: %v", tools)
	}
	if ann := tools[mcpConfirmTool]["annotations"].(map[string]interface{}); ann["destructiveHint"] != true || ann["readOnlyHint"] != false {
		t.Fatalf("confirm_action phải đánh dấu thao tác ghi: %v", ann)
	}

	// Bước 1: chỉ chuẩn bị, chưa ghi gì.
	ok, text, prep := w.tool(p, "create_class_session", args)
	if !ok || prep["status"] != "needs_confirmation" || !strings.Contains(prep["summary"].(string), "Lớp Lý 9B") {
		t.Fatalf("chuẩn bị: %s", text)
	}
	if w.countSessions(class.ID) != 0 {
		t.Fatal("chuẩn bị không được tạo buổi")
	}
	id := prep["confirmation_id"].(string)

	// Token khác của chính người đó, hay người khác, không xác nhận được (và không làm mất bản nháp... vì đã lấy-và-xoá:
	// kẻ dò được id cũng chỉ làm hỏng nó, không thực hiện được).
	other := w.principal(w.teacher, "TEACHER", MCPScopeScheduleWrite)
	if ok, text, _ := w.tool(other, mcpConfirmTool, map[string]interface{}{"confirmation_id": "fxa_khong-ton-tai"}); ok || !strings.Contains(text, "không tồn tại") {
		t.Fatalf("id lạ: %s", text)
	}

	// Bước 2: xác nhận -> buổi được tạo bằng ScheduleService thật.
	ok, text, done := w.tool(p, mcpConfirmTool, map[string]interface{}{"confirmation_id": id})
	if !ok || done["status"] != "done" || done["session_id"] == nil {
		t.Fatalf("xác nhận: %s", text)
	}
	var sess model.ClassSession
	w.must(w.db.Where("class_id = ?", class.ID).First(&sess).Error)
	if sess.StartTime != "19:00" || sess.EndTime != "20:30" || sess.Date.Format("2006-01-02") != day {
		t.Fatalf("buổi tạo sai: %+v", sess)
	}
	// Dùng một lần.
	if ok, text, _ := w.tool(p, mcpConfirmTool, map[string]interface{}{"confirmation_id": id}); ok || w.countSessions(class.ID) != 1 {
		t.Fatalf("xác nhận lần hai phải bị từ chối: %s", text)
	}
	if !strings.Contains(strings.Join(w.logger.entries, ","), mcpConfirmTool+":create_class_session:ok") {
		t.Fatalf("nhật ký phải ghi lần thực hiện: %v", w.logger.entries)
	}

	// Bản nháp gắn token: token khác không xác nhận được bản nháp của token này.
	_, _, prep = w.tool(p, "cancel_class_session", map[string]interface{}{"session_id": sess.ID.String(), "reason": "Bận"})
	if ok, _, _ := w.tool(other, mcpConfirmTool, map[string]interface{}{"confirmation_id": prep["confirmation_id"]}); ok {
		t.Fatal("token khác không được xác nhận bản nháp")
	}

	// Kiểm lại lúc xác nhận: buổi đã bị huỷ trên web trong lúc chờ -> không làm gì.
	_, _, prep = w.tool(p, "reschedule_class_session", map[string]interface{}{"session_id": sess.ID.String(), "start_at": day + "T08:00", "end_at": day + "T09:30"})
	w.must(w.db.Model(&sess).Update("status", model.SessionCancelled).Error)
	if ok, text, _ := w.tool(p, mcpConfirmTool, map[string]interface{}{"confirmation_id": prep["confirmation_id"]}); ok || !strings.Contains(text, "không còn hợp lệ") {
		t.Fatalf("buổi đã huỷ thì xác nhận phải thất bại: %s", text)
	}
	w.must(w.db.First(&sess, "id = ?", sess.ID).Error)
	if sess.StartTime != "19:00" {
		t.Fatal("buổi không được đổi giờ")
	}

	// Giảng viên không dạy lớp: không chuẩn bị được.
	outsider := w.user("t2", "TEACHER")
	if ok, text, _ := w.tool(w.principal(outsider, "TEACHER", MCPScopeScheduleWrite), "create_class_session", args); ok || !strings.Contains(text, "không có quyền") {
		t.Fatalf("giảng viên khác: %s", text)
	}
}

func TestMCPWriteTools_ParentMessage_ScopeRateAndRecipientPostgres(t *testing.T) {
	w := newMCPWriteWorld(t)
	w.link(false, false)
	p := w.principal(w.parent, "PARENT", MCPScopeChildren, MCPScopeMessages)
	countMessages := func() int64 {
		var n int64
		w.must(w.db.Table("messages").Where("sender_id = ?", w.parent.ID).Count(&n).Error)
		return n
	}

	// Học sinh không liên kết: không chuẩn bị được.
	if ok, text, _ := w.tool(p, "send_message", map[string]interface{}{"recipient_id": w.other.ID.String(), "text": "Chào cháu"}); ok || !strings.Contains(text, "không có quyền") {
		t.Fatalf("người lạ: %s", text)
	}

	ok, text, prep := w.tool(p, "send_message", map[string]interface{}{"recipient_id": w.child.ID.String(), "text": "Con nhớ làm bài nhé"})
	if !ok || prep["details"].(map[string]interface{})["text"] != "Con nhớ làm bài nhé" || countMessages() != 0 {
		t.Fatalf("chuẩn bị tin nhắn: %s", text)
	}
	ok, text, _ = w.tool(p, mcpConfirmTool, map[string]interface{}{"confirmation_id": prep["confirmation_id"]})
	if !ok || countMessages() != 1 {
		t.Fatalf("gửi tin: %s", text)
	}

	// Chủ tài khoản bỏ phạm vi gửi tin (token mới không có phạm vi) sau khi chuẩn bị: không gửi được.
	_, _, prep = w.tool(p, "send_message", map[string]interface{}{"recipient_id": w.child.ID.String(), "text": "Tin hai"})
	narrowed := *p
	narrowed.Scopes = []string{MCPScopeChildren}
	if ok, _, _ := w.tool(&narrowed, mcpConfirmTool, map[string]interface{}{"confirmation_id": prep["confirmation_id"]}); ok || countMessages() != 1 {
		t.Fatal("thiếu phạm vi lúc xác nhận phải bị chặn")
	}

	// Giới hạn mỗi giờ.
	key := mcpWriteRatePrefix + w.parent.ID.String() + ":" + strconv.FormatInt(time.Now().Unix()/3600, 10)
	w.must(w.rdb.Set(context.Background(), key, mcpWriteHourlyLimit, time.Hour).Err())
	_, _, prep = w.tool(p, "send_message", map[string]interface{}{"recipient_id": w.child.ID.String(), "text": "Tin ba"})
	if ok, text, _ := w.tool(p, mcpConfirmTool, map[string]interface{}{"confirmation_id": prep["confirmation_id"]}); ok || !strings.Contains(text, "giới hạn") || countMessages() != 1 {
		t.Fatalf("vượt giới hạn: %s", text)
	}
	// Bị chặn vì giới hạn thì bản nháp còn nguyên: hết giờ (xoá bộ đếm) là xác nhận lại được.
	w.must(w.rdb.Del(context.Background(), key).Err())
	if ok, text, _ := w.tool(p, mcpConfirmTool, map[string]interface{}{"confirmation_id": prep["confirmation_id"]}); !ok || countMessages() != 2 {
		t.Fatalf("xác nhận lại sau giới hạn: %s", text)
	}

	// Học sinh không có tool của phụ huynh, và không có quyền ghi thì không thấy confirm_action.
	student := w.principal(w.child, "STUDENT", MCPScopeLearning)
	if tools := w.listed(student); tools[mcpConfirmTool] != nil || tools["add_evaluation_note"] != nil {
		t.Fatal("học sinh chỉ đọc không thấy tool ghi")
	}
	if ok, _, _ := w.tool(w.principal(w.child, "STUDENT", MCPScopeMessages), "add_evaluation_note", map[string]interface{}{}); ok {
		t.Fatal("học sinh không gọi được tool của phụ huynh")
	}
}

func TestMCPWriteTools_EventBoundsAndFailClosedPostgres(t *testing.T) {
	w := newMCPWriteWorld(t)
	actions := &MCPActionServices{Events: NewPersonalEventService(repository.NewPersonalEventRepository(w.db), nil),
		Assignments: w.tools.d.Assignment} // cố ý không nối luật sửa bài
	w.srv = NewMCPServer(w.tools, w.logger).WithWrites(NewMCPWriteService(w.tools, actions, w.rdb))
	ctx := context.Background()

	// Tham số khổng lồ / lồng nhau: bản nháp lưu Redis chỉ giữ trường của lược đồ, chuỗi cắt theo maxLength.
	p := w.principal(w.child, "STUDENT", MCPScopeCalendar)
	start := time.Now().In(sessionDayZone).AddDate(0, 0, 2).Format("2006-01-02") + "T08:00"
	ok, text, prep := w.tool(p, "create_personal_event", map[string]interface{}{"title": "Ôn thi", "start_at": start,
		"note": strings.Repeat("x", 300000), "rac": strings.Repeat("y", 300000), "end_at": map[string]interface{}{"lồng": "nhau"}})
	if !ok {
		t.Fatalf("chuẩn bị sự kiện: %s", text)
	}
	keys, _ := w.rdb.Keys(ctx, mcpPendingPrefix+"*").Result()
	for _, k := range keys {
		if raw, _ := w.rdb.Get(ctx, k).Bytes(); len(raw) > 4000 {
			t.Fatalf("bản nháp quá lớn: %d byte", len(raw))
		}
	}
	ok, text, done := w.tool(p, mcpConfirmTool, map[string]interface{}{"confirmation_id": prep["confirmation_id"]})
	var n int64
	w.must(w.db.Model(&model.PersonalEvent{}).Where("user_id = ? AND title = ?", w.child.ID, "Ôn thi").Count(&n).Error)
	if !ok || done["event_id"] == nil || n != 1 {
		t.Fatalf("thêm sự kiện: %s (n=%d)", text, n)
	}

	// Dời hạn khi không có luật sửa bài: từ chối, không rơi về chỉ CanManage.
	class := w.class("Lớp Hoá 8", "active", nil)
	due := time.Now().AddDate(0, 0, 1)
	a := w.assignment(class, "Bài tập axit", &due, true)
	teacher := w.principal(w.teacher, "TEACHER", MCPScopeTeachingWrite)
	newDue := time.Now().In(sessionDayZone).AddDate(0, 0, 5).Format("2006-01-02") + "T23:00"
	ok, text, prep = w.tool(teacher, "extend_assignment_deadline", map[string]interface{}{"assignment_id": a.ID.String(), "due_at": newDue})
	if !ok {
		t.Fatalf("chuẩn bị dời hạn: %s", text)
	}
	if ok, text, _ := w.tool(teacher, mcpConfirmTool, map[string]interface{}{"confirmation_id": prep["confirmation_id"]}); ok || !strings.Contains(text, "chưa dùng được") {
		t.Fatalf("thiếu luật sửa bài phải đóng an toàn: %s", text)
	}
	var got model.Assignment
	w.must(w.db.First(&got, "id = ?", a.ID).Error)
	if !got.EndTime.Equal(due) && got.EndTime.Sub(due).Abs() > time.Second {
		t.Fatal("hạn không được đổi")
	}

	// Từ chối đơn nghỉ mà không có lý do: không chuẩn bị (service sẽ đòi lý do).
	if ok, text, _ := w.tool(teacher, "review_absence_request", map[string]interface{}{"request_id": uuid.NewString(), "decision": "reject"}); ok || !strings.Contains(text, "note") {
		t.Fatalf("từ chối thiếu lý do: %s", text)
	}
}

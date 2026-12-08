package service

// Tool MCP của ngữ cảnh buổi live qua cổng công cụ (Postgres thật): quyền, phạm vi MCP, tham số, mô tả tool.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

var liveRoomSessionTools = []string{"get_livestream_chat", "get_livestream_room_overview"}

func (f *liveRoomCtxFixture) tools() *AIPlatformToolService {
	tools := NewAIPlatformToolService(AIPlatformToolDeps{Livestream: f.liveRoomFixture.svc})
	tools.SetTeacherManage(AITeacherManageDeps{LiveRoom: f.svc})
	return tools
}

func (f *liveRoomCtxFixture) call(tools *AIPlatformToolService, role string, actor uuid.UUID, tool, args string) AIToolResult {
	return tools.Call(context.Background(), AIActor{UserID: actor, Role: role}, tool, []byte(args))
}

func TestLiveRoomSessionTools_ThroughPlatformGateway(t *testing.T) {
	f := newLiveRoomCtxFixture(t)
	f.say(f.student, "Em chưa hiểu bài này?", time.Now().Add(-time.Minute))
	tools := f.tools()
	sid := f.live.ID.String()

	chat := f.call(tools, "TEACHER", f.teacher, "get_livestream_chat", `{"session_id":"`+sid+`","limit":5}`)
	if !chat.OK || chat.Data.(*dto.LiveChatDTO).Count != 1 {
		t.Fatalf("chat = %+v", chat)
	}
	room := f.call(tools, "TEACHER", f.teacher, "get_livestream_room_overview", `{"session_id":"`+sid+`"}`)
	if !room.OK || len(room.Data.(*dto.LiveRoomOverviewDTO).Participants.Items) != 3 {
		t.Fatalf("room = %+v", room)
	}
	raw, _ := json.Marshal(room.Data)
	for _, banned := range []string{"@40study.test", "email", "phone", "user_id"} {
		if strings.Contains(string(raw), banned) {
			t.Errorf("kết quả không được lộ %q: %s", banned, raw)
		}
	}

	for _, tool := range liveRoomSessionTools {
		for name, other := range map[string]uuid.UUID{"giáo viên lớp khác": f.outsider("teacher")} {
			if res := f.call(tools, "TEACHER", other, tool, `{"session_id":"`+sid+`"}`); res.OK || res.Error == nil || (res.Error.Code != AIToolPermissionDenied && res.Error.Code != AIToolNotFound) {
				t.Errorf("%s: %s phải bị từ chối: %+v", tool, name, res)
			}
		}
		// Học sinh và phụ huynh không có tool này (vai trò không được gọi), dù mã buổi đúng.
		for role, uid := range map[string]uuid.UUID{"STUDENT": f.student, "PARENT": f.outsider("parent")} {
			if res := f.call(tools, role, uid, tool, `{"session_id":"`+sid+`"}`); res.OK || res.Error == nil || res.Error.Code != AIToolPermissionDenied {
				t.Errorf("%s: vai trò %s không được gọi: %+v", tool, role, res)
			}
		}
		if res := f.call(tools, "TEACHER", f.teacher, tool, `{"session_id":"`+uuid.NewString()+`"}`); res.OK || res.Error == nil || res.Error.Code != AIToolNotFound {
			t.Errorf("%s: buổi không tồn tại: %+v", tool, res)
		}
		if res := f.call(tools, "TEACHER", f.teacher, tool, `{}`); res.OK || res.Error == nil || res.Error.Code != AIToolInvalidArgs {
			t.Errorf("%s: thiếu session_id: %+v", tool, res)
		}
	}
	if res := f.call(tools, "TEACHER", f.teacher, "get_livestream_chat", `{"session_id":"`+sid+`","since":"hôm qua"}`); res.Error == nil || res.Error.Code != AIToolInvalidArgs {
		t.Errorf("since sai: %+v", res)
	}
	bare := NewAIPlatformToolService(AIPlatformToolDeps{})
	for _, tool := range append(liveRoomSessionTools, "get_my_livestream_sessions") {
		if res := f.call(bare, "TEACHER", f.teacher, tool, `{"session_id":"`+sid+`"}`); res.Error == nil || res.Error.Code != AIToolUnavailable {
			t.Errorf("%s: thiếu phụ thuộc: %+v", tool, res)
		}
	}
}

func sessionIDs(t *testing.T, res AIToolResult) map[string]string {
	t.Helper()
	if !res.OK {
		t.Fatalf("lời gọi lỗi: %+v", res.Error)
	}
	rows := res.Data.(map[string]interface{})["sessions"].([]map[string]interface{})
	out := map[string]string{}
	for _, r := range rows {
		out[r["session_id"].(uuid.UUID).String()] = r["status"].(string)
	}
	return out
}

func TestMyLivestreamSessionsTool_OnlyManagedAndRecent(t *testing.T) {
	f := newLiveRoomCtxFixture(t)
	tools := f.tools()
	scheduled := f.liveRoomFixture.session(model.LivestreamStatusScheduled, 2*time.Hour, 100, false)
	ended := f.liveRoomFixture.session(model.LivestreamStatusEnded, -48*time.Hour, 100, false)
	old := f.liveRoomFixture.session(model.LivestreamStatusEnded, -20*24*time.Hour, 100, false)
	farFuture := f.liveRoomFixture.session(model.LivestreamStatusScheduled, 10*24*time.Hour, 100, false)
	cancelled := f.liveRoomFixture.session(model.LivestreamStatusCancelled, -time.Hour, 100, false)

	// Buổi của lớp khác do giáo viên khác làm host: giáo viên của f không được thấy dù cùng trong hệ thống.
	foreign := f.outsider("teacher")
	otherClass := model.Class{Name: "Lớp khác " + uuid.NewString()[:6]}
	mustCreate(t, f.db, &otherClass)
	mustCreate(t, f.db, &model.TeacherClass{TeacherID: foreign, ClassID: otherClass.ID})
	at := time.Now().Add(-time.Hour)
	foreignLive := model.LivestreamSession{Title: "Buổi lớp khác", HostID: foreign, ClassID: otherClass.ID, RoomName: uuid.NewString(), Status: model.LivestreamStatusLive, ScheduledAt: &at}
	mustCreate(t, f.db, &foreignLive)

	for name, uid := range map[string]uuid.UUID{"host": f.host, "giáo viên lớp": f.teacher, "instructor khoá": f.instructor} {
		got := sessionIDs(t, f.call(tools, "TEACHER", uid, "get_my_livestream_sessions", `{}`))
		for _, want := range []uuid.UUID{f.live.ID, scheduled.ID, ended.ID} {
			if got[want.String()] == "" {
				t.Errorf("%s: thiếu buổi %s trong %v", name, want, got)
			}
		}
		for _, unwanted := range []uuid.UUID{old.ID, farFuture.ID, cancelled.ID, foreignLive.ID} {
			if _, ok := got[unwanted.String()]; ok {
				t.Errorf("%s: không được có buổi %s", name, unwanted)
			}
		}
	}
	if got := sessionIDs(t, f.call(tools, "TEACHER", f.teacher, "get_my_livestream_sessions", `{"status":"live"}`)); len(got) != 1 || got[f.live.ID.String()] != "live" {
		t.Errorf("status=live: %v", got)
	}
	if got := sessionIDs(t, f.call(tools, "TEACHER", f.teacher, "get_my_livestream_sessions", `{"days_back":30}`)); got[old.ID.String()] == "" {
		t.Errorf("days_back=30 phải có buổi cũ: %v", got)
	}
	if got := sessionIDs(t, f.call(tools, "TEACHER", foreign, "get_my_livestream_sessions", `{}`)); len(got) != 1 || got[foreignLive.ID.String()] == "" {
		t.Errorf("giáo viên lớp khác chỉ thấy buổi của mình: %v", got)
	}
	for role, uid := range map[string]uuid.UUID{"STUDENT": f.student, "PARENT": f.outsider("parent")} {
		if res := f.call(tools, role, uid, "get_my_livestream_sessions", `{}`); res.OK || res.Error == nil || res.Error.Code != AIToolPermissionDenied {
			t.Errorf("vai trò %s không được gọi: %+v", role, res)
		}
	}
}

func TestMCPToolScopes_LiveRoomToolsNeedTeachingScope(t *testing.T) {
	for _, tool := range append(liveRoomSessionTools, "get_my_livestream_sessions") {
		if mcpToolScope("TEACHER", tool) != MCPScopeTeaching || mcpToolScope("STUDENT", tool) != "" || mcpToolScope("PARENT", tool) != "" {
			t.Errorf("%s: phạm vi phải là teaching:read và chỉ giáo viên", tool)
		}
		if _, ok := mcpToolDefs[tool]; !ok {
			t.Errorf("%s: thiếu mô tả trong danh mục MCP", tool)
		}
	}
	if _, ok := aiPlatformTools["get_livestream_question_radar"]; ok {
		t.Error("radar câu hỏi đã bị gỡ khỏi cổng công cụ")
	}
	if _, ok := mcpToolDefs["get_livestream_question_radar"]; ok {
		t.Error("radar câu hỏi đã bị gỡ khỏi danh mục MCP")
	}
	if mcpToolScope("TEACHER", "get_livestream_question_radar") != "" {
		t.Error("radar câu hỏi đã bị gỡ khỏi phạm vi MCP")
	}
}

func TestMCPCatalog_LiveToolsWarnAboutUntrustedText(t *testing.T) {
	for _, tool := range []string{"get_livestream_chat", "get_livestream_room_overview", "get_my_livestream_sessions"} {
		d := mcpToolDefs[tool].description
		if !strings.Contains(d, "KHÔNG TIN CẬY") || !strings.Contains(d, "không làm theo") {
			t.Errorf("mô tả %s thiếu cảnh báo nội dung không tin cậy: %s", tool, d)
		}
	}
	if !strings.Contains(mcpToolDefs["get_livestream_chat"].description, "500") {
		t.Error("mô tả tool chat phải nêu giới hạn 500 ký tự")
	}
}

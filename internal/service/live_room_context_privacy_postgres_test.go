package service

// Ngữ cảnh buổi live (Postgres thật): phạm vi mức tập trung, cắt danh sách, dữ liệu cá nhân, làm sạch tên và danh sách
// buổi theo quyền (kể cả người dạy thay).

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func (f *liveRoomCtxFixture) binIn(user uuid.UUID, scopeType string, scopeID uuid.UUID, startSec int, focus float64, state string) {
	f.t.Helper()
	mustCreate(f.t, f.db, &model.SessionAttentionBin{UserID: user, ScopeType: scopeType, ScopeID: scopeID, BinStartSec: startSec,
		FocusScore: focus, State: state, CameraMode: "on", CalibrationQuality: "none"})
}

func TestLiveRoomAttention_OnlyThisSessionsParticipantStudents(t *testing.T) {
	f := newLiveRoomCtxFixture(t)
	ctx := context.Background()

	f.bin(f.student, 0, 80, "focused", "on")
	f.bin(f.student, 30, 60, "drifting", "on")

	// Bạn cùng lớp không vào buổi này: bin trùng scope_id của buổi cũng không được tính.
	classmate := f.user("Bạn cùng lớp chưa vào")
	mustCreate(t, f.db, &model.StudentClass{StudentID: classmate, ClassID: f.classID, Status: "active"})
	f.bin(classmate, 0, 5, "distracted", "off")

	// Cùng học viên nhưng bin của buổi live khác, và bin loại vod trùng mã buổi: không được cộng vào.
	other := f.liveRoomFixture.session(model.LivestreamStatusEnded, -3*time.Hour, 100, false)
	f.binIn(f.student, model.StudyScopeLive, other.ID, 0, 1, "distracted")
	f.binIn(f.student, model.StudyScopeLive, other.ID, 30, 1, "distracted")
	f.binIn(f.student, model.StudyScopeVOD, f.live.ID, 0, 2, "distracted")

	// Người dạy trong phòng không phải học viên.
	f.bin(f.teacher, 0, 100, "focused", "on")

	got, err := f.svc.Overview(ctx, f.host, f.live.ID)
	if err != nil {
		t.Fatal(err)
	}
	students := got.Attention.Students
	if len(students) != 1 {
		t.Fatalf("chỉ học viên đã vào buổi này: %+v", students)
	}
	if s := students[0]; s.UserName != f.studentFullName || s.Bins != 2 || s.AvgFocusScore != 70 || s.DriftingBins != 1 || s.DistractedBins != 0 {
		t.Fatalf("bin của buổi khác / loại vod / bạn cùng lớp lọt vào: %+v", s)
	}
}

func TestLiveRoomAttention_CutOffKeepsLowestFocus(t *testing.T) {
	f := newLiveRoomCtxFixture(t)
	low, mid := f.student2(), f.student2()
	f.bin(f.student, 0, 90, "focused", "on")
	f.bin(mid, 0, 50, "drifting", "on")
	f.bin(low, 0, 10, "distracted", "on")
	f.svc.maxAttention = 2

	got, err := f.svc.Overview(context.Background(), f.host, f.live.ID)
	if err != nil {
		t.Fatal(err)
	}
	students := got.Attention.Students
	if len(students) != 2 || students[0].AvgFocusScore != 10 || students[1].AvgFocusScore != 50 {
		t.Fatalf("cắt phải giữ người tập trung thấp nhất: %+v", students)
	}
}

func TestLiveRoomRoster_CutOffKeepsCountsOfWholeRoom(t *testing.T) {
	f := newLiveRoomCtxFixture(t)
	left, kicked := f.student2(), f.student2()
	f.student2()
	now := time.Now()
	mustNoErr(t, f.db.Model(&model.Participant{}).Where("session_id = ? AND user_id = ?", f.live.ID, left).Updates(map[string]interface{}{"is_active": false, "left_at": now}).Error)
	mustNoErr(t, f.db.Model(&model.Participant{}).Where("session_id = ? AND user_id = ?", f.live.ID, kicked).Updates(map[string]interface{}{"is_active": false, "is_kicked": true, "kicked_at": now}).Error)
	f.svc.maxParticipants = 2

	got, err := f.svc.Overview(context.Background(), f.host, f.live.ID)
	if err != nil {
		t.Fatal(err)
	}
	p := got.Participants
	if p.Total != 6 || p.InRoom != 4 || p.Left != 1 || p.Kicked != 1 || !p.Truncated || len(p.Items) != 2 {
		t.Fatalf("số theo trạng thái phải tính trên cả phòng khi cắt danh sách: %+v", p)
	}
	for _, it := range p.Items {
		if it.Status != dto.LiveParticipantInRoom {
			t.Errorf("người đang trong phòng phải đứng trước khi cắt: %+v", it)
		}
	}
	if p.InRoom+p.Left+p.Kicked != p.Total {
		t.Errorf("các số không cộng đủ total: %+v", p)
	}
}

// assertNoPersonalData: kết quả tool không có email, SĐT hay id người dùng nào của phòng.
func (f *liveRoomCtxFixture) assertNoPersonalData(raw []byte, ids ...uuid.UUID) {
	f.t.Helper()
	text := strings.ToLower(string(raw))
	for _, banned := range []string{"@40study.test", "email", "phone", "user_id", "host_id", "password"} {
		if strings.Contains(text, banned) {
			f.t.Errorf("kết quả không được lộ %q: %s", banned, raw)
		}
	}
	for _, id := range append([]uuid.UUID{f.host, f.teacher, f.student, f.instructor}, ids...) {
		if strings.Contains(text, id.String()) {
			f.t.Errorf("kết quả không được lộ id người dùng %s: %s", id, raw)
		}
	}
}

func TestLiveRoomTools_SessionsAndChatOutputHaveNoPersonalData(t *testing.T) {
	f := newLiveRoomCtxFixture(t)
	f.say(f.student, "Em chưa hiểu bài này?", time.Now().Add(-time.Minute))
	f.say(f.host, "Cô nhắc lại nhé", time.Now().Add(-30*time.Second))
	tools := f.tools()

	chat := f.call(tools, "TEACHER", f.teacher, "get_livestream_chat", `{"session_id":"`+f.live.ID.String()+`"}`)
	sessions := f.call(tools, "TEACHER", f.teacher, "get_my_livestream_sessions", `{}`)
	for name, res := range map[string]AIToolResult{"chat": chat, "sessions": sessions} {
		if !res.OK {
			t.Fatalf("%s: %+v", name, res.Error)
		}
		raw, err := json.Marshal(res.Data)
		if err != nil {
			t.Fatal(err)
		}
		f.assertNoPersonalData(raw)
	}
}

func TestRecentChat_SanitizesNamesAndUsesUTC(t *testing.T) {
	f := newLiveRoomCtxFixture(t)
	spoofed := f.user("Cô‮ Giáo​ " + strings.Repeat("A", 200))
	at := time.Date(2026, 12, 8, 9, 30, 0, 0, time.FixedZone("ICT", 7*3600))
	f.say(spoofed, "xin chào", at)

	got, err := f.svc.RecentChat(context.Background(), f.host, f.live.ID, nil, 10)
	if err != nil || got.Count != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	m := got.Messages[0]
	if strings.ContainsAny(m.UserName, "‮​") || len([]rune(m.UserName)) > liveRoomNameRunes || !strings.HasPrefix(m.UserName, "Cô Giáo") {
		t.Errorf("tên phải được làm sạch và cắt: %q", m.UserName)
	}
	if m.CreatedAt != "2026-12-08T02:30:00Z" {
		t.Errorf("created_at phải là UTC: %q", m.CreatedAt)
	}
}

// substituteFor gắn một buổi học (class_session) do `teacher` dạy thay vào phiên live `live`.
func (f *liveRoomCtxFixture) substituteFor(live model.LivestreamSession, teacher uuid.UUID, date time.Time, status model.ClassSessionStatus) {
	f.t.Helper()
	cs := model.ClassSession{ClassID: f.classID, SessionNumber: int(time.Now().UnixNano() % 1000000), Date: date, StartTime: "08:00", EndTime: "09:00", Status: status,
		LivestreamSessionID: &live.ID, SubstituteTeacherID: &teacher}
	mustCreate(f.t, f.db, &cs)
}

func TestMyLivestreamSessions_SubstituteSeesOnlyOpenWindowSessions(t *testing.T) {
	f := newLiveRoomCtxFixture(t)
	ctx := context.Background()
	tools := f.tools()
	sub := f.outsider("teacher")
	today := time.Now().In(sessionDayZone)
	day := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)

	open := f.liveRoomFixture.session(model.LivestreamStatusScheduled, 3*time.Hour, 100, false)
	f.substituteFor(open, sub, day, model.SessionScheduled)
	expired := f.liveRoomFixture.session(model.LivestreamStatusEnded, -5*time.Hour, 100, false)
	f.substituteFor(expired, sub, day.AddDate(0, 0, -10), model.SessionCompleted)
	cancelled := f.liveRoomFixture.session(model.LivestreamStatusScheduled, 4*time.Hour, 100, false)
	f.substituteFor(cancelled, sub, day, model.SessionCancelled)
	notMine := f.liveRoomFixture.session(model.LivestreamStatusScheduled, 5*time.Hour, 100, false) // không dạy thay buổi này

	got := sessionIDs(t, f.call(tools, "TEACHER", sub, "get_my_livestream_sessions", `{}`))
	if len(got) != 1 || got[open.ID.String()] == "" {
		t.Fatalf("người dạy thay chỉ thấy buổi đang trong cửa sổ truy cập: %v", got)
	}
	// Khớp với quyền thật: thấy trong danh sách thì đọc được chat/tổng quan, không thấy thì bị từ chối.
	for _, live := range []model.LivestreamSession{open, expired, cancelled, notMine} {
		_, err := f.svc.RecentChat(ctx, sub, live.ID, nil, 10)
		_, listed := got[live.ID.String()]
		if listed != (err == nil) {
			t.Errorf("buổi %s: có trong danh sách=%v nhưng đọc chat err=%v", live.Title, listed, err)
		}
	}
	// Người dạy thay không thấy gì khi chưa được chỉ định.
	if other := sessionIDs(t, f.call(tools, "TEACHER", f.outsider("teacher"), "get_my_livestream_sessions", `{}`)); len(other) != 0 {
		t.Errorf("người ngoài không được thấy buổi nào: %v", other)
	}
}

// Danh sách phải khớp EnsureSessionManage trên mọi buổi trong cửa sổ, với mọi kiểu người dùng.
func TestMyLivestreamSessions_MatchesSessionManageRule(t *testing.T) {
	f := newLiveRoomCtxFixture(t)
	ctx := context.Background()
	tools := f.tools()

	creator := f.outsider("teacher")
	createdClass := model.Class{Name: "Lớp tự tạo", CreatedBy: &creator}
	mustCreate(t, f.db, &createdClass)
	deletedClass := model.Class{Name: "Lớp đã xoá"}
	mustCreate(t, f.db, &deletedClass)
	deletedTeacher := f.outsider("teacher")
	mustCreate(t, f.db, &model.TeacherClass{TeacherID: deletedTeacher, ClassID: deletedClass.ID})

	at := time.Now().Add(-30 * time.Minute)
	mk := func(host, class uuid.UUID) model.LivestreamSession {
		s := model.LivestreamSession{Title: "Buổi " + uuid.NewString()[:6], HostID: host, ClassID: class, RoomName: uuid.NewString(), Status: model.LivestreamStatusLive, ScheduledAt: &at}
		mustCreate(t, f.db, &s)
		return s
	}
	sessions := []model.LivestreamSession{f.live, mk(f.outsider("teacher"), createdClass.ID), mk(f.outsider("teacher"), deletedClass.ID)}
	mustNoErr(t, f.db.Delete(&deletedClass).Error)

	users := map[string]uuid.UUID{"host": f.host, "giáo viên lớp": f.teacher, "instructor": f.instructor, "học sinh": f.student,
		"người tạo lớp": creator, "giáo viên lớp đã xoá": deletedTeacher, "người ngoài": f.outsider("teacher")}
	for name, uid := range users {
		listed := sessionIDs(t, f.call(tools, "TEACHER", uid, "get_my_livestream_sessions", `{}`))
		for _, s := range sessions {
			_, err := f.liveRoomFixture.svc.ManageLiveSession(ctx, s.ID, uid)
			if _, ok := listed[s.ID.String()]; ok != (err == nil) {
				t.Errorf("%s / buổi %s: có trong danh sách=%v nhưng EnsureSessionManage err=%v", name, s.ID, ok, err)
			}
		}
	}
}

func TestMyLivestreamSessions_OrderLimitClassNameAndErrors(t *testing.T) {
	f := newLiveRoomCtxFixture(t)
	tools := f.tools()
	var newest model.LivestreamSession
	for i := 1; i <= aiMyLiveSessionLimit+5; i++ {
		s := f.liveRoomFixture.session(model.LivestreamStatusEnded, -time.Duration(i)*time.Minute-time.Hour, 100, false)
		if i == 1 {
			newest = s
		}
	}
	res := f.call(tools, "TEACHER", f.teacher, "get_my_livestream_sessions", `{}`)
	if !res.OK {
		t.Fatal(res.Error)
	}
	rows := res.Data.(map[string]interface{})["sessions"].([]map[string]interface{})
	if len(rows) != aiMyLiveSessionLimit {
		t.Fatalf("tối đa %d buổi, được %d", aiMyLiveSessionLimit, len(rows))
	}
	var className string
	mustNoErr(t, f.db.Model(&model.Class{}).Where("id = ?", f.classID).Pluck("name", &className).Error)
	for i, r := range rows {
		if r["class_name"] != className {
			t.Fatalf("thiếu tên lớp: %v", r)
		}
		if i > 0 && fmt.Sprint(rows[i-1]["date"], rows[i-1]["start_time"]) < fmt.Sprint(r["date"], r["start_time"]) {
			t.Fatalf("phải sắp mới nhất trước: %v rồi %v", rows[i-1], r)
		}
	}
	// Buổi đang live (-1 phút) luôn đứng đầu; buổi ended gần nhất ngay sau đó.
	if rows[0]["session_id"] != f.live.ID || rows[1]["session_id"] != newest.ID {
		t.Errorf("thứ tự sai: %v / %v", rows[0], rows[1])
	}

	// Lỗi cơ sở dữ liệu phải trả về, không nuốt thành danh sách rỗng.
	dead, cancel := context.WithCancel(context.Background())
	cancel()
	if res := tools.Call(dead, AIActor{UserID: f.teacher, Role: "TEACHER"}, "get_my_livestream_sessions", []byte(`{}`)); res.OK {
		t.Errorf("lỗi truy vấn phải được trả về: %+v", res)
	}
}

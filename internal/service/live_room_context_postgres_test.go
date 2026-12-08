package service

// Ngữ cảnh phòng live cho tool MCP (Postgres thật): chat, người trong phòng, câu hỏi nhanh, mức tập trung, tìm buổi.
// Quyền: chỉ người quản trị buổi; giáo viên lớp khác, học sinh và phụ huynh bị từ chối.

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type liveRoomCtxFixture struct {
	*livePollFixture
	svc *LiveRoomContextService
}

func newLiveRoomCtxFixture(t *testing.T) *liveRoomCtxFixture {
	t.Helper()
	p := newLivePollFixture(t)
	repo := repository.NewLivestreamRepository(p.db)
	svc := NewLiveRoomContextService(repository.NewChatMessageRepository(p.db), repo, repository.NewParticipantRepository(p.db),
		repository.NewLiveAttentionRepository(p.db), p.polls, p.liveRoomFixture.svc)
	return &liveRoomCtxFixture{livePollFixture: p, svc: svc}
}

// say ghi một tin nhắn với giờ gửi cho trước; trả id.
func (f *liveRoomCtxFixture) say(user uuid.UUID, text string, at time.Time, mods ...func(*model.ChatMessage)) uuid.UUID {
	f.t.Helper()
	m := model.ChatMessage{SessionID: f.live.ID, UserID: user, Message: text}
	m.CreatedAt = at
	for _, mod := range mods {
		mod(&m)
	}
	mustCreate(f.t, f.db, &m)
	return m.ID
}

func (f *liveRoomCtxFixture) outsider(role string) uuid.UUID {
	id := f.user("Người ngoài " + role)
	if role == "parent" {
		mustCreate(f.t, f.db, &model.ParentStudentRelation{ParentUserID: id, StudentUserID: f.student, Status: model.ParentStudentStatusActive})
	}
	return id
}

func (f *liveRoomCtxFixture) bin(user uuid.UUID, startSec int, focus float64, state, camera string) {
	f.t.Helper()
	mustCreate(f.t, f.db, &model.SessionAttentionBin{UserID: user, ScopeType: model.StudyScopeLive, ScopeID: f.live.ID, BinStartSec: startSec,
		FocusScore: focus, State: state, CameraMode: camera, CalibrationQuality: "none"})
}

func denied(err error) bool { return IsForbiddenErr(err) || errors.Is(err, ErrClassNotFound) }

func TestLiveRoomContext_OnlySessionManagersMaySee(t *testing.T) {
	f := newLiveRoomCtxFixture(t)
	ctx := context.Background()
	f.say(f.student, "Em chưa hiểu bài 3?", time.Now().Add(-time.Minute))

	for name, uid := range map[string]uuid.UUID{"giáo viên khác": f.outsider("teacher"), "học sinh lớp": f.student, "phụ huynh": f.outsider("parent")} {
		if res, err := f.svc.RecentChat(ctx, uid, f.live.ID, nil, 50); !denied(err) || res != nil {
			t.Errorf("%s đọc chat: res=%v err=%v, muốn bị từ chối", name, res, err)
		}
		if res, err := f.svc.Overview(ctx, uid, f.live.ID); !denied(err) || res != nil {
			t.Errorf("%s xem phòng: res=%v err=%v, muốn bị từ chối", name, res, err)
		}
	}
	if _, err := f.svc.Overview(ctx, f.host, uuid.New()); !errors.Is(err, ErrSessionNotFound) && !denied(err) {
		t.Errorf("buổi không tồn tại: err=%v", err)
	}
	for name, uid := range map[string]uuid.UUID{"host": f.host, "giáo viên lớp": f.teacher, "instructor khoá": f.instructor} {
		if _, err := f.svc.RecentChat(ctx, uid, f.live.ID, nil, 50); err != nil {
			t.Errorf("%s đọc chat: %v", name, err)
		}
		if _, err := f.svc.Overview(ctx, uid, f.live.ID); err != nil {
			t.Errorf("%s xem phòng: %v", name, err)
		}
	}
}

func TestRecentChat_ExcludesDeletedAppliesSinceAndLimit(t *testing.T) {
	f := newLiveRoomCtxFixture(t)
	ctx := context.Background()
	base := time.Now().Add(-time.Hour).Truncate(time.Second)
	old := f.say(f.student, "tin cũ", base)
	parent := f.say(f.student, "tin gốc", base.Add(time.Minute), func(m *model.ChatMessage) { m.IsPinned = true })
	f.say(f.student, "tin đã xoá", base.Add(2*time.Minute), func(m *model.ChatMessage) { m.IsDeleted = true })
	reply := f.say(f.host, "trả lời", base.Add(3*time.Minute), func(m *model.ChatMessage) { m.ParentID = &parent })

	got, err := f.svc.RecentChat(ctx, f.host, f.live.ID, nil, 100)
	if err != nil {
		t.Fatal(err)
	}
	if got.Count != 3 || got.Messages[0].ID != old.String() || got.Messages[2].ID != reply.String() {
		t.Fatalf("chat = %+v, muốn 3 tin cũ->mới không có tin đã xoá", got)
	}
	if got.Messages[0].UserName != f.studentFullName || !got.Messages[1].IsPinned || got.Messages[2].ParentID == nil || *got.Messages[2].ParentID != parent.String() {
		t.Fatalf("trường tin nhắn sai: %+v", got.Messages)
	}
	since := base.Add(30 * time.Second)
	if got, _ = f.svc.RecentChat(ctx, f.host, f.live.ID, &since, 100); got.Count != 2 || got.Messages[0].ID != parent.String() {
		t.Fatalf("since: %+v", got)
	}
	if got, _ = f.svc.RecentChat(ctx, f.host, f.live.ID, nil, 2); got.Count != 2 || got.Messages[0].ID != parent.String() || got.Messages[1].ID != reply.String() {
		t.Fatalf("limit=2 phải lấy 2 tin MỚI nhất: %+v", got)
	}
}

func TestRecentChat_LimitIsCapped(t *testing.T) {
	f := newLiveRoomCtxFixture(t)
	base := time.Now().Add(-2 * time.Hour)
	rows := make([]model.ChatMessage, LiveChatMaxLimit+20)
	for i := range rows {
		rows[i] = model.ChatMessage{SessionID: f.live.ID, UserID: f.student, Message: "tin " + uuid.NewString()[:6]}
		rows[i].CreatedAt = base.Add(time.Duration(i) * time.Second)
	}
	if err := f.db.CreateInBatches(&rows, 100).Error; err != nil {
		t.Fatal(err)
	}
	for limit, want := range map[int]int{0: LiveChatDefaultLimit, -5: LiveChatDefaultLimit, 5000: LiveChatDefaultLimit, LiveChatMaxLimit: LiveChatMaxLimit} {
		got, err := f.svc.RecentChat(context.Background(), f.host, f.live.ID, nil, limit)
		if err != nil || got.Count != want {
			t.Errorf("limit %d: count=%d err=%v, muốn %d", limit, got.Count, err, want)
		}
	}
}

func TestRecentChat_ClipsLongMessagesAndStripsFormatChars(t *testing.T) {
	f := newLiveRoomCtxFixture(t)
	f.say(f.student, strings.Repeat("ế", 5000), time.Now().Add(-2*time.Minute))
	f.say(f.student, "tin\u202e thường\u200b", time.Now().Add(-time.Minute))
	got, err := f.svc.RecentChat(context.Background(), f.host, f.live.ID, nil, 10)
	if err != nil || got.Count != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if n := len([]rune(got.Messages[0].Message)); n != liveChatMessageRunes || !strings.HasSuffix(got.Messages[0].Message, "…") {
		t.Fatalf("tin dài phải bị cắt còn %d ký tự, được %d", liveChatMessageRunes, n)
	}
	if got.Messages[1].Message != "tin thường" {
		t.Fatalf("tin thường: %q", got.Messages[1].Message)
	}
}

func TestLiveRoomOverview_RosterPollsAndAttention(t *testing.T) {
	f := newLiveRoomCtxFixture(t)
	ctx := context.Background()
	other := f.student2()
	left := f.student2()
	kicked := f.student2()
	now := time.Now()
	mustNoErr(t, f.db.Model(&model.Participant{}).Where("session_id = ? AND user_id = ?", f.live.ID, left).Updates(map[string]interface{}{"is_active": false, "left_at": now}).Error)
	mustNoErr(t, f.db.Model(&model.Participant{}).Where("session_id = ? AND user_id = ?", f.live.ID, kicked).Updates(map[string]interface{}{"is_active": false, "is_kicked": true, "kicked_at": now}).Error)

	poll := f.choice()
	if _, err := f.polls.Vote(ctx, f.student, f.live.ID, poll.ID, vote(1)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.polls.Vote(ctx, other, f.live.ID, poll.ID, vote(2)); err != nil {
		t.Fatal(err)
	}
	two := 1
	if _, err := f.polls.SetCorrect(ctx, f.host, f.live.ID, poll.ID, &two); err != nil {
		t.Fatal(err)
	}
	f.bin(f.student, 0, 90, "focused", "on")
	f.bin(f.student, 30, 70, "drifting", "on")
	f.bin(other, 0, 20, "distracted", "off")
	f.bin(f.teacher, 0, 100, "focused", "on") // người dạy không nằm trong mức tập trung của học viên

	got, err := f.svc.Overview(ctx, f.teacher, f.live.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "live" || got.Title == "" || got.StartedAt != nil && *got.StartedAt == "" {
		t.Fatalf("buổi: %+v", got)
	}
	p := got.Participants
	if p.InRoom != 4 || p.Left != 1 || p.Kicked != 1 || p.Total != 6 || p.Truncated || len(p.Items) != 6 {
		t.Fatalf("người trong phòng: %+v", p)
	}
	statuses := map[string]string{}
	for _, it := range p.Items {
		statuses[it.UserName] = it.Status
		if it.Status == dto.LiveParticipantKicked && it.KickedAt == nil || it.Status == dto.LiveParticipantLeft && it.LeftAt == nil {
			t.Errorf("thiếu giờ rời/bị mời ra: %+v", it)
		}
	}
	if statuses[f.studentFullName] != dto.LiveParticipantInRoom || statuses["Học viên thêm"] == "" {
		t.Fatalf("trạng thái: %+v", statuses)
	}
	if len(got.Polls) != 1 {
		t.Fatalf("polls = %+v", got.Polls)
	}
	pv := got.Polls[0]
	if pv.Question != "2 + 2 = ?" || pv.VoterCount != 2 || pv.EligibleCount != 3 || pv.CorrectOption == nil || *pv.CorrectOption != 1 ||
		len(pv.Counts) != 3 || pv.Counts[1] != 1 || pv.Counts[2] != 1 || len(pv.Voters) != 2 {
		t.Fatalf("poll = %+v", pv)
	}
	chose := map[string]int{}
	for _, v := range pv.Voters {
		chose[v.UserName] = v.OptionIndex
	}
	if chose[f.studentFullName] != 1 || chose["Học viên thêm"] != 2 {
		t.Fatalf("ai chọn gì: %+v", chose)
	}
	a := got.Attention
	if a.BinSeconds != 30 || len(a.Students) != 2 {
		t.Fatalf("attention = %+v", a)
	}
	if a.Students[0].UserName != "Học viên thêm" || a.Students[0].AvgFocusScore != 20 || a.Students[0].DistractedBins != 1 || a.Students[0].CameraOnBins != 0 {
		t.Fatalf("người tập trung thấp nhất phải đứng đầu: %+v", a.Students[0])
	}
	if s := a.Students[1]; s.UserName != f.studentFullName || s.Bins != 2 || s.AvgFocusScore != 80 || s.DriftingBins != 1 || s.CameraOnBins != 2 {
		t.Fatalf("tập trung: %+v", s)
	}
}

func TestLiveRoomOverview_EmptyRoomHasNonNilLists(t *testing.T) {
	f := newLiveRoomCtxFixture(t)
	got, err := f.svc.Overview(context.Background(), f.host, f.live.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Polls == nil || got.Attention.Students == nil || got.Participants.Items == nil {
		t.Fatalf("danh sách rỗng phải là [] không phải null: %+v", got)
	}
}

func mustNoErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestLiveChatSanitizeAndParseSince(t *testing.T) {
	got := liveChatSanitizeText("Em\u202e chưa\u200b hiểu\u2066 bài\ufeff\n\t3")
	if got != "Em chưa hiểu bài 3" {
		t.Fatalf("got %q", got)
	}
	if got := liveChatSanitizeText(norm.NFD.String("hiểu")); got != norm.NFC.String("hiểu") {
		t.Fatalf("phải về NFC: %q", got)
	}
	want := time.Date(2026, 12, 8, 2, 30, 0, 0, time.UTC)
	for _, raw := range []string{"2026-12-08T02:30:00Z", "2026-12-08T09:30:00+07:00", "2026-12-08T09:30:00 07:00", " 2026-12-08T09:30:00 07:00 "} {
		if got, err := ParseLiveSince(raw); err != nil || !got.Equal(want) {
			t.Errorf("%q: %v %v", raw, got, err)
		}
	}
	for _, raw := range []string{"hôm qua", "2026-12-08", "2026-12-08 09:30:00", "2026-12-08T09:30:00 99:99"} {
		if _, err := ParseLiveSince(raw); err == nil {
			t.Errorf("%q: phải lỗi", raw)
		}
	}
}

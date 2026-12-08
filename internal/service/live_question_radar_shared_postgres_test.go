package service

// Radar dùng chung kết quả AI giữa các giảng viên, ngân sách gửi AI, hạn mức chỉ tính khi gọi AI thật, đọc chat bị cắt
// (Postgres thật + Redis giả).

import (
	"context"
	"strings"
	"testing"
	"time"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func TestQuestionRadar_AIResultSharedAcrossManagersButRenderedPerViewer(t *testing.T) {
	f := newRadarFixture(t)
	f.svc.llm = f.llm
	ctx := context.Background()
	at := time.Now().Add(-time.Hour)
	other := f.user("Học sinh khác")
	a := f.say(f.student, "Con trỏ là gì vậy ạ?", at)
	b := f.say(other, "Em cũng chưa hiểu con trỏ?", at.Add(time.Second))
	mine := f.say(f.teacher, "Ai hỏi con trỏ nữa không?", at.Add(2*time.Second))
	f.llm.reply = `{"clusters":[{"label":"Con trỏ","ids":["m1","m2","m3"]}]}`

	byHost, err := f.svc.Radar(ctx, f.host, f.session.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	byTeacher, err := f.svc.Radar(ctx, f.teacher, f.session.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if f.llm.calls != 1 {
		t.Fatalf("hai giảng viên phải dùng chung một lần gọi AI, calls=%d", f.llm.calls)
	}
	// Người xem không thấy tin của chính mình trong kết quả dùng chung.
	if c := byHost.Clusters[0]; c.Count != 3 || c.AskerCount != 3 {
		t.Fatalf("host: %+v", c)
	}
	c := byTeacher.Clusters[0]
	if c.Count != 2 || c.AskerCount != 2 || strings.Join(c.MessageIDs, ",") != a.String()+","+b.String() || byTeacher.AnalyzedMessages != 2 {
		t.Fatalf("giáo viên: %+v (tin của mình %s phải bị loại)", byTeacher, mine)
	}
	if byTeacher.Mode != dto.QuestionRadarModeAI {
		t.Fatalf("mode = %s", byTeacher.Mode)
	}
	// Quyền kiểm trước cache cho từng người gọi.
	if _, err := f.svc.Radar(ctx, f.outsider("teacher"), f.session.ID, nil); !denied(err) {
		t.Fatalf("người ngoài không được đọc cache dùng chung: %v", err)
	}
	// Tin mới đổi khoá cache -> tính lại.
	f.say(f.student, "Mảng khai báo sao?", at.Add(time.Minute))
	f.llm.reply = `{"clusters":[{"label":"Mảng","ids":["m3"]}]}`
	if _, err := f.svc.Radar(ctx, f.host, f.session.ID, nil); err != nil || f.llm.calls != 2 {
		t.Fatalf("tin mới phải làm cache hết hiệu lực: calls=%d err=%v", f.llm.calls, err)
	}
}

func TestQuestionRadar_AIBudgetNewest150Clipped200AndAskerCount(t *testing.T) {
	f := newRadarFixture(t)
	f.svc.llm = f.llm
	ctx := context.Background()
	base := time.Now().Add(-3 * time.Hour)
	rows := make([]model.ChatMessage, 200)
	for i := range rows {
		text := "câu " + radarRef(i) + "?"
		if i == 199 {
			text = strings.Repeat("ê", 450) + "?"
		}
		rows[i] = model.ChatMessage{SessionID: f.session.ID, UserID: f.student, Message: text}
		rows[i].CreatedAt = base.Add(time.Duration(i) * time.Second)
	}
	if err := f.db.CreateInBatches(&rows, 100).Error; err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 150)
	for i := range ids {
		ids[i] = `"` + radarRef(i) + `"`
	}
	f.llm.reply = `{"clusters":[{"label":"Tất cả","ids":[` + strings.Join(ids, ",") + `]}]}`

	got, err := f.svc.Radar(ctx, f.host, f.session.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.AnalyzedMessages != radarMaxMessages || got.Mode != dto.QuestionRadarModeAI || got.Clusters[0].Count != 150 || got.Clusters[0].AskerCount != 1 {
		t.Fatalf("radar: analyzed=%d mode=%s clusters=%+v", got.AnalyzedMessages, got.Mode, got.Clusters)
	}
	if strings.Contains(f.llm.user, `"text":"câu m1?"`) || !strings.Contains(f.llm.user, `"id":"m150"`) || strings.Contains(f.llm.user, `"id":"m151"`) {
		t.Fatalf("chỉ 150 tin mới nhất được gửi AI: %.200s", f.llm.user)
	}
	if strings.Contains(f.llm.user, strings.Repeat("ê", 201)) || !strings.Contains(f.llm.user, strings.Repeat("ê", radarMessageRunes-1)+"…") {
		t.Fatalf("mỗi tin phải bị cắt còn %d ký tự", radarMessageRunes)
	}
	if radarLLMMaxTokens < 150*6 {
		t.Fatalf("max_tokens %d không đủ chỗ cho 150 id", radarLLMMaxTokens)
	}
}

func TestQuestionRadar_TruncatedAIJSONFallsBackAndIsCached(t *testing.T) {
	f := newRadarFixture(t)
	f.svc.llm = f.llm
	ctx := context.Background()
	f.say(f.student, "Em chưa hiểu bài này?", time.Now().Add(-time.Minute))
	f.llm.reply = `{"clusters":[{"label":"Bài","ids":["m1","m`
	for i := 0; i < 3; i++ {
		got, err := f.svc.Radar(ctx, f.host, f.session.ID, nil)
		if err != nil || got.Mode != dto.QuestionRadarModeFallback || got.TotalQuestions != 1 {
			t.Fatalf("lần %d: %+v %v", i, got, err)
		}
	}
	if f.llm.calls != 1 {
		t.Fatalf("AI lỗi cũng được nhớ 20 giây, calls=%d", f.llm.calls)
	}
}

func TestQuestionRadar_FallbackOnlyNeverRateLimited(t *testing.T) {
	f := newRadarFixture(t) // llm = nil
	f.say(f.student, "Em chưa hiểu bài này?", time.Now().Add(-time.Hour))
	for i := 0; i < radarRateMax*3; i++ {
		since := time.Now().Add(-time.Duration(i+1) * time.Minute * 90)
		if _, err := f.svc.Radar(context.Background(), f.host, f.session.ID, &since); err != nil {
			t.Fatalf("lượt %d: %v", i+1, err)
		}
	}
	if n := f.svc.redis.Keys(context.Background(), "rl:live-question-radar:*").Val(); len(n) != 0 {
		t.Fatalf("không được tốn lượt khi không gọi AI: %v", n)
	}
}

func TestQuestionRadar_NoRateTokenWhenNothingToAsk(t *testing.T) {
	f := newRadarFixture(t)
	f.svc.llm = f.llm
	f.say(f.host, "Chào cả lớp", time.Now().Add(-time.Minute))
	f.say(f.teacher, "Tự nói tự nghe", time.Now().Add(-time.Minute))
	for i := 0; i < radarRateMax+2; i++ {
		got, err := f.svc.Radar(context.Background(), f.teacher, f.session.ID, nil)
		if err != nil || got.AnalyzedMessages != 0 || f.llm.calls != 0 {
			t.Fatalf("lượt %d: %+v %v calls=%d", i, got, err, f.llm.calls)
		}
	}
}

func TestQuestionRadar_FormatCharsStrippedFromSamplesInAIAndFallback(t *testing.T) {
	f := newRadarFixture(t)
	ctx := context.Background()
	at := time.Now().Add(-time.Hour)
	f.say(f.student, "Em chưa‮ hiểu​ con trỏ?", at)
	f.say(f.student, "Con trỏ⁦ là gì?", at.Add(time.Second))

	fb, err := f.svc.Radar(ctx, f.host, f.session.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.svc.llm = f.llm
	f.llm.reply = `{"clusters":[{"label":"Con‮ trỏ​","ids":["m1","m2"]}]}`
	ai, err := f.svc.Radar(ctx, f.host, f.session.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, res := range map[string]*dto.QuestionRadarDTO{"fallback": fb, "ai": ai} {
		if len(res.Clusters) == 0 {
			t.Fatalf("%s: không có chủ đề", name)
		}
		for _, c := range res.Clusters {
			text := c.Label
			for _, s := range c.SampleMessages {
				text += s.Message
			}
			if strings.ContainsAny(text, "‮​⁦") {
				t.Errorf("%s: còn ký tự định dạng: %q", name, text)
			}
		}
	}
	if ai.Clusters[0].Label != "Con trỏ" || ai.Clusters[0].SampleMessages[0].Message != "Em chưa hiểu con trỏ?" {
		t.Fatalf("ai = %+v", ai.Clusters[0])
	}
}

func TestRecentChat_ClipsLongMessagesAndStripsFormatChars(t *testing.T) {
	f := newRadarFixture(t)
	f.say(f.student, strings.Repeat("ế", 5000), time.Now().Add(-2*time.Minute))
	f.say(f.student, "tin‮ thường​", time.Now().Add(-time.Minute))
	got, err := f.svc.RecentChat(context.Background(), f.host, f.session.ID, nil, 10)
	if err != nil || got.Count != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if n := len([]rune(got.Messages[0].Message)); n != radarChatMessageRunes || !strings.HasSuffix(got.Messages[0].Message, "…") {
		t.Fatalf("tin dài phải bị cắt còn %d ký tự, được %d", radarChatMessageRunes, n)
	}
	if got.Messages[1].Message != "tin thường" {
		t.Fatalf("tin thường: %q", got.Messages[1].Message)
	}
}

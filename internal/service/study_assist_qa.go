package service

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/aiharness"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/grpc/ai"
)

const (
	studyContextMaxSegments  = 1000
	studyContextMaxRunes     = 60000
	studyContextMaxMaterials = 12000
	// studyContextMaxSegmentRunes chặn một đoạn đơn lẻ quá dài: buildAskLayers luôn giữ đoạn mới nhất,
	// nên nếu không có trần này một đoạn ~85k ký tự có thể đưa nguyên vào prompt của mỗi câu hỏi.
	studyContextMaxSegmentRunes = 2000
	studyAskMaxQuestionRunes    = 2000
	studyAskContextBudget       = 10000
	studyAskMaterialBudget      = 3500
	studyAskTimeout             = 120 * time.Second
)

// StudyContextUpdate: giáo viên đồng bộ lời giảng live (micro/VTT/ghi tay) + học liệu để học sinh hỏi đáp AI.
type StudyContextUpdate struct {
	StudyScope
	Segments  []StudySegment `json:"segments"`
	Materials string         `json:"materials"`
	Append    bool           `json:"append"`
}

// StudyLectureContext: bản chép lời + học liệu của buổi live/bài học lưu trong Redis.
type StudyLectureContext struct {
	Segments  []StudySegment `json:"segments"`
	Materials string         `json:"materials,omitempty"`
	UpdatedAt time.Time      `json:"updated_at"`
	// Chapters không nằm trong JSON của khóa context: chúng ở hash riêng (study_assist_chapters.go) và được gắn vào khi LoadContext.
	Chapters []StudyChapterSummary `json:"chapters,omitempty"`
}

// StudyContextInfo: tóm tắt trạng thái ngữ cảnh bài giảng gửi cho UI (không lộ toàn bộ dữ liệu thừa).
type StudyContextInfo struct {
	SegmentCount int       `json:"segment_count"`
	HasMaterials bool      `json:"has_materials"`
	LastEnd      float64   `json:"last_end"`
	UpdatedAt    time.Time `json:"updated_at,omitempty"`
}

// StudyAskRequest: câu hỏi của học sinh/giáo viên bám sát nội dung bài giảng live.
type StudyAskRequest struct {
	StudyScope
	ChatSessionID string `json:"chat_session_id"`
	Question      string `json:"question"`
	// Teacher: handler đặt sau khi kiểm người hỏi là giảng viên phụ trách phạm vi; client không gửi được trường này.
	Teacher bool `json:"-"`
}

func studyContextKey(key string) string {
	if strings.HasPrefix(key, "study:vod:") {
		parts := strings.Split(key, ":")
		if len(parts) >= 3 {
			return strings.Join(parts[:3], ":") + ":context"
		}
	}
	return key + ":context"
}

func formatStudyTimestamp(sec float64) string {
	if sec < 0 || math.IsNaN(sec) || math.IsInf(sec, 0) {
		sec = 0
	}
	total := int(math.Floor(sec))
	h := total / 3600
	m := (total % 3600) / 60
	s := total % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}

func validateStudySegments(segments []StudySegment) ([]StudySegment, error) {
	if len(segments) > studyContextMaxSegments {
		return nil, aiInvalid("Tối đa 1000 đoạn bản chép lời mỗi lần cập nhật.")
	}
	cleaned := make([]StudySegment, 0, len(segments))
	for _, seg := range segments {
		seg.Text = strings.TrimSpace(seg.Text)
		if math.IsNaN(seg.Start) || math.IsInf(seg.Start, 0) || math.IsNaN(seg.End) || math.IsInf(seg.End, 0) ||
			seg.Start < 0 || seg.End <= seg.Start || seg.End > 86400 || seg.Text == "" {
			return nil, aiInvalid("Mốc bản chép lời không hợp lệ.")
		}
		if utf8.RuneCountInString(seg.Text) > studyContextMaxSegmentRunes {
			return nil, aiInvalid("Mỗi đoạn bản chép lời tối đa 2.000 ký tự.")
		}
		if !normalizeStudySpeaker(&seg) {
			return nil, aiInvalid("Thông tin người nói không hợp lệ.")
		}
		cleaned = append(cleaned, seg)
	}
	return cleaned, nil
}

// singleLineText bỏ ký tự điều khiển/định dạng ẩn và gộp mọi khoảng trắng (kể cả xuống dòng) thành một dấu cách. Dùng cho
// chuỗi do người dùng hoặc model đặt mà sau đó được chép vào prompt theo từng dòng: không cho chúng tự mở dòng mới để giả
// làm mục "[Học liệu…]" hay mốc thời gian "[00:00 - …]".
func singleLineText(v string) string {
	v = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r), r == '\u2028', r == '\u2029':
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, v)
	return strings.Join(strings.Fields(v), " ")
}

// normalizeStudySpeaker chuẩn hóa (một dòng, không ký tự điều khiển, role viết thường) và kiểm trường người nói; trường
// trống là hợp lệ. Tên hiển thị do người tham gia tự đặt nên không được tin.
func normalizeStudySpeaker(seg *StudySegment) bool {
	seg.SpeakerID = singleLineText(seg.SpeakerID)
	seg.SpeakerName = singleLineText(seg.SpeakerName)
	seg.SpeakerRole = strings.ToLower(strings.TrimSpace(seg.SpeakerRole))
	return utf8.RuneCountInString(seg.SpeakerID) <= 100 && utf8.RuneCountInString(seg.SpeakerName) <= 100 &&
		(seg.SpeakerRole == "" || seg.SpeakerRole == "teacher" || seg.SpeakerRole == "student")
}

// withContextLock tuần tự hóa read-modify-write của ngữ cảnh giữa các request/tiến trình (giáo viên đồng bộ tay và
// note-taker ingest cùng ghi một buổi). Chờ tối đa ~3 s rồi báo bận để client thử lại, không ghi đè mất đoạn của bên kia.
func (s *StudyAssistService) withContextLock(ctx context.Context, key string, run func() error) error {
	lock := studyContextKey(key) + ":save-lock"
	owner := uuid.NewString()
	for attempt := 0; ; attempt++ {
		ok, err := s.rdb.SetNX(ctx, lock, owner, 10*time.Second).Result()
		if err != nil {
			return ErrAIUnavailable
		}
		if ok {
			break
		}
		if attempt >= 60 {
			return apperr.ConflictCode("STUDY_BUSY", "Đang cập nhật nội dung bài giảng, vui lòng thử lại.")
		}
		select {
		case <-ctx.Done():
			return ErrAIUnavailable
		case <-time.After(50 * time.Millisecond):
		}
	}
	defer s.rdb.Eval(context.Background(), `if redis.call('get',KEYS[1])==ARGV[1] then return redis.call('del',KEYS[1]) end return 0`, []string{lock}, owner)
	return run()
}

func contextInfoFrom(lec *StudyLectureContext) StudyContextInfo {
	if lec == nil {
		return StudyContextInfo{}
	}
	var lastEnd float64
	for _, s := range lec.Segments {
		if s.End > lastEnd {
			lastEnd = s.End
		}
	}
	return StudyContextInfo{
		SegmentCount: len(lec.Segments),
		HasMaterials: strings.TrimSpace(lec.Materials) != "",
		LastEnd:      lastEnd,
		UpdatedAt:    lec.UpdatedAt,
	}
}

// SaveContext lưu/gộp bản chép lời + học liệu của giáo viên vào Redis (TTL 24h) để học sinh hỏi đáp AI bám sát bài giảng.
func (s *StudyAssistService) SaveContext(ctx context.Context, key string, in StudyContextUpdate) (*StudyContextInfo, error) {
	info, _, err := s.saveContext(ctx, key, in)
	return info, err
}

// saveContext như SaveContext, và trả thêm số đoạn mới thực sự được thêm (sau khi khử trùng).
func (s *StudyAssistService) saveContext(ctx context.Context, key string, in StudyContextUpdate) (*StudyContextInfo, int, error) {
	if s.rdb == nil {
		return nil, 0, ErrAIUnavailable
	}
	segments, err := validateStudySegments(in.Segments)
	if err != nil {
		return nil, 0, err
	}
	materials := strings.TrimSpace(in.Materials)
	if utf8.RuneCountInString(materials) > studyContextMaxMaterials {
		return nil, 0, aiInvalid("Nội dung học liệu tối đa 12.000 ký tự.")
	}
	if len(segments) == 0 && materials == "" {
		return nil, 0, aiInvalid("Cần ít nhất một đoạn lời giảng hoặc nội dung học liệu.")
	}

	var info StudyContextInfo
	var added int
	err = s.withContextLock(ctx, key, func() error {
		var saveErr error
		info, added, saveErr = s.saveContextLocked(ctx, key, in, segments, materials)
		return saveErr
	})
	if err != nil {
		return nil, 0, err
	}
	return &info, added, nil
}

func (s *StudyAssistService) saveContextLocked(ctx context.Context, key string, in StudyContextUpdate, segments []StudySegment, materials string) (StudyContextInfo, int, error) {
	cKey := studyContextKey(key)
	var current StudyLectureContext
	if in.Append {
		if existing, err := s.LoadContext(ctx, key); err == nil && existing != nil {
			current = *existing
		}
	}

	seen := make(map[string]int, len(current.Segments)+len(segments))
	merged := make([]StudySegment, 0, len(current.Segments)+len(segments))
	addSeg := func(seg StudySegment) {
		sig := fmt.Sprintf("%.2f:%.2f:%s", seg.Start, seg.End, seg.Text)
		if seg.SpeakerID != "" {
			// Đoạn có người nói: trùng theo (người nói, start, end). Bản gửi sau thắng, để lời được note-taker chỉnh lại
			// thay cho bản cũ thay vì bị bỏ qua; nó không được tính là đoạn mới.
			sig = fmt.Sprintf("%s:%.2f:%.2f", seg.SpeakerID, seg.Start, seg.End)
		}
		if at, dup := seen[sig]; dup {
			merged[at] = seg
			return
		}
		seen[sig] = len(merged)
		merged = append(merged, seg)
	}
	for _, seg := range current.Segments {
		addSeg(seg)
	}
	baseline := len(merged)
	for _, seg := range segments {
		addSeg(seg)
	}
	added := len(merged) - baseline
	sort.SliceStable(merged, func(i, j int) bool {
		if merged[i].Start == merged[j].Start {
			return merged[i].End < merged[j].End
		}
		return merged[i].Start < merged[j].Start
	})
	if len(merged) > studyContextMaxSegments {
		merged = merged[len(merged)-studyContextMaxSegments:]
	}
	// Giữ phần mới nhất trong ngưỡng studyContextMaxRunes ký tự.
	totalRunes := 0
	keepFrom := len(merged)
	for i := len(merged) - 1; i >= 0; i-- {
		n := utf8.RuneCountInString(merged[i].Text)
		if totalRunes+n > studyContextMaxRunes && keepFrom < len(merged) {
			break
		}
		totalRunes += n
		keepFrom = i
	}
	if keepFrom > 0 && keepFrom < len(merged) {
		merged = merged[keepFrom:]
	}

	if materials != "" || !in.Append {
		current.Materials = materials
	}
	current.Segments = merged
	current.UpdatedAt = time.Now().UTC()

	current.Chapters = nil // chương lưu ở hash riêng, không ghi vào khóa này
	raw, err := json.Marshal(current)
	if err != nil {
		return StudyContextInfo{}, 0, ErrAIUnavailable
	}
	if err := s.rdb.Set(ctx, cKey, raw, 24*time.Hour).Err(); err != nil {
		return StudyContextInfo{}, 0, ErrAIUnavailable
	}
	if !in.Append {
		// Bản chép lời vừa bị thay: chương tóm tắt từ nội dung cũ không được sống tiếp (chương còn khớp thì giữ).
		if err := s.dropStaleChapters(ctx, key, merged); err != nil {
			log.Printf("[StudyAssist] stale chapters not cleared: %v", err)
		}
	}
	s.triggerChapters(key, current)
	return contextInfoFrom(&current), added, nil
}

// LoadContext đọc bản chép lời + học liệu đã đồng bộ của buổi học. Chưa có -> (nil, nil).
func (s *StudyAssistService) LoadContext(ctx context.Context, key string) (*StudyLectureContext, error) {
	if s.rdb == nil {
		return nil, nil
	}
	raw, err := s.rdb.Get(ctx, studyContextKey(key)).Bytes()
	if err == redis.Nil {
		return nil, nil
	}
	if err != nil {
		return nil, ErrAIUnavailable
	}
	var lec StudyLectureContext
	if json.Unmarshal(raw, &lec) != nil {
		return nil, nil
	}
	lec.Chapters = s.loadChapters(ctx, key)
	return &lec, nil
}

// ContextInfo trả tóm tắt số đoạn lời giảng hiện có cho Status.
func (s *StudyAssistService) ContextInfo(ctx context.Context, key string) StudyContextInfo {
	lec, err := s.LoadContext(ctx, key)
	if err != nil || lec == nil {
		return StudyContextInfo{}
	}
	return contextInfoFrom(lec)
}

func tokenizeVietnamese(text string) map[string]struct{} {
	words := map[string]struct{}{}
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			w := strings.ToLower(cur.String())
			if utf8.RuneCountInString(w) >= 2 {
				words[w] = struct{}{}
			}
			cur.Reset()
		}
	}
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return words
}

func buildGroundedQuestionPrompt(question string, segCount, chapterCount int, hasMaterials bool) string {
	return fmt.Sprintf(
		"Học sinh đang học buổi livestream và hỏi dựa trên nội dung giáo viên giảng (%d chương đã tóm tắt, %d đoạn lời giảng%s):\n"+
			"Câu hỏi: %s\n\n"+
			"Yêu cầu bắt buộc khi trả lời:\n"+
			"1. BÁM SÁT nội dung giáo viên đã giảng trong các chương, bản chép lời và học liệu được cung cấp ở ngữ cảnh; phần đầu buổi chỉ có ở mục chương nên đọc cả mục chương trước khi trả lời.\n"+
			"2. Khi giải thích hoặc nhắc lại ý thầy/cô đã dạy, TRÍCH DẪN rõ mốc thời gian dạng `[MM:SS]` từ bản chép lời.\n"+
			"3. Nếu câu hỏi nhắc tới kiến thức CHƯA xuất hiện trong đoạn thầy/cô đã giảng đến lúc này, phải nói rõ "+
			"\"Trong phần thầy/cô đã giảng đến hiện tại chưa đề cập nội dung này\" rồi mới gợi ý ngắn gọn (nếu phù hợp) và tuyệt đối không bịa rằng thầy/cô đã nói.\n"+
			"4. Trả lời tiếng Việt rõ ràng, súc tích, dễ hiểu.",
		chapterCount,
		segCount,
		func() string {
			if hasMaterials {
				return " + học liệu"
			}
			return ""
		}(),
		question,
	)
}

type staticRichStream struct {
	events []*dto.AIChatStreamEvent
	idx    int
}

func (s *staticRichStream) RecvEvent() (*dto.AIChatStreamEvent, error) {
	if s.idx >= len(s.events) {
		return nil, io.EOF
	}
	ev := s.events[s.idx]
	s.idx++
	return ev, nil
}

func (s *staticRichStream) Recv() (*ai.ChatStreamResponse, error) {
	for {
		ev, err := s.RecvEvent()
		if err != nil {
			return nil, err
		}
		if ev.Chunk == "" && !ev.IsFinal && ev.Thinking != nil {
			continue
		}
		return &ai.ChatStreamResponse{Chunk: ev.Chunk, IsFinal: ev.IsFinal}, nil
	}
}

// liveAskStream phát các sự kiện "bước đọc ngữ cảnh" trước, rồi chuyển tiếp luồng của AI. Sự kiện đầu của AI được
// đọc TRƯỚC khi trả preamble: handler chỉ mở SSE 200 sau khi AI đã phản hồi, nên AI sập/chậm không để lại một luồng
// 200 chỉ toàn bước mở đầu rồi mới báo lỗi.
type liveAskStream struct {
	ctx      context.Context
	preamble []*dto.AIChatStreamEvent
	inner    AIChatRichStream
	preIdx   int
	primed   bool
	pending  *dto.AIChatStreamEvent
	ended    bool
}

func (s *liveAskStream) RecvEvent() (*dto.AIChatStreamEvent, error) {
	if !s.primed {
		s.primed = true
		ev, err := s.inner.RecvEvent()
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		s.pending, s.ended = ev, err != nil
	}
	if s.preIdx < len(s.preamble) {
		ev := s.preamble[s.preIdx]
		s.preIdx++
		return ev, nil
	}
	if s.pending != nil {
		ev := s.pending
		s.pending = nil
		return ev, nil
	}
	if s.ended {
		return nil, io.EOF
	}
	return s.inner.RecvEvent()
}

func (s *liveAskStream) Recv() (*ai.ChatStreamResponse, error) {
	for {
		ev, err := s.RecvEvent()
		if err != nil {
			return nil, err
		}
		if ev.Chunk == "" && !ev.IsFinal && ev.Thinking != nil {
			continue
		}
		return &ai.ChatStreamResponse{Chunk: ev.Chunk, IsFinal: ev.IsFinal}, nil
	}
}

type viettelGroundedStream struct {
	ctx     context.Context
	llm     *OpenDesignService
	system  string
	userMsg string
	started bool
	items   chan harnessStreamItem
	done    bool
}

func (s *viettelGroundedStream) start() {
	if s.started {
		return
	}
	s.started = true
	s.items = make(chan harnessStreamItem, 8)
	go func() {
		defer close(s.items)
		s.items <- harnessStreamItem{ev: &dto.AIChatStreamEvent{
			Thinking: &dto.AIChatThinkingEvent{
				ID:     "live-draft",
				Kind:   "thinking",
				Phase:  "drafting",
				Status: "running",
				Title:  "Phân tích bài giảng và soạn câu trả lời",
			},
		}}
		body, _ := json.Marshal(map[string]interface{}{
			"model": s.llm.cfg.ViettelAIModel,
			"messages": []DesignMessage{
				{Role: "system", Content: s.system},
				{Role: "user", Content: s.userMsg},
			},
			"stream":     false,
			"max_tokens": 1800,
		})
		req, err := http.NewRequestWithContext(s.ctx, http.MethodPost, s.llm.endpoint(), bytes.NewReader(body))
		if err != nil {
			s.items <- harnessStreamItem{err: err}
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+s.llm.cfg.ViettelAIAPIKey)
		res, err := s.llm.client.Do(req)
		if err != nil {
			s.items <- harnessStreamItem{err: err}
			return
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			s.items <- harnessStreamItem{err: fmt.Errorf("viettel live qa http %d", res.StatusCode)}
			return
		}
		raw, err := io.ReadAll(io.LimitReader(res.Body, 512*1024+1))
		if err != nil || len(raw) > 512*1024 {
			s.items <- harnessStreamItem{err: errors.New("viettel live qa unreadable")}
			return
		}
		var resp struct {
			Choices []struct {
				Message DesignMessage `json:"message"`
			} `json:"choices"`
		}
		if json.Unmarshal(raw, &resp) != nil || len(resp.Choices) == 0 || strings.TrimSpace(resp.Choices[0].Message.Content) == "" {
			s.items <- harnessStreamItem{err: errors.New("viettel live qa empty answer")}
			return
		}
		s.items <- harnessStreamItem{ev: &dto.AIChatStreamEvent{Chunk: strings.TrimSpace(resp.Choices[0].Message.Content), IsFinal: true}}
	}()
}

func (s *viettelGroundedStream) RecvEvent() (*dto.AIChatStreamEvent, error) {
	if s.done {
		return nil, io.EOF
	}
	s.start()
	item, ok := <-s.items
	if !ok {
		s.done = true
		return nil, io.EOF
	}
	if item.err != nil {
		s.done = true
		return nil, item.err
	}
	if item.ev != nil && item.ev.IsFinal {
		s.done = true
	}
	return item.ev, nil
}

func (s *viettelGroundedStream) Recv() (*ai.ChatStreamResponse, error) {
	for {
		ev, err := s.RecvEvent()
		if err != nil {
			return nil, err
		}
		if ev.Chunk == "" && !ev.IsFinal && ev.Thinking != nil {
			continue
		}
		return &ai.ChatStreamResponse{Chunk: ev.Chunk, IsFinal: ev.IsFinal}, nil
	}
}

// OpenAskStream mở luồng SSE hỏi đáp AI bám sát nội dung giáo viên giảng dạy trong buổi live / bài học.
func (s *StudyAssistService) OpenAskStream(
	key string,
	userID uuid.UUID,
	role string,
	req StudyAskRequest,
) (AIChatRichStream, string, context.CancelFunc, error) {
	question := strings.TrimSpace(req.Question)
	if n := utf8.RuneCountInString(question); n == 0 || n > studyAskMaxQuestionRunes {
		return nil, "", nil, aiInvalid("Câu hỏi phải từ 1 đến 2000 ký tự.")
	}
	chatSessionID := strings.TrimSpace(req.ChatSessionID)
	if chatSessionID == "" {
		chatSessionID = uuid.NewString()
	}
	if len(chatSessionID) > aiSessionIDMaxLen {
		return nil, "", nil, aiInvalid("chat_session_id tối đa 100 ký tự.")
	}

	ctx, cancel := context.WithTimeout(context.Background(), studyAskTimeout)

	lec, err := s.LoadContext(ctx, key)
	if err != nil {
		cancel()
		return nil, "", nil, err
	}
	var poolSummary []string
	if s.rdb != nil {
		if raw, err := s.rdb.Get(ctx, key+":pool").Bytes(); err == nil {
			var pool StudyPool
			if json.Unmarshal(raw, &pool) == nil && len(pool.Summary) > 0 {
				poolSummary = pool.Summary
			}
		}
	}

	var allSegments []StudySegment
	var materials string
	var chapters []StudyChapterSummary
	if lec != nil {
		allSegments = lec.Segments
		materials = lec.Materials
		chapters = lec.Chapters
	}
	teacherAgent := s.liveTeacherAgent(role, req)
	// Giảng viên vẫn dùng được agent (giao bài, hỏi về lớp) khi chưa bật chép lời; học sinh thì cần lời giảng.
	if !teacherAgent && len(allSegments) == 0 && strings.TrimSpace(materials) == "" && len(poolSummary) == 0 && len(chapters) == 0 {
		return &staticRichStream{
			events: []*dto.AIChatStreamEvent{
				{
					Thinking: &dto.AIChatThinkingEvent{
						ID:     "live-ctx-empty",
						Kind:   "thinking",
						Phase:  "context",
						Status: "completed",
						Title:  "Kiểm tra bản chép lời buổi giảng live",
						Detail: "Chưa có đoạn lời giảng nào được giáo viên đồng bộ.",
					},
				},
				{
					Chunk:   "Hiện giáo viên chưa bật chép lời hoặc chưa cập nhật nội dung buổi giảng live. Khi thầy/cô bật mic AI hoặc chia sẻ nội dung bài giảng, em có thể hỏi ngay tại đây — trợ lý sẽ trả lời bám sát nội dung thầy/cô vừa giảng kèm mốc thời gian nhé!",
					IsFinal: true,
				},
			},
		}, chatSessionID, cancel, nil
	}

	layers := buildAskLayers(lec, question)
	selected := layers.Segments()
	workspaceText := formatLectureWorkspace(layers, poolSummary)
	groundedPrompt := buildGroundedQuestionPrompt(question, len(layers.Chapters), len(selected), strings.TrimSpace(materials) != "")

	contextDetail := fmt.Sprintf("Đã trích %d/%d đoạn lời giảng live", len(selected), len(allSegments))
	if len(selected) > 0 {
		contextDetail += fmt.Sprintf(" (tới mốc %s)", formatStudyTimestamp(selected[len(selected)-1].End))
	}
	if len(layers.Chapters) > 0 {
		contextDetail += fmt.Sprintf(" + %d chương đã tóm tắt", len(layers.Chapters))
	}
	if strings.TrimSpace(materials) != "" {
		contextDetail += " + học liệu đính kèm"
	}
	preamble := []*dto.AIChatStreamEvent{
		{
			Thinking: &dto.AIChatThinkingEvent{
				ID:     "live-ctx-load",
				Kind:   "thinking",
				Phase:  "context",
				Status: "completed",
				Title:  "Đọc nội dung bài giảng live của giáo viên",
				Detail: contextDetail,
			},
		},
	}

	// Ưu tiên AI Harness (stream realtime thinking + subagent + completion gates). Live Q&A chạy agent root_edu,
	// nên được bật bằng đúng cờ "chat" như mọi hội thoại khác. Không dùng cờ "study-pool" (sinh câu hỏi ôn tập):
	// bật riêng flow đó không được âm thầm mở agent hội thoại cho học sinh.
	store := chatHistoryStore{s.history}
	historyKey := liveQAHistoryKey(key, chatSessionID)
	if harnessClient := aiharness.ForFlow(harnessFlowChat); harnessClient != nil {
		body := aiharness.RunBody{
			History:        harnessHistory(store.load(ctx, userID, historyKey)),
			Agent:          "root_edu",
			ThreadID:       fmt.Sprintf("%s:liveqa:%s:%s", userID.String(), studyContextKey(key), chatSessionID),
			Message:        groundedPrompt,
			RequestContext: aiharness.RequestContext{UserID: userID.String(), ActiveRole: normalizeHarnessRole(role), ScopedPermissions: []string{}},
			RuntimeInputs:  map[string]string{"workspace_items": workspaceText},
			Bundle: map[string]any{
				"chapters":             capChaptersForBundle(layers.Chapters, studyAskBundleChapterBudget),
				"segments":             selected,
				"transcript_materials": materials,
			},
		}
		var actions func(map[string]interface{}) []dto.AIChatAction
		if teacherAgent {
			body.Message = buildTeacherLivePrompt(question, req.SessionID, len(allSegments))
			actions = s.teacherLiveRun(ctx, &body, harnessClient.Secret(), userID)
		}
		stream := &harnessChatStream{
			ctx: ctx,
			run: func(onEvent func(aiharness.Event)) (*aiharness.RunOutcome, error) {
				return harnessClient.RunStream(ctx, body, onEvent)
			},
			actions: actions,
		}
		return &liveAskStream{ctx: ctx, preamble: preamble, inner: recordedRich(store, stream, userID, historyKey, question)}, chatSessionID, cancel, nil
	}

	// Dự phòng: gọi trực tiếp Viettel AI với cùng ngữ cảnh bài giảng đã chọn.
	if s.llm == nil || !s.llm.Configured() {
		cancel()
		log.Printf("[StudyAssist] live ask unavailable: neither harness nor Viettel AI configured")
		return nil, "", nil, ErrAIUnavailable
	}
	system := "Bạn là trợ giảng AI trong lớp học trực tuyến 40Study. Chỉ trả lời dựa trên bản chép lời buổi giảng và học liệu giáo viên cung cấp. Luôn trích dẫn mốc thời gian [MM:SS] khi nhắc lại lời giảng. Nếu kiến thức chưa được giảng, nói rõ là giáo viên chưa đề cập trong phần đã giảng — không bịa đặt."
	return &liveAskStream{
		ctx:      ctx,
		preamble: preamble,
		inner: recordedRich(store, &viettelGroundedStream{
			ctx:     ctx,
			llm:     s.llm,
			system:  system,
			userMsg: workspaceText + "\n\n" + groundedPrompt,
		}, userID, historyKey, question),
	}, chatSessionID, cancel, nil
}

// liveQAHistoryKey: khoá phiên hỏi đáp live trong ai_chat_turns = băm của (ngữ cảnh buổi/bài, chat_session_id của client).
// Luôn đi kèm user_id khi đọc/ghi; băm giữ độ dài cố định (cột session_id tối đa 100 ký tự) và không lẫn với phiên chat chính.
func liveQAHistoryKey(contextKey, chatSessionID string) string {
	sum := sha1.Sum([]byte(studyContextKey(contextKey) + "\x00" + chatSessionID))
	return "liveqa:" + hex.EncodeToString(sum[:16])
}

// recordedRich bọc luồng hỏi đáp live để ghi lượt; luồng vẫn là AIChatRichStream (liveAskStream cần RecvEvent).
func recordedRich(store chatHistoryStore, in AIChatRichStream, userID uuid.UUID, historyKey, question string) AIChatRichStream {
	if rich, ok := store.wrap(in, userID, historyKey, question).(AIChatRichStream); ok {
		return rich
	}
	return in
}

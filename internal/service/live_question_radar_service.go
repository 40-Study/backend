package service

// Radar câu hỏi của chat buổi live cho giảng viên (REST và tool MCP dùng chung). Quyền xem = quyền quản trị buổi live đang
// dùng cho chat (EnsureSessionManage: host, giáo viên lớp, instructor khoá, giáo viên dạy thay). Kết quả cache ngắn trong
// Redis theo (buổi, mốc since, tin mới nhất) và dùng chung cho mọi người xem; mỗi giảng viên chỉ được tính mới một số lần mỗi phút để không đốt hạn mức AI.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/config"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

const (
	QuestionRadarRateLimitedCode = "QUESTION_RADAR_RATE_LIMITED"

	// Radar chỉ xét 150 tin mới nhất, mỗi tin cắt 200 ký tự: đủ để id của mọi tin nằm trong max_tokens của AI.
	radarMaxMessages    = 150
	radarMessageRunes   = 200
	radarSamplesPerHead = 3
	// Tin nhắn trả về cho tool đọc chat là nội dung không tin cậy của học sinh nên bị cắt.
	radarChatMessageRunes = 500
	radarCacheTTL         = 20 * time.Second
	radarRateWindow       = time.Minute
	radarRateMax          = 6
	// Mặc định/tối đa của tool đọc chat MCP.
	LiveChatDefaultLimit = 100
	LiveChatMaxLimit     = 300
)

// liveSessionManager: nguồn sự thật duy nhất "người này quản trị được buổi live" (LivestreamService.EnsureSessionManage).
type liveSessionManager interface {
	EnsureSessionManage(ctx context.Context, sessionID, userID uuid.UUID) error
}

// radarMessage: một tin nhắn chat đã làm sạch (gọn khoảng trắng, kẹp độ dài) đưa vào radar.
type radarMessage struct {
	ID        uuid.UUID
	UserID    uuid.UUID
	UserName  string
	Text      string
	CreatedAt time.Time
}

type LiveQuestionRadarService struct {
	chat     repository.ChatMessageRepositoryInterface
	sessions repository.LivestreamRepositoryInterface
	access   liveSessionManager
	redis    *redis.Client
	llm      questionRadarLLM
	now      func() time.Time
}

// NewLiveQuestionRadarService: redis nil = không cache và không giới hạn tần suất (dev/test); llm nil hoặc chưa cấu hình =
// luôn gom bằng từ khoá.
func NewLiveQuestionRadarService(chat repository.ChatMessageRepositoryInterface, sessions repository.LivestreamRepositoryInterface,
	access liveSessionManager, rdb *redis.Client, cfg *config.Config) *LiveQuestionRadarService {
	s := &LiveQuestionRadarService{chat: chat, sessions: sessions, access: access, redis: rdb, now: time.Now}
	if llm := newViettelQuestionRadarLLM(cfg); llm != nil {
		s.llm = llm
	}
	return s
}

// authorize kiểm quyền quản trị buổi live rồi trả buổi đó.
func (s *LiveQuestionRadarService) authorize(ctx context.Context, actor, sessionID uuid.UUID) (*model.LivestreamSession, error) {
	if err := s.access.EnsureSessionManage(ctx, sessionID, actor); err != nil {
		return nil, err
	}
	session, err := s.sessions.GetByID(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if session == nil {
		return nil, ErrSessionNotFound
	}
	return session, nil
}

// radarMessages lọc tin của host, làm sạch và kẹp độ dài (rows cũ -> mới); tin của người gọi vẫn còn để AI dùng chung
// cho mọi người xem, bước dựng kết quả mới loại chúng đi.
func radarMessages(rows []model.ChatMessage, hostID uuid.UUID) []radarMessage {
	out := make([]radarMessage, 0, len(rows))
	for _, m := range rows {
		if m.UserID == hostID {
			continue
		}
		if text := radarSanitizeText(m.Message); text != "" {
			out = append(out, radarMessage{ID: m.ID, UserID: m.UserID, UserName: userDisplayName(m.User), Text: radarClip(text, radarMessageRunes), CreatedAt: m.CreatedAt})
		}
	}
	return out
}

// withoutAuthor bỏ tin của một người (radar chỉ xét câu hỏi của học sinh, không tính chính người đang xem).
func withoutAuthor(msgs []radarMessage, userID uuid.UUID) []radarMessage {
	out := make([]radarMessage, 0, len(msgs))
	for _, m := range msgs {
		if m.UserID != userID {
			out = append(out, m)
		}
	}
	return out
}

// RecentChat: tin nhắn chat gần đây của buổi (cho tool MCP get_livestream_chat), cũ -> mới. Tên hiển thị, nội dung, giờ,
// ghim, tin được trả lời; không có email, SĐT hay id người dùng.
func (s *LiveQuestionRadarService) RecentChat(ctx context.Context, actor, sessionID uuid.UUID, since *time.Time, limit int) (*dto.LiveChatDTO, error) {
	if limit < 1 || limit > LiveChatMaxLimit {
		limit = LiveChatDefaultLimit
	}
	if _, err := s.authorize(ctx, actor, sessionID); err != nil {
		return nil, err
	}
	rows, err := s.chat.ListRecentBySession(ctx, sessionID, since, limit)
	if err != nil {
		return nil, err
	}
	out := &dto.LiveChatDTO{SessionID: sessionID.String(), Messages: make([]dto.LiveChatMessageDTO, 0, len(rows))}
	for _, m := range rows {
		item := dto.LiveChatMessageDTO{ID: m.ID.String(), UserName: userDisplayName(m.User), Message: radarClip(radarSanitizeText(m.Message), radarChatMessageRunes),
			CreatedAt: m.CreatedAt.Format(time.RFC3339), IsPinned: m.IsPinned}
		if m.ParentID != nil {
			parent := m.ParentID.String()
			item.ParentID = &parent
		}
		out.Messages = append(out.Messages, item)
	}
	out.Count = len(out.Messages)
	return out, nil
}

// radarCacheEntry: kết quả dùng chung cho mọi người xem của một (buổi, since, tin mới nhất). Mode "ai" giữ các nhóm AI
// (id thật); mode "fallback" nghĩa là AI đã thử mà lỗi, người xem tự gom bằng từ khoá (rẻ, không cần lưu).
type radarCacheEntry struct {
	Mode   string            `json:"mode"`
	Groups []radarCacheGroup `json:"groups,omitempty"`
}

type radarCacheGroup struct {
	Label string   `json:"label"`
	IDs   []string `json:"ids"`
}

// Radar gom câu hỏi trong chat của buổi thành chủ đề. since nil = cả buổi. Quyền được kiểm cho từng người gọi trước khi
// đọc cache; chỉ lần gọi AI thật sự mới tốn lượt giới hạn tần suất.
func (s *LiveQuestionRadarService) Radar(ctx context.Context, actor, sessionID uuid.UUID, since *time.Time) (*dto.QuestionRadarDTO, error) {
	session, err := s.authorize(ctx, actor, sessionID)
	if err != nil {
		return nil, err
	}
	rows, err := s.chat.ListRecentBySession(ctx, session.ID, since, radarMaxMessages)
	if err != nil {
		return nil, err
	}
	all := radarMessages(rows, session.HostID)
	msgs := withoutAuthor(all, actor)
	mode, groups := dto.QuestionRadarModeFallback, []radarGroup(nil)
	if s.llm != nil && s.llm.Configured() && len(msgs) > 0 {
		entry, err := s.sharedAIResult(ctx, actor, radarCacheKey(session.ID, since, rows[len(rows)-1].ID), all)
		if err != nil {
			return nil, err
		}
		if entry.Mode == dto.QuestionRadarModeAI {
			mode, groups = dto.QuestionRadarModeAI, entry.groupsFor(msgs)
		}
	}
	if mode == dto.QuestionRadarModeFallback {
		groups = fallbackRadarGroups(msgs)
	}
	return buildRadarResult(sessionID, mode, groups, msgs, since, s.now()), nil
}

// sharedAIResult trả kết quả AI trong cache dùng chung, hoặc gọi AI (tốn một lượt của giảng viên) rồi lưu. Không đếm
// được tần suất thì không dám gọi AI và không lưu gì (lỗi tạm thời).
func (s *LiveQuestionRadarService) sharedAIResult(ctx context.Context, actor uuid.UUID, key string, all []radarMessage) (*radarCacheEntry, error) {
	if cached := s.cacheGet(ctx, key); cached != nil {
		return cached, nil
	}
	allowed, err := s.takeRateToken(ctx, actor)
	if err != nil {
		log.Printf("[QuestionRadar] rate limiter lỗi, dùng gom từ khoá: %v", err)
		return &radarCacheEntry{Mode: dto.QuestionRadarModeFallback}, nil
	}
	if !allowed {
		return nil, apperr.TooManyRequestsCode(QuestionRadarRateLimitedCode, "Bạn đang xem radar quá nhanh, vui lòng thử lại sau ít phút.")
	}
	entry := &radarCacheEntry{Mode: dto.QuestionRadarModeFallback}
	if groups, err := s.clusterWithLLM(ctx, all); err != nil {
		log.Printf("[QuestionRadar] AI lỗi hoặc trả kết quả không hợp lệ, dùng gom từ khoá: %v", err)
	} else {
		entry.Mode = dto.QuestionRadarModeAI
		for _, g := range groups {
			cg := radarCacheGroup{Label: g.label}
			for _, i := range g.idx {
				cg.IDs = append(cg.IDs, all[i].ID.String())
			}
			entry.Groups = append(entry.Groups, cg)
		}
	}
	s.cachePut(ctx, key, entry)
	return entry, nil
}

// groupsFor đổi nhóm đã lưu (id thật) về chỉ số trong msgs của người xem; tin không còn trong msgs (của chính người xem,
// đã xoá) bị bỏ và nhóm rỗng bị loại.
func (e *radarCacheEntry) groupsFor(msgs []radarMessage) []radarGroup {
	pos := make(map[string]int, len(msgs))
	for i, m := range msgs {
		pos[m.ID.String()] = i
	}
	var groups []radarGroup
	for _, cg := range e.Groups {
		g := radarGroup{label: cg.Label}
		for _, id := range cg.IDs {
			if i, ok := pos[id]; ok {
				g.idx = append(g.idx, i)
			}
		}
		if len(g.idx) > 0 {
			groups = append(groups, g)
		}
	}
	return groups
}

func (s *LiveQuestionRadarService) clusterWithLLM(ctx context.Context, msgs []radarMessage) ([]radarGroup, error) {
	user, err := radarPromptInput(msgs)
	if err != nil {
		return nil, err
	}
	raw, err := s.llm.Complete(ctx, questionRadarSystemPrompt, user)
	if err != nil {
		return nil, err
	}
	return parseRadarLLMOutput(raw, len(msgs))
}

// buildRadarResult dựng kết quả từ các nhóm: số đếm tính lại từ chỉ số hợp lệ, chủ đề xếp theo số người hỏi giảm dần, rồi
// số câu giảm dần, rồi tin nhắn sớm nhất, tối đa radarMaxClusters chủ đề.
func buildRadarResult(sessionID uuid.UUID, mode string, groups []radarGroup, msgs []radarMessage, since *time.Time, now time.Time) *dto.QuestionRadarDTO {
	askers := make([]int, len(groups))
	for gi := range groups {
		sort.Ints(groups[gi].idx)
		seen := map[uuid.UUID]bool{}
		for _, i := range groups[gi].idx {
			seen[msgs[i].UserID] = true
		}
		askers[gi] = len(seen)
	}
	order := make([]int, len(groups))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		ga, gb := order[a], order[b]
		if askers[ga] != askers[gb] {
			return askers[ga] > askers[gb]
		}
		if len(groups[ga].idx) != len(groups[gb].idx) {
			return len(groups[ga].idx) > len(groups[gb].idx)
		}
		return groups[ga].idx[0] < groups[gb].idx[0]
	})
	if len(order) > radarMaxClusters {
		order = order[:radarMaxClusters]
	}
	result := &dto.QuestionRadarDTO{SessionID: sessionID.String(), Mode: mode, Clusters: make([]dto.QuestionRadarClusterDTO, 0, len(order)),
		AnalyzedMessages: len(msgs), GeneratedAt: now.UTC().Format(time.RFC3339)}
	if since != nil {
		result.Since = since.UTC().Format(time.RFC3339)
	}
	for _, gi := range order {
		g := groups[gi]
		cluster := dto.QuestionRadarClusterDTO{Label: g.label, Count: len(g.idx), AskerCount: askers[gi], MessageIDs: make([]string, 0, len(g.idx)),
			SampleMessages: []dto.QuestionRadarSampleDTO{}}
		for _, i := range g.idx {
			cluster.MessageIDs = append(cluster.MessageIDs, msgs[i].ID.String())
		}
		from := len(g.idx) - radarSamplesPerHead
		if from < 0 {
			from = 0
		}
		for _, i := range g.idx[from:] {
			cluster.SampleMessages = append(cluster.SampleMessages, dto.QuestionRadarSampleDTO{
				MessageID: msgs[i].ID.String(), UserName: msgs[i].UserName, Message: msgs[i].Text})
		}
		result.TotalQuestions += cluster.Count
		result.Clusters = append(result.Clusters, cluster)
	}
	return result
}

// radarCacheKey dùng chung cho mọi người xem: gồm id tin mới nhất nên tin mới tự làm kết quả cũ hết hiệu lực.
func radarCacheKey(sessionID uuid.UUID, since *time.Time, newest uuid.UUID) string {
	scope := "all"
	if since != nil {
		scope = strconv.FormatInt(since.UnixNano(), 10)
	}
	return fmt.Sprintf("live:question-radar:%s:%s:%s", sessionID, scope, newest)
}

func (s *LiveQuestionRadarService) cacheGet(ctx context.Context, key string) *radarCacheEntry {
	if s.redis == nil {
		return nil
	}
	raw, err := s.redis.Get(ctx, key).Bytes()
	if err != nil {
		return nil
	}
	var out radarCacheEntry
	if json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return &out
}

func (s *LiveQuestionRadarService) cachePut(ctx context.Context, key string, result *radarCacheEntry) {
	if s.redis == nil {
		return
	}
	if raw, err := json.Marshal(result); err == nil {
		if err := s.redis.Set(ctx, key, raw, radarCacheTTL).Err(); err != nil {
			log.Printf("[QuestionRadar] không ghi được cache: %v", err)
		}
	}
}

// radarRateScript tăng bộ đếm và đặt hạn trong một bước nguyên tử.
var radarRateScript = redis.NewScript(`local n = redis.call('INCR', KEYS[1])
if n == 1 or redis.call('PTTL', KEYS[1]) < 0 then redis.call('PEXPIRE', KEYS[1], ARGV[1]) end
return n`)

// takeRateToken: true nếu giảng viên còn lượt tính mới trong phút này. Cache hit không tốn lượt.
func (s *LiveQuestionRadarService) takeRateToken(ctx context.Context, actor uuid.UUID) (bool, error) {
	if s.redis == nil {
		return true, nil
	}
	n, err := radarRateScript.Run(ctx, s.redis, []string{"rl:live-question-radar:" + actor.String()}, radarRateWindow.Milliseconds()).Int64()
	if err != nil {
		return false, err
	}
	return n <= radarRateMax, nil
}

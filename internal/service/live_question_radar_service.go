package service

// Radar câu hỏi của chat buổi live cho giảng viên (REST và tool MCP dùng chung). Quyền xem = quyền quản trị buổi live đang
// dùng cho chat (EnsureSessionManage: host, giáo viên lớp, instructor khoá, giáo viên dạy thay). Kết quả cache ngắn trong
// Redis theo (buổi, mốc since) và mỗi giảng viên chỉ được tính mới một số lần mỗi phút để không đốt hạn mức AI.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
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

	radarMaxMessages    = 300
	radarMessageRunes   = 300
	radarSampleRunes    = 200
	radarSamplesPerHead = 3
	radarCacheTTL       = 20 * time.Second
	radarRateWindow     = time.Minute
	radarRateMax        = 6
	// Mặc định/tối đa của tool đọc chat MCP.
	LiveChatDefaultLimit = 100
	LiveChatMaxLimit     = radarMaxMessages
)

// liveSessionManager: nguồn sự thật duy nhất "người này quản trị được buổi live" (LivestreamService.EnsureSessionManage).
type liveSessionManager interface {
	EnsureSessionManage(ctx context.Context, sessionID, userID uuid.UUID) error
}

// radarMessage: một tin nhắn chat đã làm sạch (gọn khoảng trắng, kẹp độ dài) đưa vào radar.
type radarMessage struct {
	ID        uuid.UUID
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

// studentMessages lấy tối đa radarMaxMessages tin nhắn mới nhất (sau since), bỏ tin của host và của chính người gọi
// (radar chỉ xét câu hỏi của học sinh).
func (s *LiveQuestionRadarService) studentMessages(ctx context.Context, session *model.LivestreamSession, actor uuid.UUID, since *time.Time) ([]radarMessage, error) {
	rows, err := s.chat.ListRecentBySession(ctx, session.ID, since, radarMaxMessages)
	if err != nil {
		return nil, err
	}
	out := make([]radarMessage, 0, len(rows))
	for _, m := range rows {
		if m.UserID == session.HostID || m.UserID == actor {
			continue
		}
		if text := strings.Join(strings.Fields(m.Message), " "); text != "" {
			out = append(out, radarMessage{ID: m.ID, UserName: userDisplayName(m.User), Text: radarClip(text, radarMessageRunes), CreatedAt: m.CreatedAt})
		}
	}
	return out, nil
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
		item := dto.LiveChatMessageDTO{ID: m.ID.String(), UserName: userDisplayName(m.User), Message: m.Message,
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

// Radar gom câu hỏi trong chat của buổi thành chủ đề. since nil = cả buổi.
func (s *LiveQuestionRadarService) Radar(ctx context.Context, actor, sessionID uuid.UUID, since *time.Time) (*dto.QuestionRadarDTO, error) {
	session, err := s.authorize(ctx, actor, sessionID)
	if err != nil {
		return nil, err
	}
	key := radarCacheKey(sessionID, actor, since)
	if cached := s.cacheGet(ctx, key); cached != nil {
		return cached, nil
	}
	msgs, err := s.studentMessages(ctx, session, actor, since)
	if err != nil {
		return nil, err
	}
	useLLM := s.llm != nil && s.llm.Configured() && len(msgs) > 0
	if len(msgs) > 0 {
		allowed, err := s.takeRateToken(ctx, actor)
		if err != nil {
			// Không đếm được tần suất thì không dám gọi AI: vẫn trả kết quả gom bằng từ khoá.
			log.Printf("[QuestionRadar] rate limiter lỗi, dùng gom từ khoá: %v", err)
			useLLM = false
		} else if !allowed {
			return nil, apperr.TooManyRequestsCode(QuestionRadarRateLimitedCode, "Bạn đang xem radar quá nhanh, vui lòng thử lại sau ít phút.")
		}
	}
	mode, groups := dto.QuestionRadarModeFallback, []radarGroup(nil)
	if useLLM {
		if g, err := s.clusterWithLLM(ctx, msgs); err != nil {
			log.Printf("[QuestionRadar] AI lỗi hoặc trả kết quả không hợp lệ, dùng gom từ khoá: %v", err)
		} else {
			mode, groups = dto.QuestionRadarModeAI, g
		}
	}
	if mode == dto.QuestionRadarModeFallback {
		groups = fallbackRadarGroups(msgs)
	}
	result := buildRadarResult(sessionID, mode, groups, msgs, since, s.now())
	s.cachePut(ctx, key, result)
	return result, nil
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

// buildRadarResult dựng kết quả từ các nhóm: số đếm tính lại từ chỉ số hợp lệ, chủ đề xếp theo số câu giảm dần rồi theo
// tin nhắn sớm nhất, tối đa radarMaxClusters chủ đề.
func buildRadarResult(sessionID uuid.UUID, mode string, groups []radarGroup, msgs []radarMessage, since *time.Time, now time.Time) *dto.QuestionRadarDTO {
	sort.SliceStable(groups, func(i, j int) bool {
		if len(groups[i].idx) != len(groups[j].idx) {
			return len(groups[i].idx) > len(groups[j].idx)
		}
		return groups[i].idx[0] < groups[j].idx[0]
	})
	if len(groups) > radarMaxClusters {
		groups = groups[:radarMaxClusters]
	}
	result := &dto.QuestionRadarDTO{SessionID: sessionID.String(), Mode: mode, Clusters: make([]dto.QuestionRadarClusterDTO, 0, len(groups)),
		AnalyzedMessages: len(msgs), GeneratedAt: now.UTC().Format(time.RFC3339)}
	if since != nil {
		result.Since = since.UTC().Format(time.RFC3339)
	}
	for _, g := range groups {
		sort.Ints(g.idx)
		cluster := dto.QuestionRadarClusterDTO{Label: g.label, Count: len(g.idx), MessageIDs: make([]string, 0, len(g.idx)),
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
				MessageID: msgs[i].ID.String(), UserName: msgs[i].UserName, Message: radarClip(msgs[i].Text, radarSampleRunes)})
		}
		result.TotalQuestions += cluster.Count
		result.Clusters = append(result.Clusters, cluster)
	}
	return result
}

func radarClip(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return strings.TrimSpace(string(r[:max-1])) + "…"
}

// radarCacheKey có cả người gọi vì tin của chính người gọi bị loại khỏi phân tích.
func radarCacheKey(sessionID, actor uuid.UUID, since *time.Time) string {
	scope := "all"
	if since != nil {
		scope = strconv.FormatInt(since.Unix(), 10)
	}
	return fmt.Sprintf("live:question-radar:%s:%s:%s", sessionID, actor, scope)
}

func (s *LiveQuestionRadarService) cacheGet(ctx context.Context, key string) *dto.QuestionRadarDTO {
	if s.redis == nil {
		return nil
	}
	raw, err := s.redis.Get(ctx, key).Bytes()
	if err != nil {
		return nil
	}
	var out dto.QuestionRadarDTO
	if json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return &out
}

func (s *LiveQuestionRadarService) cachePut(ctx context.Context, key string, result *dto.QuestionRadarDTO) {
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

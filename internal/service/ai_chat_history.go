package service

import (
	"context"
	"io"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"

	"study.com/v1/internal/aiharness"
	"study.com/v1/internal/dto"
	grpcclient "study.com/v1/internal/grpc"
	"study.com/v1/internal/grpc/ai"
	"study.com/v1/internal/repository"
)

const (
	aiHistoryLoadTurns   = 20   // lượt gần nhất nạp lại cho harness (bằng mức tối đa harness nhận; DB giữ 40 lượt mỗi phiên)
	aiHistoryTurnRunes   = 2000 // mỗi lượt gửi sang harness tối đa chừng này ký tự
	aiHistoryAnswerRunes = 4000 // câu trả lời lưu tối đa chừng này ký tự
	aiHistoryIOTimeout   = 5 * time.Second
)

// SetChatHistory nối kho lịch sử chat do server giữ (nil = tắt: harness chỉ dùng checkpoint của nó như trước).
func (s *AIAssistantService) SetChatHistory(r repository.AIChatTurnRepositoryInterface) {
	s.history = r
}

// chatHistoryStore: đọc/ghi lịch sử chat theo (user, phiên) dùng chung cho chat chính và hỏi đáp trong phòng live.
type chatHistoryStore struct {
	repo repository.AIChatTurnRepositoryInterface
}

// load trả tối đa aiHistoryLoadTurns lượt gần nhất (cũ -> mới) của đúng user + phiên; lỗi đọc DB chỉ được log.
func (h chatHistoryStore) load(ctx context.Context, userID uuid.UUID, sessionID string) []dto.AIChatTurn {
	if h.repo == nil || sessionID == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, aiHistoryIOTimeout)
	defer cancel()
	rows, err := h.repo.Recent(ctx, userID, sessionID, aiHistoryLoadTurns)
	if err != nil {
		log.Printf("[AI] đọc lịch sử chat: %v", err)
		return nil
	}
	var out []dto.AIChatTurn
	for _, row := range rows {
		out = append(out, dto.AIChatTurn{Role: row.Role, Content: truncateRunes(row.Content, aiHistoryTurnRunes)})
	}
	return out
}

// recordAsync chạy việc ghi lịch sử NGOÀI đường trả lời: event cuối / phản hồi tới người dùng trước, DB ghi sau. Việc ghi dùng
// context riêng có hạn (aiHistoryIOTimeout), không phụ thuộc vòng đời request. Test đổi thành chạy đồng bộ để kiểm tra kết quả.
var recordAsync = func(f func()) { go f() }

// record ghi câu hỏi + câu trả lời cuối của một lượt (chỉ chữ; lượt bị dừng/lỗi không có câu trả lời nên không ghi).
func (h chatHistoryStore) record(userID uuid.UUID, sessionID, question, answer string) {
	answer = strings.TrimSpace(answer)
	if h.repo == nil || sessionID == "" || strings.TrimSpace(question) == "" || answer == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), aiHistoryIOTimeout)
	defer cancel()
	if err := h.repo.AppendExchange(ctx, userID, sessionID, question, truncateRunes(answer, aiHistoryAnswerRunes)); err != nil {
		log.Printf("[AI] ghi lịch sử chat: %v", err)
	}
}

// wrap bọc luồng để ghi lượt khi gặp event cuối. Luồng harness (AIChatRichStream) được giữ nguyên là rich.
func (h chatHistoryStore) wrap(in grpcclient.AIChatStream, userID uuid.UUID, sessionID, question string) grpcclient.AIChatStream {
	if h.repo == nil {
		return in
	}
	rec := &chatStreamRecorder{save: func(answer string) { recordAsync(func() { h.record(userID, sessionID, question, answer) }) }}
	if rich, ok := in.(AIChatRichStream); ok {
		return &recordingRichStream{inner: rich, rec: rec}
	}
	return &recordingStream{inner: in, rec: rec}
}

// loadHistory đặt req.History = các lượt gần nhất của phiên này cho người đang đăng nhập. Harness chỉ dùng khi checkpoint của
// thread trống, nên phiên đang chạy bình thường không bị ảnh hưởng. Lỗi đọc DB không chặn câu hỏi.
func (s *AIAssistantService) loadHistory(ctx context.Context, userID uuid.UUID, req *dto.AIChatRequest) {
	req.History = chatHistoryStore{s.history}.load(ctx, userID, req.SessionID)
}

func (s *AIAssistantService) recordExchange(userID uuid.UUID, sessionID, question, answer string) {
	recordAsync(func() { chatHistoryStore{s.history}.record(userID, sessionID, question, answer) })
}

func (s *AIAssistantService) recordStream(in grpcclient.AIChatStream, userID uuid.UUID, sessionID, question string) grpcclient.AIChatStream {
	return chatHistoryStore{s.history}.wrap(in, userID, sessionID, question)
}

type chatStreamRecorder struct {
	save func(answer string)
	buf  strings.Builder
	done bool
}

func (r *chatStreamRecorder) add(chunk string, final bool) {
	if r.done {
		return
	}
	r.buf.WriteString(chunk)
	if final {
		r.done = true
		r.save(r.buf.String())
	}
}

type recordingStream struct {
	inner grpcclient.AIChatStream
	rec   *chatStreamRecorder
}

func (r *recordingStream) Recv() (*ai.ChatStreamResponse, error) {
	resp, err := r.inner.Recv()
	if err == nil && resp != nil && resp.GetError() == "" {
		r.rec.add(resp.GetChunk(), resp.GetIsFinal())
	}
	return resp, err
}

type recordingRichStream struct {
	inner AIChatRichStream
	rec   *chatStreamRecorder
}

func (r *recordingRichStream) RecvEvent() (*dto.AIChatStreamEvent, error) {
	ev, err := r.inner.RecvEvent()
	if err == nil && ev != nil {
		r.rec.add(ev.Chunk, ev.IsFinal)
	}
	return ev, err
}

func (r *recordingRichStream) Recv() (*ai.ChatStreamResponse, error) {
	for {
		ev, err := r.RecvEvent()
		if err != nil {
			return nil, err
		}
		if ev == nil {
			return nil, io.EOF
		}
		if ev.Chunk == "" && !ev.IsFinal && ev.Thinking != nil {
			continue
		}
		return &ai.ChatStreamResponse{Chunk: ev.Chunk, IsFinal: ev.IsFinal}, nil
	}
}

func harnessHistory(in []dto.AIChatTurn) []aiharness.HistoryTurn {
	if len(in) == 0 {
		return nil
	}
	out := make([]aiharness.HistoryTurn, len(in))
	for i, t := range in {
		out[i] = aiharness.HistoryTurn{Role: t.Role, Content: t.Content}
	}
	return out
}

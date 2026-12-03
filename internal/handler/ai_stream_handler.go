package handler

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"log"

	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/grpc/ai"
	"study.com/v1/internal/service"
)

// sseUnavailable: event lỗi giữa chừng theo contract C2.
var sseUnavailable = []byte(`{"error":"ai_unavailable"}`)

func writeSSE(w *bufio.Writer, payload []byte) error {
	if _, err := w.WriteString("data: "); err != nil {
		return err
	}
	if _, err := w.Write(payload); err != nil {
		return err
	}
	if _, err := w.WriteString("\n\n"); err != nil {
		return err
	}
	return w.Flush()
}

// ChatStream handles POST /api/ai/chat/stream (SSE, mỗi event `data: {"chunk","is_final","thinking"?}`).
//
// Chunk/event ĐẦU được đọc TRƯỚC khi chuyển sang text/event-stream: gRPC/harness chỉ lộ "AI không kết nối được"
// ở lần đọc đầu tiên, nên đọc trước thì AI tắt vẫn trả 503 JSON đúng contract thay vì một luồng SSE 200 rỗng.
// Sau khi đã gửi header 200, lỗi chỉ còn báo được bằng event {"error":"ai_unavailable"}.
func (h *AIHandler) ChatStream(c *fiber.Ctx) error {
	userID, ok := aiUserID(c)
	if !ok {
		return nil
	}
	var req dto.AIChatRequest
	if err := c.BodyParser(&req); err != nil {
		return aiBadBody(c)
	}
	stream, sessionID, cancel, err := h.svc.OpenChatStreamWithRole(userID, h.chatRole(c, userID), req)
	if err != nil {
		return respondAIError(c, err)
	}

	if rich, ok := stream.(service.AIChatRichStream); ok {
		first, err := rich.RecvEvent()
		if err != nil && !errors.Is(err, io.EOF) {
			cancel()
			log.Printf("[AI] chat stream first event: %v", err)
			return respondAIError(c, service.ErrAIUnavailable)
		}
		h.setSSEHeaders(c, sessionID)
		c.Context().SetBodyStreamWriter(func(w *bufio.Writer) {
			defer cancel()
			pumpRichChatStream(w, rich, first, sessionID)
		})
		return nil
	}

	first, err := stream.Recv()
	if err != nil && !errors.Is(err, io.EOF) {
		cancel()
		log.Printf("[AI] chat stream first chunk: %v", err)
		return respondAIError(c, service.ErrAIUnavailable)
	}
	if first != nil && first.GetError() != "" {
		cancel()
		log.Printf("[AI] chat stream first chunk reported: %s", first.GetError())
		return respondAIError(c, service.ErrAIUnavailable)
	}

	h.setSSEHeaders(c, sessionID)
	c.Context().SetBodyStreamWriter(func(w *bufio.Writer) {
		// Writer chạy SAU khi handler return: cancel đóng luồng gRPC khi xong, khi client ngắt (Flush lỗi) hoặc hết giờ.
		defer cancel()
		pumpChatStream(w, stream, first, sessionID)
	})
	return nil
}

func (h *AIHandler) setSSEHeaders(c *fiber.Ctx, sessionID string) {
	c.Set(fiber.HeaderContentType, "text/event-stream; charset=utf-8")
	c.Set(fiber.HeaderCacheControl, "no-cache")
	c.Set(fiber.HeaderConnection, "keep-alive")
	c.Set("X-Accel-Buffering", "no") // nginx không gom buffer, chunk tới trình duyệt ngay
	// Header gửi trước chunk đầu: client biết session_id ngay cả khi luồng đứt trước event cuối.
	c.Set("X-AI-Session-Id", sessionID)
}

func pumpRichChatStream(w *bufio.Writer, stream service.AIChatRichStream, ev *dto.AIChatStreamEvent, sessionID string) {
	for {
		if ev == nil {
			payload, _ := json.Marshal(dto.AIChatStreamEvent{IsFinal: true, SessionID: sessionID})
			_ = writeSSE(w, payload)
			return
		}
		out := *ev
		if out.IsFinal {
			out.SessionID = sessionID
		}
		payload, _ := json.Marshal(out)
		if err := writeSSE(w, payload); err != nil || out.IsFinal {
			return
		}
		next, err := stream.RecvEvent()
		switch {
		case errors.Is(err, io.EOF):
			ev = nil
		case err != nil:
			log.Printf("[AI] chat stream recv event: %v", err)
			_ = writeSSE(w, sseUnavailable)
			return
		default:
			ev = next
		}
	}
}

// pumpChatStream chép từng chunk ra SSE tới khi gặp is_final, EOF, lỗi AI hoặc client ngắt.
func pumpChatStream(w *bufio.Writer, stream interface {
	Recv() (*ai.ChatStreamResponse, error)
}, ev *ai.ChatStreamResponse, sessionID string) {
	for {
		if ev == nil {
			// AI đóng luồng mà không gửi chunk cuối: vẫn báo kết thúc để client thôi chờ.
			payload, _ := json.Marshal(dto.AIChatStreamEvent{IsFinal: true, SessionID: sessionID})
			_ = writeSSE(w, payload)
			return
		}
		if ev.GetError() != "" {
			log.Printf("[AI] chat stream reported: %s", ev.GetError())
			_ = writeSSE(w, sseUnavailable)
			return
		}
		out := dto.AIChatStreamEvent{Chunk: ev.GetChunk(), IsFinal: ev.GetIsFinal()}
		if out.IsFinal {
			out.SessionID = sessionID
		}
		payload, _ := json.Marshal(out)
		if err := writeSSE(w, payload); err != nil || ev.GetIsFinal() {
			return
		}
		next, err := stream.Recv()
		switch {
		case errors.Is(err, io.EOF):
			ev = nil
		case err != nil:
			log.Printf("[AI] chat stream recv: %v", err)
			_ = writeSSE(w, sseUnavailable)
			return
		default:
			ev = next
		}
	}
}

package grpc

import (
	"context"
	"fmt"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"study.com/v1/internal/grpc/ai"
)

// AIChatStream là phần của luồng ChatStream mà backend dùng (chỉ đọc chunk). Tách interface để tầng
// service và test giả lập luồng mà không cần grpc.ServerStreamingClient thật.
type AIChatStream interface {
	Recv() (*ai.ChatStreamResponse, error)
}

// AIClient gọi ai.AIService (repo 40-Study/AI, proto/ai_service.proto; code sinh ở internal/grpc/ai).
//
// grpc.NewClient KHÔNG quay số ngay: kết nối mở ở RPC đầu tiên và tự kết nối lại (backoff) khi service AI
// khởi động lại, nên backend vẫn boot bình thường lúc AI chưa chạy. Mỗi RPC lỗi Unavailable/DeadlineExceeded
// trong lúc đó; tầng service đổi thành ai_unavailable (503). Timeout đặt theo từng lời gọi ở tầng service.
type AIClient struct {
	conn   *grpc.ClientConn
	client ai.AIServiceClient
}

// NewAIClient tạo client lười tới addr (host:port). Chỉ lỗi khi addr sai cú pháp, không lỗi khi AI tắt.
func NewAIClient(addr string) (*AIClient, error) {
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, fmt.Errorf("failed to create ai service client: %w", err)
	}
	return &AIClient{conn: conn, client: ai.NewAIServiceClient(conn)}, nil
}

// Close đóng kết nối gRPC.
func (c *AIClient) Close() error {
	return c.conn.Close()
}

func (c *AIClient) Health(ctx context.Context) (*ai.HealthResponse, error) {
	return c.client.Health(ctx, &ai.HealthRequest{})
}

func (c *AIClient) Chat(ctx context.Context, req *ai.ChatRequest) (*ai.ChatResponse, error) {
	return c.client.Chat(ctx, req)
}

// ChatStream mở luồng server-streaming; ctx quyết định thời gian sống của luồng (huỷ ctx = đóng luồng).
func (c *AIClient) ChatStream(ctx context.Context, req *ai.ChatRequest) (AIChatStream, error) {
	return c.client.ChatStream(ctx, req)
}

func (c *AIClient) GenerateQuiz(ctx context.Context, req *ai.GenerateQuizRequest) (*ai.GenerateQuizResponse, error) {
	return c.client.GenerateQuiz(ctx, req)
}

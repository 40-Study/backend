// Package aiharness là client của Unified AI Agent Harness (repo AI/, ai_harness/server).
//
// Mọi lời gọi đi qua feature flag: AI_HARNESS_ENABLED=true và tên flow nằm trong AI_HARNESS_FLOWS ("*" = tất cả).
// Tắt cờ (mặc định) thì ForFlow trả nil và các service giữ nguyên đường cũ. Body được ký HMAC-SHA256
// (AI_HARNESS_SHARED_SECRET) trên "<unix_ts>.<sha256_hex(body)>"; harness từ chối request không có chữ ký hợp lệ,
// nên RequestContext + dữ liệu Go đã kiểm quyền gửi kèm là nguồn sự thật duy nhất về quyền truy cập.
package aiharness

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/spf13/viper"
)

// ErrFlowFailed: harness chạy xong nhưng không ra kết quả dùng được (422) — người gọi phải fallback.
var ErrFlowFailed = errors.New("ai harness flow failed")

type Config struct {
	Enabled bool
	URL     string
	Secret  string
	Flows   map[string]bool
	Timeout time.Duration
}

func setting(key string) string {
	if v := strings.TrimSpace(viper.GetString(key)); v != "" {
		return v
	}
	return strings.TrimSpace(os.Getenv(key))
}

// ConfigFromEnv đọc cấu hình từ viper (.env đã nạp bởi config.LoadConfig) hoặc biến môi trường.
func ConfigFromEnv() Config {
	enabled, _ := strconv.ParseBool(setting("AI_HARNESS_ENABLED"))
	flows := map[string]bool{}
	for _, f := range strings.Split(setting("AI_HARNESS_FLOWS"), ",") {
		if f = strings.TrimSpace(f); f != "" {
			flows[f] = true
		}
	}
	timeout := 240 * time.Second
	if v, err := strconv.Atoi(setting("AI_HARNESS_TIMEOUT_SECONDS")); err == nil && v > 0 {
		timeout = time.Duration(v) * time.Second
	}
	return Config{Enabled: enabled, URL: strings.TrimRight(setting("AI_HARNESS_URL"), "/"), Secret: setting("AI_HARNESS_SHARED_SECRET"), Flows: flows, Timeout: timeout}
}

func (c Config) FlowEnabled(flow string) bool {
	return c.Enabled && c.URL != "" && c.Secret != "" && (c.Flows["*"] || c.Flows[flow])
}

type Client struct {
	cfg  Config
	http *http.Client
}

func New(cfg Config) *Client {
	return &Client{cfg: cfg, http: &http.Client{Timeout: cfg.Timeout}}
}

var (
	defaultMu     sync.RWMutex
	defaultLoaded bool
	defaultClient *Client
)

// ForFlow trả client mặc định nếu flow đang bật, ngược lại nil (đường cũ). Cấu hình đọc một lần, lần gọi đầu.
func ForFlow(flow string) *Client {
	defaultMu.RLock()
	c, loaded := defaultClient, defaultLoaded
	defaultMu.RUnlock()
	if !loaded {
		SetDefault(ConfigFromEnv())
		defaultMu.RLock()
		c = defaultClient
		defaultMu.RUnlock()
	}
	if c == nil || !c.cfg.FlowEnabled(flow) {
		return nil
	}
	return c
}

// SetDefault thay client dùng chung (test, hoặc khi muốn nạp lại cấu hình). Trả hàm khôi phục giá trị cũ.
func SetDefault(cfg Config) (restore func()) {
	defaultMu.Lock()
	prev, prevLoaded := defaultClient, defaultLoaded
	defaultClient, defaultLoaded = New(cfg), true
	defaultMu.Unlock()
	return func() {
		defaultMu.Lock()
		defaultClient, defaultLoaded = prev, prevLoaded
		defaultMu.Unlock()
	}
}

// RequestContext: danh tính + quyền đã xác thực ở Go. Harness không bao giờ tin tham số do model sinh ra hơn cái này.
type RequestContext struct {
	UserID            string   `json:"user_id"`
	ActiveRole        string   `json:"active_role"` // STUDENT | TEACHER | PARENT | ADMIN | SYSTEM
	OrgID             *string  `json:"org_id,omitempty"`
	ScopedPermissions []string `json:"scoped_permissions"`
}

// Event: một sự kiện timeline (ai.thinking, ai.tool_start, ai.tool_end, ai.todo, ai.ask_user, ai.done, ai.error).
type Event struct {
	Type     string                 `json:"type"`
	RunID    string                 `json:"run_id"`
	Sequence int                    `json:"sequence"`
	Data     map[string]interface{} `json:"data"`
}

type flowBody struct {
	ThreadID         string         `json:"thread_id,omitempty"`
	RunID            string         `json:"run_id,omitempty"`
	RequestContext   RequestContext `json:"request_context"`
	Payload          interface{}    `json:"payload"`
	ReasoningProfile string         `json:"reasoning_profile,omitempty"` // FAST | AUTO | ...; trống = harness tự chọn (AUTO)
	Stream           bool           `json:"stream"`
}

type RunBody struct {
	Agent          string            `json:"agent,omitempty"`
	ThreadID       string            `json:"thread_id"`
	RunID          string            `json:"run_id,omitempty"`
	Message        string            `json:"message"`
	RequestContext RequestContext    `json:"request_context"`
	Bundle         map[string]any    `json:"bundle,omitempty"`
	RuntimeInputs  map[string]string `json:"runtime_inputs,omitempty"`
	// History: lượt gần nhất do client giữ; harness chỉ nạp khi thread chưa có tin nhắn nào.
	History []HistoryTurn `json:"history,omitempty"`
	Stream  bool          `json:"stream"`
}

type HistoryTurn struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type RunOutcome struct {
	RunID    string                 `json:"run_id"`
	ThreadID string                 `json:"thread_id"`
	Status   string                 `json:"status"` // completed | awaiting_user | cancelled | fallback
	Answer   string                 `json:"answer"`
	Question map[string]interface{} `json:"question,omitempty"`
	Outputs  map[string]interface{} `json:"outputs,omitempty"`
}

// Sign trả (timestamp, signature) cho body — dùng chung với harness (ai_harness/security/signing.py).
func Sign(secret string, body []byte, ts time.Time) (string, string) {
	t := strconv.FormatInt(ts.Unix(), 10)
	sum := sha256.Sum256(body)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(t + "." + hex.EncodeToString(sum[:])))
	return t, hex.EncodeToString(mac.Sum(nil))
}

func (c *Client) post(ctx context.Context, path string, body interface{}, stream bool) (*http.Response, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.URL+path, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	ts, sig := Sign(c.cfg.Secret, raw, time.Now())
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Harness-Timestamp", ts)
	req.Header.Set("X-Harness-Signature", sig)
	if stream {
		req.Header.Set("Accept", "text/event-stream")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode == http.StatusUnprocessableEntity {
		res.Body.Close()
		return nil, ErrFlowFailed
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, fmt.Errorf("ai harness http %d", res.StatusCode)
	}
	return res, nil
}

func decode(res *http.Response, out interface{}) error {
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 4<<20+1))
	if err != nil || len(raw) > 4<<20 {
		return fmt.Errorf("ai harness response too large or unreadable")
	}
	return json.Unmarshal(raw, out)
}

// Flow gọi /v1/flows/<name> (JSON) và giải mã kết quả vào out.
func (c *Client) Flow(ctx context.Context, name string, rc RequestContext, payload interface{}, out interface{}) error {
	res, err := c.post(ctx, "/v1/flows/"+name, flowBody{RequestContext: rc, Payload: payload}, false)
	if err != nil {
		return err
	}
	return decode(res, out)
}

// FlowWithProfile như Flow nhưng chọn reasoning profile (vd "FAST" cho tóm tắt chương); harness không tự đặt FAST.
func (c *Client) FlowWithProfile(ctx context.Context, name, profile string, rc RequestContext, payload interface{}, out interface{}) error {
	res, err := c.post(ctx, "/v1/flows/"+name, flowBody{RequestContext: rc, Payload: payload, ReasoningProfile: profile}, false)
	if err != nil {
		return err
	}
	return decode(res, out)
}

// FlowStream gọi flow ở chế độ SSE: onEvent nhận từng sự kiện timeline, kết quả cuối giải mã vào out.
func (c *Client) FlowStream(ctx context.Context, name, threadID, runID string, rc RequestContext, payload interface{}, onEvent func(Event), out interface{}) error {
	res, err := c.post(ctx, "/v1/flows/"+name, flowBody{ThreadID: threadID, RunID: runID, RequestContext: rc, Payload: payload, Stream: true}, true)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	return readSSE(res.Body, onEvent, out)
}

// Run gọi agent hội thoại (/v1/runs, JSON).
func (c *Client) Run(ctx context.Context, body RunBody) (*RunOutcome, error) {
	body.Stream = false
	res, err := c.post(ctx, "/v1/runs", body, false)
	if err != nil {
		return nil, err
	}
	var out RunOutcome
	if err := decode(res, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RunStream gọi agent hội thoại ở chế độ SSE (/v1/runs, stream=true): onEvent nhận từng sự kiện timeline
// (ai.thinking, ai.tool_start, ai.tool_end, ai.todo, ai.ask_user, ai.done), kết quả cuối giải mã vào RunOutcome.
func (c *Client) RunStream(ctx context.Context, body RunBody, onEvent func(Event)) (*RunOutcome, error) {
	body.Stream = true
	res, err := c.post(ctx, "/v1/runs", body, true)
	if err != nil {
		return nil, err
	}
	var out RunOutcome
	if !strings.Contains(strings.ToLower(res.Header.Get("Content-Type")), "text/event-stream") {
		if err := decode(res, &out); err != nil {
			return nil, err
		}
		return &out, nil
	}
	defer res.Body.Close()
	if err := readSSE(res.Body, onEvent, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Healthy kiểm tra GET /healthz của AI harness server.
func (c *Client) Healthy(ctx context.Context) bool {
	if c == nil || c.cfg.URL == "" {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.URL+"/healthz", nil)
	if err != nil {
		return false
	}
	res, err := c.http.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	return res.StatusCode == http.StatusOK
}

// Stop yêu cầu dừng một run (nút Stop của người dùng). Agent con dùng chung stop key với run gốc.
func (c *Client) Stop(ctx context.Context, runID string) error {
	res, err := c.post(ctx, "/v1/runs/"+runID+"/stop", struct{}{}, false)
	if err != nil {
		return err
	}
	res.Body.Close()
	return nil
}

func readSSE(r io.Reader, onEvent func(Event), out interface{}) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 4<<20)
	var eventType string
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			eventType = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			data := []byte(strings.TrimPrefix(line, "data: "))
			if eventType == "ai.result" {
				var final struct {
					OK     bool            `json:"ok"`
					Result json.RawMessage `json:"result"`
				}
				if err := json.Unmarshal(data, &final); err != nil {
					return err
				}
				if !final.OK {
					return ErrFlowFailed
				}
				return json.Unmarshal(final.Result, out)
			}
			if onEvent != nil {
				var ev Event
				if json.Unmarshal(data, &ev) == nil {
					onEvent(ev)
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return fmt.Errorf("ai harness stream ended without result")
}

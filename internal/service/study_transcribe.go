package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func (s *StudyAssistService) Transcribe(ctx context.Context, file io.Reader) ([]StudySegment, error) {
	target, err := url.Parse(strings.TrimRight(s.llm.cfg.StudySTTURL, "/"))
	if err != nil || target.Host == "" || target.User != nil || target.RawQuery != "" || (target.Scheme != "http" && target.Scheme != "https") {
		return nil, ErrAIUnavailable
	}
	var body bytes.Buffer
	data, err := io.ReadAll(io.LimitReader(file, (3<<20)+1))
	if err != nil || len(data) == 0 || len(data) > 3<<20 {
		return nil, aiInvalid("Mỗi đoạn âm thanh tối đa 3 MB.")
	}
	cacheKey := fmt.Sprintf("study:stt:v1:%x", sha256.Sum256(data))
	if s.rdb != nil {
		if raw, e := s.rdb.Get(ctx, cacheKey).Bytes(); e == nil {
			var cached []StudySegment
			if json.Unmarshal(raw, &cached) == nil {
				return cached, nil
			}
		}
	}
	writer := multipart.NewWriter(&body)
	part, _ := writer.CreateFormFile("audio", "lesson.media")
	if _, err = part.Write(data); err != nil {
		return nil, ErrAIUnavailable
	}
	writer.Close()
	ctx, cancel := context.WithTimeout(ctx, 310*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String()+"/transcribe", &body)
	if err != nil {
		return nil, ErrAIUnavailable
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if s.llm.cfg.StudySTTToken != "" {
		req.Header.Set("Authorization", "Bearer "+s.llm.cfg.StudySTTToken)
	}
	client := &http.Client{Timeout: 310 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return nil, ErrAIUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, ErrAIUnavailable
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if err != nil {
		return nil, ErrAIUnavailable
	}
	var out struct {
		Segments []StudySegment `json:"segments"`
	}
	if json.Unmarshal(raw, &out) != nil {
		return nil, ErrAIUnavailable
	}
	if s.rdb != nil {
		cached, _ := json.Marshal(out.Segments)
		_ = s.rdb.Set(ctx, cacheKey, cached, 24*time.Hour).Err()
	}
	return out.Segments, nil
}

package service

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

const (
	// recordingImportTimeout: một lần lưu tối đa; recordingImportStaleAfter: "pending" lâu hơn thế (quá thời gian của job,
	// cộng vài phút để job vừa hết giờ kịp tự ghi kết quả) là lần chạy đã chết.
	recordingImportTimeout    = 2 * time.Hour
	recordingImportStaleAfter = recordingImportTimeout + 10*time.Minute
	recordingImportErrMaxRune = 200
	recordingCleanupTimeout   = 30 * time.Second
)

// Lý do lỗi lưu ở import_error và trả cho người quản trị phiên: ngắn, không chứa URL, host hay IP (chi tiết chỉ ở log).
const (
	importReasonTooLarge    = "Tệp quá dung lượng cho phép."
	importReasonNotVideo    = "Link không trỏ tới tệp video MP4."
	importReasonHostDenied  = "Link chuyển hướng tới host không được phép."
	importReasonUnreachable = "Link không truy cập được."
	importReasonStorage     = "Không lưu được về hệ thống."
	// importReasonTimedOut: quá giờ, máy chủ dừng giữa chừng, hoặc lần lưu bị bỏ dở (pending quá hạn).
	importReasonTimedOut = "Quá thời gian lưu, hãy thử lại."
	importReasonUnknown  = "Lỗi không xác định khi lưu về hệ thống. Hãy thử lại."
)

var (
	errRecordingTooLarge = errors.New("file vượt giới hạn kích thước")
	errRecordingNotVideo = errors.New("không phải tệp video MP4")
	errRecordingStorage  = errors.New("ghi MinIO thất bại")
)

// importFailure: lỗi kèm lý do an toàn để lưu; err đầy đủ chỉ vào log.
type importFailure struct {
	reason string
	err    error
}

func (f *importFailure) Error() string { return f.err.Error() }
func (f *importFailure) Unwrap() error { return f.err }

func failImport(reason string, err error) error { return &importFailure{reason: reason, err: err} }

// importReason chọn lý do an toàn cho một lỗi; lỗi chưa phân loại (mạng, DNS, chặn địa chỉ nội bộ) là "không truy cập
// được" để không lộ gì về hạ tầng.
func importReason(err error) string {
	var f *importFailure
	switch {
	case errors.As(err, &f):
		return f.reason
	case errors.Is(err, errRecordingRedirectRejected):
		return importReasonHostDenied
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return importReasonTimedOut
	}
	return importReasonUnreachable
}

// clipRunes cắt theo ký tự (không cắt giữa một ký tự UTF-8 nhiều byte, Postgres sẽ từ chối).
func clipRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}

// runImport tải source_url và stream thẳng vào MinIO (không đệm cả file). Thành công: ghi file_key, giữ source_url.
// Thất bại (kể cả panic hay máy chủ dừng): import_status failed + lý do ngắn, dọn object dở.
func (s *LivestreamRecordingService) runImport(recID uuid.UUID, src, key string, claimedAt time.Time) {
	ctx, cancel := context.WithTimeout(s.external.baseCtx, recordingImportTimeout)
	defer cancel()
	uploadStarted, finished := false, false
	finish := func(err error) {
		finished = true
		updates := map[string]interface{}{"import_status": model.RecordingImportDone, "file_key": key, "import_error": nil}
		if err != nil {
			log.Printf("[RECORDING] sao bản ghi %s về MinIO thất bại: %v", recID, err)
			updates = map[string]interface{}{"import_status": model.RecordingImportFailed,
				"import_error": clipRunes(importReason(err), recordingImportErrMaxRune)}
			if uploadStarted {
				s.cleanupImport(key)
			}
		}
		// Context mới: ctx có thể đã huỷ (quá giờ, máy chủ dừng) mà kết quả vẫn phải được ghi.
		fctx, fcancel := context.WithTimeout(context.Background(), recordingCleanupTimeout)
		defer fcancel()
		if ferr := s.external.store.FinishImport(fctx, recID, claimedAt, updates); ferr != nil {
			log.Printf("[RECORDING] lưu kết quả sao bản ghi %s thất bại: %v", recID, ferr)
		}
	}
	defer func() {
		if r := recover(); r != nil {
			if finished {
				// Panic nằm trong chính finish (dọn/ghi kết quả): gọi lại sẽ panic lần nữa ngoài recover và làm sập
				// tiến trình. Chỉ ghi log; lần lưu còn pending sẽ được quét sang failed khi quá hạn.
				log.Printf("[RECORDING] panic khi ghi kết quả lưu bản ghi %s: %v", recID, r)
				return
			}
			finish(failImport(importReasonUnknown, fmt.Errorf("panic: %v", r)))
		}
	}()
	finish(s.copyToStorage(ctx, src, key, &uploadStarted))
}

// cleanupImport xoá object và multipart dở bằng context mới, ngắn (context của lần sao có thể đã huỷ).
func (s *LivestreamRecordingService) cleanupImport(key string) {
	ctx, cancel := context.WithTimeout(context.Background(), recordingCleanupTimeout)
	defer cancel()
	if err := s.external.uploader.CleanupObject(ctx, s.bucket, key); err != nil {
		log.Printf("[RECORDING] dọn object dở %s thất bại: %v", key, err)
	}
}

// copyToStorage: chỉ nhận video (Content-Type video/* hoặc application/octet-stream, và hộp `ftyp` của MP4 ở byte
// 4..8) trước khi ghi gì vào MinIO, để một trang HTML/đăng nhập trả 200 không thay mất link phát được.
func (s *LivestreamRecordingService) copyToStorage(ctx context.Context, src, key string, uploadStarted *bool) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
	if err != nil {
		return err
	}
	resp, err := s.external.client.Do(req)
	if err != nil {
		return err // importReason phân loại: chuyển hướng bị chặn, quá giờ, còn lại là không truy cập được
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return failImport(fmt.Sprintf("%s (HTTP %d)", strings.TrimSuffix(importReasonUnreachable, "."), resp.StatusCode),
			fmt.Errorf("link gốc trả HTTP %d", resp.StatusCode))
	}
	if !videoContentType(resp.Header.Get("Content-Type")) {
		return failImport(importReasonNotVideo, fmt.Errorf("%w: Content-Type %q", errRecordingNotVideo, resp.Header.Get("Content-Type")))
	}
	if resp.ContentLength > s.external.maxBytes {
		return failImport(importReasonTooLarge, fmt.Errorf("%w (%d > %d byte)", errRecordingTooLarge, resp.ContentLength, s.external.maxBytes))
	}
	br := bufio.NewReaderSize(resp.Body, 64<<10)
	head, err := br.Peek(12)
	if err != nil || !bytes.Equal(head[4:8], []byte("ftyp")) {
		return failImport(importReasonNotVideo, fmt.Errorf("%w: thiếu hộp ftyp (%v)", errRecordingNotVideo, err))
	}
	body := &cappedReader{r: br, left: s.external.maxBytes}
	*uploadStarted = true
	if err := s.external.uploader.PutStream(ctx, s.bucket, key, body, resp.ContentLength, "video/mp4"); err != nil {
		switch {
		case body.exceeded:
			return failImport(importReasonTooLarge, fmt.Errorf("%w (> %d byte)", errRecordingTooLarge, s.external.maxBytes))
		case ctx.Err() != nil:
			return fmt.Errorf("%w: %v", ctx.Err(), err)
		case body.readErr != nil:
			return fmt.Errorf("đọc link gốc: %w", body.readErr) // nguồn đứt giữa chừng: không truy cập được
		}
		return failImport(importReasonStorage, fmt.Errorf("%w: %v", errRecordingStorage, err))
	}
	return nil
}

// videoContentType: video/* hoặc application/octet-stream (nhiều CDN trả kiểu chung cho file MP4).
func videoContentType(ct string) bool {
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return false
	}
	return strings.HasPrefix(mt, "video/") || mt == "application/octet-stream"
}

// cappedReader trả lỗi ngay khi đọc quá left byte, để upload bị huỷ thay vì ghi một file vượt giới hạn. readErr: lỗi
// đọc từ nguồn (khác EOF), để phân biệt nguồn đứt với MinIO lỗi.
type cappedReader struct {
	r        io.Reader
	left     int64
	exceeded bool
	readErr  error
}

func (c *cappedReader) Read(p []byte) (int, error) {
	if c.left <= 0 {
		// Còn dữ liệu sau giới hạn là vượt; hết đúng ở giới hạn thì EOF bình thường.
		var one [1]byte
		n, err := c.r.Read(one[:])
		if n > 0 {
			c.exceeded = true
			return 0, errRecordingTooLarge
		}
		return 0, c.note(err)
	}
	if int64(len(p)) > c.left {
		p = p[:c.left]
	}
	n, err := c.r.Read(p)
	c.left -= int64(n)
	return n, c.note(err)
}

func (c *cappedReader) note(err error) error {
	if err != nil && err != io.EOF {
		c.readErr = err
	}
	return err
}

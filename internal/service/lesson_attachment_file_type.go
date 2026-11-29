package service

import (
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"study.com/v1/internal/apperr"
)

// LessonAttachmentMaxBytes: Fiber đang chạy BodyLimit mặc định 4 MiB (fiber_config.go không đặt), nên
// file lớn hơn đã bị chặn 413 trước khi tới handler; hằng số này giữ cùng mốc để lỗi nói rõ giới hạn
// thay vì để tầng dưới báo chung chung. Muốn nâng thì nâng cả BodyLimit.
const LessonAttachmentMaxBytes int64 = 4 << 20

// LessonAttachmentURLTTL: hạn của presigned GET. Ngắn để link bị chia sẻ ra ngoài nhanh chết; client
// cần tải lại thì gọi lại GET danh sách để lấy link mới.
const LessonAttachmentURLTTL = 15 * time.Minute

// attachmentFileType: mime trả cho client + tiền tố MIME mà http.DetectContentType phải sniff ra.
// Cùng cách upload_service.go (H-12): không tin Content-Type client gửi, kiểm bằng magic bytes.
// docx/xlsx/pptx là gói zip nên sniff ra application/zip; định dạng Office cũ (.doc/.ppt, OLE) sniff
// ra application/octet-stream, không phân biệt được với file thực thi nên KHÔNG nhận.
type attachmentFileType struct {
	mime        string
	sniffPrefix string
}

// lessonAttachmentTypes: whitelist theo phần mở rộng (khoá cũng là giá trị lưu ở cột file_type).
// Không có html/svg: bucket trả nội dung theo content-type nên đó là đường stored-XSS.
var lessonAttachmentTypes = map[string]attachmentFileType{
	"pdf":  {mime: "application/pdf", sniffPrefix: "application/pdf"},
	"docx": {mime: "application/vnd.openxmlformats-officedocument.wordprocessingml.document", sniffPrefix: "application/zip"},
	"xlsx": {mime: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", sniffPrefix: "application/zip"},
	"pptx": {mime: "application/vnd.openxmlformats-officedocument.presentationml.presentation", sniffPrefix: "application/zip"},
	"zip":  {mime: "application/zip", sniffPrefix: "application/zip"},
	"txt":  {mime: "text/plain", sniffPrefix: "text/plain"},
	"png":  {mime: "image/png", sniffPrefix: "image/png"},
	"jpg":  {mime: "image/jpeg", sniffPrefix: "image/jpeg"},
	"jpeg": {mime: "image/jpeg", sniffPrefix: "image/jpeg"},
}

// ErrAttachmentTypeNotAllowed / ErrAttachmentTooLarge: lỗi đầu vào có mã ổn định cho mobile.
var (
	ErrAttachmentTypeNotAllowed = apperr.BadRequestCode("ATTACHMENT_TYPE_NOT_ALLOWED",
		"Chỉ nhận PDF, Word/Excel/PowerPoint (docx, xlsx, pptx), zip, txt, png, jpg.")
	ErrAttachmentTooLarge = &apperr.KnownError{Status: http.StatusRequestEntityTooLarge,
		Code: "ATTACHMENT_TOO_LARGE", Message: "Tệp đính kèm tối đa 4 MB."}
	ErrAttachmentFileRequired = apperr.BadRequestCode("ATTACHMENT_FILE_REQUIRED", "Thiếu tệp (trường multipart 'file').")
)

// resolveAttachmentType trả khoá loại file (lưu DB) khi phần mở rộng có trong whitelist VÀ nội dung
// sniff khớp; đuôi .pdf mà ruột là HTML vẫn bị từ chối.
func resolveAttachmentType(fileName, sniffed string) (string, error) {
	key := strings.ToLower(strings.TrimPrefix(filepath.Ext(fileName), "."))
	t, ok := lessonAttachmentTypes[key]
	if !ok || !strings.HasPrefix(strings.ToLower(sniffed), t.sniffPrefix) {
		return "", ErrAttachmentTypeNotAllowed
	}
	return key, nil
}

// attachmentMime: mime trả về từ khoá đã lưu; khoá lạ (dữ liệu cũ ngoài whitelist) thì octet-stream.
func attachmentMime(fileType *string) string {
	if fileType != nil {
		if t, ok := lessonAttachmentTypes[*fileType]; ok {
			return t.mime
		}
	}
	return "application/octet-stream"
}

package service

import (
	"strings"

	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
)

// maxWhiteboardSnapshotFiles: số ảnh tối đa một snapshot được giữ. Ảnh chỉ là URL nên giới hạn này chặn việc nhồi
// hàng nghìn mục vào JSON mà mọi người xem sẽ tải về, không phải giới hạn dung lượng.
const maxWhiteboardSnapshotFiles = 200

// Thông điệp tiếng Việt vì web hiển thị nguyên văn lỗi 4xx lên toast.
var (
	ErrWhiteboardTooManyFiles = apperr.BadRequestCode("WHITEBOARD_TOO_MANY_FILES", "bảng trắng có quá nhiều ảnh (tối đa 200)")
	ErrWhiteboardInvalidFile  = apperr.BadRequestCode("WHITEBOARD_INVALID_FILE", "ảnh trên bảng trắng không hợp lệ (chỉ nhận ảnh đã tải lên hệ thống)")
)

// SetFilesURLPrefix: tiền tố URL file do hệ thống upload (MINIO_PUBLIC_ENDPOINT). Chưa đặt thì mọi ảnh bị từ chối
// (đóng an toàn): snapshot được trình duyệt của mọi người xem tải URL trong đó, nên không nhận URL ngoài hệ thống.
func (s *WhiteboardService) SetFilesURLPrefix(prefix string) {
	s.filesURLPrefix = strings.TrimRight(strings.TrimSpace(prefix), "/")
}

// validateSnapshotFiles: tối đa 200 mục, mimeType phải là image/*, dataURL phải nằm dưới tiền tố upload của hệ thống.
func (s *WhiteboardService) validateSnapshotFiles(files map[string]dto.WhiteboardFileDTO) error {
	if len(files) > maxWhiteboardSnapshotFiles {
		return ErrWhiteboardTooManyFiles
	}
	for _, f := range files {
		if !strings.HasPrefix(strings.ToLower(f.MimeType), "image/") {
			return ErrWhiteboardInvalidFile
		}
		if s.filesURLPrefix == "" || !strings.HasPrefix(f.DataURL, s.filesURLPrefix+"/") {
			return ErrWhiteboardInvalidFile
		}
	}
	return nil
}

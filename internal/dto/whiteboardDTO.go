package dto

import "github.com/google/uuid"

type WhiteboardSnapshotDTO struct {
	SessionID string `json:"session_id" validate:"required,uuid"`
	Elements  any    `json:"elements"`
	AppState  any    `json:"app_state"`
	// Files: map fileId -> {id, mimeType, created, dataURL}. dataURL là URL ảnh đã upload (không nhúng base64) để
	// người vào sau và tải lại trang vẫn thấy ảnh đã chèn. Service kiểm số lượng, mimeType và nguồn URL trước khi lưu.
	Files   map[string]WhiteboardFileDTO `json:"files"`
	Version int                          `json:"version"`
}

// WhiteboardFileDTO: một ảnh của bảng trắng (cùng dạng BinaryFileData của Excalidraw).
type WhiteboardFileDTO struct {
	ID       string `json:"id"`
	MimeType string `json:"mimeType"`
	Created  int64  `json:"created"`
	DataURL  string `json:"dataURL"`
}

type WhiteboardSnapshotResponseDTO struct {
	ID        uuid.UUID `json:"id"`
	SessionID uuid.UUID `json:"session_id"`
	Elements  any       `json:"elements"`
	AppState  any       `json:"app_state"`
	Files     any       `json:"files"`
	Version   int       `json:"version"`
	SavedAt   string    `json:"saved_at"`
}

type WhiteboardEventDTO struct {
	Type    string `json:"type" validate:"required"`
	Action  string `json:"action" validate:"required"`
	Payload string `json:"payload"`
}

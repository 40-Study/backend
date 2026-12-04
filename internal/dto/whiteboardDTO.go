package dto

import "github.com/google/uuid"

type WhiteboardSnapshotDTO struct {
	SessionID string `json:"session_id" validate:"required,uuid"`
	Elements  any    `json:"elements"`
	AppState  any    `json:"app_state"`
	// Files: ảnh chèn vào bảng (map fileId -> {id, mimeType, dataURL, created}). dataURL là URL ảnh đã
	// tải lên qua POST /api/upload, KHÔNG phải base64 — service lọc bỏ mục không hợp lệ trước khi lưu.
	Files   any `json:"files"`
	Version int `json:"version"`
}

type WhiteboardSnapshotResponseDTO struct {
	ID        uuid.UUID                    `json:"id"`
	SessionID uuid.UUID                    `json:"session_id"`
	Elements  any                          `json:"elements"`
	AppState  any                          `json:"app_state"`
	Files     map[string]WhiteboardFileDTO `json:"files"`
	Version   int                          `json:"version"`
	SavedAt   string                       `json:"saved_at"`
}

// WhiteboardFileDTO: một ảnh trong bảng vẽ, cùng dạng BinaryFileData của Excalidraw nhưng dataURL là URL http(s).
type WhiteboardFileDTO struct {
	ID       string `json:"id"`
	MimeType string `json:"mimeType"`
	DataURL  string `json:"dataURL"`
	Created  int64  `json:"created,omitempty"`
}

type WhiteboardEventDTO struct {
	Type    string `json:"type" validate:"required"`
	Action  string `json:"action" validate:"required"`
	Payload string `json:"payload"`
}

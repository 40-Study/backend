package dto

import "time"

// CreateRoomDTO - payload to create a new LiveKit room
type CreateRoomDTO struct {
	RoomName        string `json:"room_name" validate:"required"`
	EmptyTimeout    uint32 `json:"empty_timeout"`    // seconds before auto-delete when empty (default 0 = server default)
	MaxParticipants uint32 `json:"max_participants"` // 0 = unlimited
	Metadata        string `json:"metadata"`
}

// JoinTokenDTO - payload to generate a participant join token
type JoinTokenDTO struct {
	Identity          string   `json:"identity" validate:"required"` // unique participant ID
	Name              string   `json:"name"`                         // display name
	CanPublish        *bool    `json:"can_publish"`
	CanPublishSources []string `json:"can_publish_sources,omitempty"`
	CanSubscribe      *bool    `json:"can_subscribe"`
	CanPublishData    *bool    `json:"can_publish_data"`
	IsHost            bool     `json:"is_host"` // grants room admin permissions
	// ValidFor: thời hạn token; 0 = mặc định 4 giờ. Buổi có lịch truyền thời gian còn tới mốc đóng phòng để token cũ
	// không dùng được (không tạo lại được phòng) sau khi buổi đã đóng.
	ValidFor time.Duration `json:"-"`
	// Attributes: thuộc tính participant ký vào token (vd role=teacher|student cho note-taker đọc).
	Attributes map[string]string `json:"attributes,omitempty"`
}

// UpdateParticipantDTO - payload to update participant permissions/metadata
type UpdateParticipantDTO struct {
	Metadata     string `json:"metadata"`
	CanPublish   *bool  `json:"can_publish"`
	CanSubscribe *bool  `json:"can_subscribe"`
	// CanPublishData (D3, issue #58 review vòng 2): trước đây bị HARDCODE true trong
	// LivekitService.UpdateParticipant nên không có cách nào tắt data-channel qua API này — khoá
	// bảng trắng chỉ chặn được ở tầng lưu trữ (SaveSnapshot), không chặn được học sinh publish
	// thẳng lên topic "whiteboard" qua LiveKit. nil = giữ nguyên true (tương thích ngược).
	CanPublishData *bool `json:"can_publish_data"`
	// CanPublishSources giới hạn nguồn: học sinh mặc định có camera/microphone;
	// duyệt màn hình thêm screen_share/screen_share_audio. Rỗng = không giới hạn nguồn.
	CanPublishSources []string `json:"can_publish_sources,omitempty"`
}

// SendDataDTO - payload to send a data message in a room
type SendDataDTO struct {
	Data       string   `json:"data" validate:"required"`
	Topic      string   `json:"topic"`
	Identities []string `json:"identities"` // empty = broadcast to all
}

// UpdateRoomMetadataDTO - payload to update room metadata
type UpdateRoomMetadataDTO struct {
	Metadata string `json:"metadata" validate:"required"`
}

package model

import (
	"time"

	"github.com/google/uuid"
)

// LivestreamRecordingStatus: vòng đời một bản ghi hình LiveKit Egress (contract C3).
// starting -> active -> stopping -> completed; bất kỳ bước nào cũng có thể rơi vào failed.
type LivestreamRecordingStatus string

const (
	RecordingStatusStarting  LivestreamRecordingStatus = "starting"
	RecordingStatusActive    LivestreamRecordingStatus = "active"
	RecordingStatusStopping  LivestreamRecordingStatus = "stopping"
	RecordingStatusCompleted LivestreamRecordingStatus = "completed"
	RecordingStatusFailed    LivestreamRecordingStatus = "failed"
)

// RecordingImportStatus: trạng thái sao một bản ghi ngoài (source_url) về MinIO.
type RecordingImportStatus string

const (
	RecordingImportNone    RecordingImportStatus = "none"
	RecordingImportPending RecordingImportStatus = "pending"
	RecordingImportDone    RecordingImportStatus = "done"
	RecordingImportFailed  RecordingImportStatus = "failed"
)

// RecordingOpenStatusesSQL: các trạng thái "đang ghi" (chưa kết thúc). SSOT cho partial unique index bên dưới
// và cho truy vấn tìm bản ghi đang mở — hai nơi phải cùng một định nghĩa thì chặn "ghi 2 lần" mới đúng.
const RecordingOpenStatusesSQL = "status IN ('starting','active','stopping')"

// IsOpen: bản ghi chưa kết thúc (còn đang ghi hoặc đang chốt file).
func (s LivestreamRecordingStatus) IsOpen() bool {
	return s == RecordingStatusStarting || s == RecordingStatusActive || s == RecordingStatusStopping
}

// LivestreamRecording (lane BE-LIVE-GAME, C3): một lần ghi hình phòng LiveKit bằng RoomCompositeEgress ra MP4 trên
// MinIO. Mỗi phiên có tối đa MỘT bản ghi đang mở: partial unique index idx_live_rec_one_open (tạo bằng SQL ở
// database/migrations_live_game.go vì tag GORM tách mệnh đề WHERE theo dấu phẩy) làm việc này ở tầng DB, nên hai lần
// bấm "ghi" song song không thể cùng tạo egress (lần thứ hai vi phạm index -> 409 RECORDING_ACTIVE).
type LivestreamRecording struct {
	BaseModel
	LivestreamSessionID uuid.UUID `gorm:"type:uuid;not null;index" json:"livestream_session_id"`
	// EgressID nullable: dòng được chèn (giữ chỗ) TRƯỚC khi gọi Egress để index trên chặn race; id có sau khi Egress trả về.
	EgressID  *string                   `gorm:"type:varchar(100);uniqueIndex" json:"egress_id,omitempty"`
	Status    LivestreamRecordingStatus `gorm:"type:varchar(20);not null;default:'starting';check:chk_live_rec_status,status IN ('starting','active','stopping','completed','failed')" json:"status"`
	FileKey   string                    `gorm:"type:varchar(500);not null;default:''" json:"file_key"`
	StartedBy uuid.UUID                 `gorm:"type:uuid;not null" json:"started_by"`
	StartedAt time.Time                 `gorm:"type:timestamptz;not null" json:"started_at"`
	EndedAt   *time.Time                `gorm:"type:timestamptz" json:"ended_at,omitempty"`
	// DurationSeconds: thời lượng file do Egress báo (FileInfo.Duration); nil khi chưa xong. Bản ghi ngoài: GV nhập (tuỳ chọn).
	DurationSeconds *int `json:"duration_seconds,omitempty"`

	// Bản ghi NGOÀI: link phát ở nền tảng khác (vd ClassIn) do GV thêm vào buổi đã kết thúc. Một dòng có source_url,
	// file_key, hoặc cả hai (đã sao về MinIO). Có file_key thì phát bằng URL MinIO ký sẵn, không thì phát thẳng source_url.
	SourceURL *string `gorm:"type:varchar(1000)" json:"source_url,omitempty"`
	// Part: số thứ tự phần do GV nhập cho bản ghi ngoài; danh sách xếp part trước (NULL cuối), rồi started_at.
	Part *int `json:"part,omitempty"`
	// Sao bản ghi ngoài về MinIO: none -> pending -> done | failed (failed được chạy lại). ImportStartedAt dùng để nhận ra
	// một lần chạy đã chết (tiến trình khởi động lại) và cho chạy lại.
	ImportStatus    RecordingImportStatus `gorm:"type:varchar(20);not null;default:'none';check:chk_live_rec_import_status,import_status IN ('none','pending','done','failed')" json:"import_status"`
	ImportError     *string               `gorm:"type:varchar(1000)" json:"import_error,omitempty"`
	ImportStartedAt *time.Time            `gorm:"type:timestamptz" json:"-"`

	Session *LivestreamSession `gorm:"foreignKey:LivestreamSessionID;constraint:OnDelete:CASCADE" json:"-"`
}

func (LivestreamRecording) TableName() string {
	return "livestream_recordings"
}

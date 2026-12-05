package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"strings"
	"time"

	"github.com/livekit/protocol/auth"
	livekit "github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"
	"study.com/v1/internal/config"
	"study.com/v1/internal/dto"
)

// LivekitManagerAttribute: khoá thuộc tính người tham gia (nằm trong token do server ký, client không tự sửa được) đánh dấu
// người điều hành phòng (host, đồng giảng viên...), để mọi người trong phòng nhận ra ai có quyền duyệt yêu cầu.
const LivekitManagerAttribute = "manager"

type LivekitServiceInterface interface {
	CreateRoom(ctx context.Context, req dto.CreateRoomDTO) (*livekit.Room, error)
	ListRooms(ctx context.Context) ([]*livekit.Room, error)
	GetRoom(ctx context.Context, roomName string) (*livekit.Room, error)
	DeleteRoom(ctx context.Context, roomName string) error
	UpdateRoomMetadata(ctx context.Context, roomName string, req dto.UpdateRoomMetadataDTO) (*livekit.Room, error)
	CreateJoinToken(ctx context.Context, roomName string, req dto.JoinTokenDTO) (string, error)
	ListParticipants(ctx context.Context, roomName string) ([]*livekit.ParticipantInfo, error)
	GetParticipant(ctx context.Context, roomName, identity string) (*livekit.ParticipantInfo, error)
	RemoveParticipant(ctx context.Context, roomName, identity string) error
	UpdateParticipant(ctx context.Context, roomName, identity string, req dto.UpdateParticipantDTO) (*livekit.ParticipantInfo, error)
	MutePublishedTracks(ctx context.Context, roomName, identity string, source livekit.TrackSource) error
	SendData(ctx context.Context, roomName string, req dto.SendDataDTO) error
}

// ErrLivekitNotConfigured (Q3-13, QA3): thiếu cấu hình LiveKit (khoá API / secret / địa chỉ node). Trước đây lỗi này lộ ra
// là 500 "missing API key or secret key" từ SDK. Handler ánh xạ sang 503 ERR_LIVE_UNAVAILABLE.
var ErrLivekitNotConfigured = errors.New("livekit is not configured")

// ErrLivekitRoomNotFound: phòng chưa mở hoặc đã đóng trên LiveKit.
var ErrLivekitRoomNotFound = errors.New("livekit room not found")

type LivekitService struct {
	apiKey    string
	apiSecret string
	host      string
	// configured: khoá, secret và địa chỉ node đều có (livekitMissingConfig rỗng) lúc khởi tạo.
	configured bool
}

func NewLivekitService(cfg *config.Config) *LivekitService {
	s := &LivekitService{
		apiKey:    cfg.LivekitAPIKey,
		apiSecret: cfg.LivekitAPISecret,
		// Cùng địa chỉ với phép thử lúc khởi động (bỏ khoảng trắng thừa, IPv6 trong ngoặc vuông).
		host: "http://" + livekitAdminAddr(cfg),
	}
	missing := livekitMissingConfig(cfg)
	s.configured = len(missing) == 0
	if len(missing) > 0 {
		// Không dừng khởi động (phần còn lại của API vẫn dùng được) nhưng PHẢI ồn ào: mỗi lần bắt đầu/vào buổi học trực
		// tuyến sẽ trả 503 ERR_LIVE_UNAVAILABLE cho tới khi cấu hình đủ.
		log.Printf("[LIVEKIT] CHƯA CẤU HÌNH, thiếu: %s. Bắt đầu/vào buổi học trực tuyến sẽ trả 503 ERR_LIVE_UNAVAILABLE.", strings.Join(missing, ", "))
	} else {
		// Chạy nền: khởi động không chờ LiveKit, chỉ ghi cảnh báo khi địa chỉ quản trị không tới được.
		go warnIfLivekitUnreachable(livekitAdminAddr(cfg), net.DialTimeout)
	}
	return s
}

// livekitMissingConfig liệt kê biến môi trường LiveKit còn trống (rỗng = cấu hình đủ).
func livekitMissingConfig(cfg *config.Config) []string {
	var missing []string
	for _, f := range []struct{ name, value string }{
		{"LIVEKIT_API_KEY", cfg.LivekitAPIKey},
		{"LIVEKIT_API_SECRET", cfg.LivekitAPISecret},
		{"LIVEKIT_NODE_IP", cfg.LivekitNodeIP},
		{"LIVEKIT_NODE_PORT", cfg.LivekitNodePort},
	} {
		if strings.TrimSpace(f.value) == "" {
			missing = append(missing, f.name)
		}
	}
	return missing
}

// ensureConfigured trả ErrLivekitNotConfigured khi thiếu khoá/secret/địa chỉ node, để lỗi cấu hình không bị SDK biến
// thành lỗi 500 khó hiểu.
func (s *LivekitService) ensureConfigured() error {
	if !s.configured {
		return ErrLivekitNotConfigured
	}
	return nil
}

func (s *LivekitService) client() *lksdk.RoomServiceClient {
	return lksdk.NewRoomServiceClient(s.host, s.apiKey, s.apiSecret)
}

// MutePublishedTracks chỉ tắt nguồn được chọn, không thu quyền hoặc bật thiết bị từ xa.
func (s *LivekitService) MutePublishedTracks(ctx context.Context, roomName, identity string, source livekit.TrackSource) error {
	if err := s.ensureConfigured(); err != nil {
		return err
	}
	if source != livekit.TrackSource_MICROPHONE && source != livekit.TrackSource_CAMERA {
		return errors.New("invalid media source")
	}
	client := s.client()
	participant, err := client.GetParticipant(ctx, &livekit.RoomParticipantIdentity{Room: roomName, Identity: identity})
	if err != nil {
		return err
	}
	for _, track := range participant.Tracks {
		if track.Source != source || track.Muted {
			continue
		}
		if _, err := client.MutePublishedTrack(ctx, &livekit.MuteRoomTrackRequest{
			Room: roomName, Identity: identity, TrackSid: track.Sid, Muted: true,
		}); err != nil {
			return err
		}
	}
	return nil
}

// CreateRoom creates a new LiveKit room.
func (s *LivekitService) CreateRoom(ctx context.Context, req dto.CreateRoomDTO) (*livekit.Room, error) {
	if err := s.ensureConfigured(); err != nil {
		return nil, err
	}
	return s.client().CreateRoom(ctx, &livekit.CreateRoomRequest{
		Name:            req.RoomName,
		EmptyTimeout:    req.EmptyTimeout,
		MaxParticipants: req.MaxParticipants,
		Metadata:        req.Metadata,
	})
}

// ListRooms returns all active rooms.
func (s *LivekitService) ListRooms(ctx context.Context) ([]*livekit.Room, error) {
	res, err := s.client().ListRooms(ctx, &livekit.ListRoomsRequest{})
	if err != nil {
		return nil, err
	}
	return res.Rooms, nil
}

// GetRoom returns info for a single room by name.
func (s *LivekitService) GetRoom(ctx context.Context, roomName string) (*livekit.Room, error) {
	res, err := s.client().ListRooms(ctx, &livekit.ListRoomsRequest{
		Names: []string{roomName},
	})
	if err != nil {
		return nil, err
	}
	if len(res.Rooms) == 0 {
		return nil, fmt.Errorf("%w: %q", ErrLivekitRoomNotFound, roomName)
	}
	return res.Rooms[0], nil
}

// DeleteRoom ends a room and disconnects all participants.
func (s *LivekitService) DeleteRoom(ctx context.Context, roomName string) error {
	_, err := s.client().DeleteRoom(ctx, &livekit.DeleteRoomRequest{Room: roomName})
	return err
}

// UpdateRoomMetadata updates the metadata of a room.
func (s *LivekitService) UpdateRoomMetadata(ctx context.Context, roomName string, req dto.UpdateRoomMetadataDTO) (*livekit.Room, error) {
	return s.client().UpdateRoomMetadata(ctx, &livekit.UpdateRoomMetadataRequest{
		Room:     roomName,
		Metadata: req.Metadata,
	})
}

// CreateJoinToken generates a JWT token for a participant to join a room.
func (s *LivekitService) CreateJoinToken(ctx context.Context, roomName string, req dto.JoinTokenDTO) (string, error) {
	if err := s.ensureConfigured(); err != nil {
		return "", err
	}
	canPublish := true
	if req.CanPublish != nil {
		canPublish = *req.CanPublish
	}
	canSubscribe := true
	if req.CanSubscribe != nil {
		canSubscribe = *req.CanSubscribe
	}
	canPublishData := true
	if req.CanPublishData != nil {
		canPublishData = *req.CanPublishData
	}

	grant := &auth.VideoGrant{
		RoomJoin:          true,
		Room:              roomName,
		CanPublish:        &canPublish,
		CanSubscribe:      &canSubscribe,
		CanPublishData:    &canPublishData,
		CanPublishSources: req.CanPublishSources,
	}
	if req.IsHost {
		grant.RoomAdmin = true
		grant.RoomCreate = true
	}

	at := auth.NewAccessToken(s.apiKey, s.apiSecret)
	at.SetIdentity(req.Identity)
	if req.Name != "" {
		at.SetName(req.Name)
	} else {
		at.SetName(req.Identity)
	}
	// F-5 (issue #58 review vòng 2): 24h cũ là dư thừa so với một buổi học và làm token của
	// người bị kick sống quá lâu — RemoveParticipant chỉ ngắt kết nối, không thu hồi được JWT đã
	// ký, nên hạ TTL xuống độ dài một buổi học là lớp phòng thủ duy nhất còn lại phía server.
	validFor := 4 * time.Hour
	if req.ValidFor > 0 && req.ValidFor < validFor {
		validFor = req.ValidFor
	}
	at.SetValidFor(validFor)
	at.SetVideoGrant(grant)
	attrs := map[string]string{}
	for k, v := range req.Attributes {
		attrs[k] = v
	}
	if req.IsHost {
		attrs[LivekitManagerAttribute] = "true"
	}
	if len(attrs) > 0 {
		at.SetAttributes(attrs)
	}
	return at.ToJWT()
}

// ListParticipants returns all participants currently in a room.
func (s *LivekitService) ListParticipants(ctx context.Context, roomName string) ([]*livekit.ParticipantInfo, error) {
	res, err := s.client().ListParticipants(ctx, &livekit.ListParticipantsRequest{Room: roomName})
	if err != nil {
		return nil, err
	}
	return res.Participants, nil
}

// GetParticipant returns info for a single participant.
func (s *LivekitService) GetParticipant(ctx context.Context, roomName, identity string) (*livekit.ParticipantInfo, error) {
	return s.client().GetParticipant(ctx, &livekit.RoomParticipantIdentity{
		Room:     roomName,
		Identity: identity,
	})
}

// RemoveParticipant forcefully disconnects a participant from a room.
func (s *LivekitService) RemoveParticipant(ctx context.Context, roomName, identity string) error {
	_, err := s.client().RemoveParticipant(ctx, &livekit.RoomParticipantIdentity{
		Room:     roomName,
		Identity: identity,
	})
	return err
}

// buildUpdateParticipantRequest (R3-1, issue #58 review vòng 4): tách phần XÂY
// *livekit.UpdateParticipantRequest ra khỏi phần gọi mạng thật (`s.client().UpdateParticipant`),
// để test đọc được ĐÚNG kết quả build mà không cần fake/mock gRPC client — cùng tinh thần
// buildRestoreAndReactivateQuery (enrollment_repository.go) và buildStudentClassExistsQuery
// (class_repository.go): xoá/sửa sai mặc định ở đây sẽ làm test đỏ ngay, thay vì chỉ đọc diff.
func buildUpdateParticipantRequest(roomName, identity string, req dto.UpdateParticipantDTO) *livekit.UpdateParticipantRequest {
	updateReq := &livekit.UpdateParticipantRequest{
		Room:     roomName,
		Identity: identity,
		Metadata: req.Metadata,
	}
	// D3/F-2 (issue #58 review vòng 2): trước đây nhánh này chỉ kích hoạt khi CanPublish HOẶC
	// CanSubscribe được truyền, và luôn HARDCODE CanPublishData=true — nên gọi UpdateParticipant
	// CHỈ để tắt CanPublishData (khoá bảng trắng) không có tác dụng gì (field không tồn tại
	// trong request, hoặc bị ghi đè về true). LiveKit REPLACE toàn bộ permission khi Permission
	// khác nil (không merge từng field) — nên khi chỉ một field được truyền, các field còn lại
	// PHẢI được set tường minh theo giá trị hiện tại mà caller biết (không suy đoán ở đây).
	//
	// R2-1 (issue #58 review vòng 3, BLOCKER): bản vá D3/F-2 ở trên chỉ mặc định CanPublishData,
	// bỏ quên CanSubscribe — nó ở zero-value (false) trừ khi caller truyền tường minh, và KHÔNG
	// call site nào trong livestream_service.go từng truyền field này (mute/duyệt-thu screenshare/
	// khoá-mở bảng). Hệ quả thật: mute một học sinh cắt luôn khả năng nghe/nhìn của họ; khoá/mở
	// bảng chạy vòng lặp UpdateParticipant cho MỌI người không phải host/GV nên CẢ LỚP mất
	// subscribe — phòng học đen hình. Mặc định CanSubscribe=true khi không truyền, đúng ý đã ghi
	// trong comment ở trên nhưng trước đây chưa làm. R3-1 (review vòng 3): mặc định này KHÔNG có
	// test bảo vệ — xem TestBuildUpdateParticipantRequest_* trong livekit_service_test.go.
	if req.CanPublish != nil || req.CanSubscribe != nil || req.CanPublishData != nil || len(req.CanPublishSources) > 0 {
		perm := &livekit.ParticipantPermission{
			CanSubscribe:   true,
			CanPublishData: true,
		}
		if req.CanPublish != nil {
			perm.CanPublish = *req.CanPublish
		}
		if req.CanSubscribe != nil {
			perm.CanSubscribe = *req.CanSubscribe
		}
		if req.CanPublishData != nil {
			perm.CanPublishData = *req.CanPublishData
		}
		if len(req.CanPublishSources) > 0 {
			perm.CanPublishSources = trackSourcesFromStrings(req.CanPublishSources)
		}
		updateReq.Permission = perm
	}
	return updateReq
}

// UpdateParticipant updates a participant's permissions or metadata.
func (s *LivekitService) UpdateParticipant(ctx context.Context, roomName, identity string, req dto.UpdateParticipantDTO) (*livekit.ParticipantInfo, error) {
	return s.client().UpdateParticipant(ctx, buildUpdateParticipantRequest(roomName, identity, req))
}

// trackSourcesFromStrings (D5, issue #58 review vòng 3) chuyển các tên nguồn publish dạng chuỗi
// (dùng ở tầng DTO để không ép internal/dto phụ thuộc kiểu vendor livekit) sang
// []livekit.TrackSource mà ParticipantPermission.CanPublishSources yêu cầu.
func trackSourcesFromStrings(sources []string) []livekit.TrackSource {
	out := make([]livekit.TrackSource, 0, len(sources))
	for _, s := range sources {
		switch s {
		case "camera":
			out = append(out, livekit.TrackSource_CAMERA)
		case "microphone":
			out = append(out, livekit.TrackSource_MICROPHONE)
		case "screen_share":
			out = append(out, livekit.TrackSource_SCREEN_SHARE)
		case "screen_share_audio":
			out = append(out, livekit.TrackSource_SCREEN_SHARE_AUDIO)
		}
	}
	return out
}

// trackSourceStrings (R2-1/R2-11, issue #58 review vòng 3) chuyển ngược []livekit.TrackSource ->
// []string — dùng khi LockWhiteboard đọc lại permission HIỆN TẠI của participant (từ
// ListParticipants) để truyền nguyên vẹn CanPublishSources thay vì làm mất nguồn đã được duyệt
// khi chỉ muốn đổi CanPublishData.
func trackSourceStrings(sources []livekit.TrackSource) []string {
	out := make([]string, 0, len(sources))
	for _, s := range sources {
		switch s {
		case livekit.TrackSource_CAMERA:
			out = append(out, "camera")
		case livekit.TrackSource_MICROPHONE:
			out = append(out, "microphone")
		case livekit.TrackSource_SCREEN_SHARE:
			out = append(out, "screen_share")
		case livekit.TrackSource_SCREEN_SHARE_AUDIO:
			out = append(out, "screen_share_audio")
		}
	}
	return out
}

// SendData broadcasts a data message to participants in a room.
func (s *LivekitService) SendData(ctx context.Context, roomName string, req dto.SendDataDTO) error {
	sendReq := &livekit.SendDataRequest{
		Room: roomName,
		Data: []byte(req.Data),
		Kind: livekit.DataPacket_RELIABLE,
	}
	if req.Topic != "" {
		sendReq.Topic = &req.Topic
	}
	if len(req.Identities) > 0 {
		sendReq.DestinationIdentities = req.Identities
	}
	_, err := s.client().SendData(ctx, sendReq)
	return err
}

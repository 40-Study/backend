package service

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	livekit "github.com/livekit/protocol/livekit"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// ErrScreenShareDisabled: giáo viên đã tắt chia sẻ màn hình cho học viên của buổi này (409, mã ổn định cho client).
var ErrScreenShareDisabled = apperr.ConflictCode("SCREEN_SHARE_DISABLED", "Giáo viên đã tắt chia sẻ màn hình cho học viên")

// revokeScreenShare thu nguồn màn hình của một người (giữ cam/mic) — LiveKit gỡ luôn track đang phát. Giáo viên/host luôn có
// quyền nên bỏ qua. Dùng chung cho StopScreenShare và khi tắt cài đặt chia sẻ của học viên.
func (s *LivestreamService) revokeScreenShare(ctx context.Context, session *model.LivestreamSession, targetID uuid.UUID) error {
	role, roleErr := s.resolveJoinRole(ctx, targetID, session)
	if roleErr == nil && role == model.ParticipantRoleTeacher {
		return nil
	}
	if roleErr != nil {
		role = model.ParticipantRoleStudent
	}
	_, _, canPublishData := participantGrant(role, session.Settings.WhiteboardLocked)
	_, err := s.livekitSvc.UpdateParticipant(ctx, session.RoomName, targetID.String(), dto.UpdateParticipantDTO{
		CanPublish:        ptrBool(true),
		CanPublishSources: participantSources(role, false),
		CanPublishData:    ptrBool(canPublishData),
	})
	return livekitCallFailure(s.cfg, "thu quyền chia sẻ màn hình", session.RoomName, err)
}

// hasScreenShareSource: người này đang được cấp nguồn màn hình một cách tường minh (học viên đã được duyệt). Giáo viên có
// danh sách nguồn rỗng (được phép mọi nguồn) nên không bị tính là đang chia sẻ nhờ duyệt.
func hasScreenShareSource(p *livekit.ParticipantInfo) bool {
	for _, src := range p.GetPermission().GetCanPublishSources() {
		if src == livekit.TrackSource_SCREEN_SHARE {
			return true
		}
	}
	return false
}

// SetStudentScreenShare ghi cài đặt vào Settings + metadata phòng (client đọc metadata để cập nhật tức thì và người vào muộn
// thấy đúng trạng thái). Tắt thì thu quyền của mọi học viên đã được duyệt chia sẻ: sau bước lưu để guard của StartScreenShare
// đã có hiệu lực; lỗi giữa chừng trả về cho GV bấm lại, thao tác lặp được.
func (s *LivestreamService) SetStudentScreenShare(ctx context.Context, actorID uuid.UUID, isAdmin bool, sessionID uuid.UUID, enabled bool) error {
	session, err := s.getRunnableSession(ctx, actorID, isAdmin, sessionID)
	if err != nil {
		return err
	}

	session.Settings.IsScreenShareEnabled = enabled
	// Gộp vào metadata hiện có thay vì ghi đè: phòng còn các khoá khác (vd ai_notes) không được mất.
	settingsJSON, _ := json.Marshal(session.Settings)
	var settingsPatch map[string]any
	_ = json.Unmarshal(settingsJSON, &settingsPatch)
	if _, err := s.updateRoomMetadataMerged(ctx, session.RoomName, settingsPatch); err != nil {
		return livekitCallFailure(s.cfg, "bật/tắt chia sẻ màn hình của học viên", session.RoomName, err)
	}
	if err := s.repo.Update(ctx, session); err != nil {
		return err
	}
	if enabled {
		return nil
	}

	participants, err := s.livekitSvc.ListParticipants(ctx, session.RoomName)
	if err != nil {
		return livekitCallFailure(s.cfg, "thu quyền chia sẻ màn hình", session.RoomName, err)
	}
	for _, p := range participants {
		targetID, parseErr := uuid.Parse(p.GetIdentity())
		if parseErr != nil || !hasScreenShareSource(p) {
			continue
		}
		if err := s.revokeScreenShare(ctx, session, targetID); err != nil {
			return err
		}
	}
	return nil
}

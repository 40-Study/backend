package service

// Ghi chú AI cả phòng (note-taker) và thuộc tính người nói trên token LiveKit. Metadata phòng là MỘT object JSON dùng
// chung (cài đặt phòng + ai_notes), nên mọi thay đổi đều đọc-gộp-ghi dưới một Redis lock để không khoá nào bị mất.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

const roomMetadataAINotesKey = "ai_notes"

// participantAttributes: role=teacher cho người dạy (host, GV lớp, GV dạy thay, admin giám sát), student cho còn lại.
func participantAttributes(role model.ParticipantRole) map[string]string {
	speaker := "student"
	if role == model.ParticipantRoleTeacher {
		speaker = "teacher"
	}
	return map[string]string{"role": speaker}
}

// mergeRoomMetadata gộp patch vào metadata JSON hiện có (rỗng/hỏng coi như {}); khoá không nằm trong patch được giữ nguyên.
func mergeRoomMetadata(existing string, patch map[string]any) (string, error) {
	merged := map[string]any{}
	if strings.TrimSpace(existing) != "" {
		if err := json.Unmarshal([]byte(existing), &merged); err != nil || merged == nil {
			merged = map[string]any{}
		}
	}
	for k, v := range patch {
		merged[k] = v
	}
	raw, err := json.Marshal(merged)
	return string(raw), err
}

// updateRoomMetadataMerged đọc metadata hiện tại của phòng, gộp patch rồi ghi lại, tuần tự hoá giữa các request/tiến trình.
func (s *LivestreamService) updateRoomMetadataMerged(ctx context.Context, roomName string, patch map[string]any) (map[string]any, error) {
	if s.redis != nil {
		lock, owner := "livestream:room-metadata-lock:"+roomName, uuid.NewString()
		for attempt := 0; ; attempt++ {
			ok, err := s.redis.SetNX(ctx, lock, owner, 15*time.Second).Result()
			if err != nil {
				return nil, err
			}
			if ok {
				break
			}
			if attempt >= 60 {
				return nil, fmt.Errorf("%w: phòng đang được cập nhật", ErrLivestreamStateConflict)
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(50 * time.Millisecond):
			}
		}
		defer s.redis.Eval(context.Background(), `if redis.call('get',KEYS[1])==ARGV[1] then return redis.call('del',KEYS[1]) end return 0`, []string{lock}, owner)
	}
	room, err := s.livekitSvc.GetRoom(ctx, roomName)
	if err != nil {
		return nil, err
	}
	metadata, err := mergeRoomMetadata(room.GetMetadata(), patch)
	if err != nil {
		return nil, err
	}
	if _, err := s.livekitSvc.UpdateRoomMetadata(ctx, roomName, dto.UpdateRoomMetadataDTO{Metadata: metadata}); err != nil {
		return nil, err
	}
	out := map[string]any{}
	_ = json.Unmarshal([]byte(metadata), &out)
	return out, nil
}

func aiNotesEnabled(metadata string) bool {
	var m map[string]any
	if json.Unmarshal([]byte(metadata), &m) != nil {
		return false
	}
	switch v := m[roomMetadataAINotesKey].(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(strings.TrimSpace(v), "on") || strings.EqualFold(strings.TrimSpace(v), "true")
	}
	return false
}

// aiNotesSession tải phiên theo tên phòng và kiểm quyền điều hành (host, GV lớp, instructor khoá, GV dạy thay, admin).
func (s *LivestreamService) aiNotesSession(ctx context.Context, actor uuid.UUID, isAdmin bool, roomName string) (*model.LivestreamSession, error) {
	session, err := s.repo.GetByRoomName(ctx, roomName)
	if err != nil {
		return nil, err
	}
	if session == nil {
		return nil, ErrSessionNotFound
	}
	if _, err := s.runSessionAccess(ctx, actor, isAdmin, session); err != nil {
		return nil, err
	}
	return session, nil
}

// SetAINotes bật/tắt ghi chú AI cả phòng bằng khoá ai_notes ("on"/"off") trong metadata phòng, giữ nguyên các khoá khác.
func (s *LivestreamService) SetAINotes(ctx context.Context, actor uuid.UUID, isAdmin bool, roomName string, enabled bool) (bool, error) {
	session, err := s.aiNotesSession(ctx, actor, isAdmin, roomName)
	if err != nil {
		return false, err
	}
	value := "off"
	if enabled {
		value = "on"
	}
	if _, err := s.updateRoomMetadataMerged(ctx, session.RoomName, map[string]any{roomMetadataAINotesKey: value}); err != nil {
		if errors.Is(err, ErrLivekitRoomNotFound) {
			return false, fmt.Errorf("%w: phòng chưa mở", ErrLivestreamStateConflict)
		}
		return false, err
	}
	return enabled, nil
}

// GetAINotes trả trạng thái hiện tại; phòng chưa mở hoặc metadata thiếu khoá/hỏng nghĩa là tắt.
func (s *LivestreamService) GetAINotes(ctx context.Context, actor uuid.UUID, isAdmin bool, roomName string) (bool, error) {
	session, err := s.aiNotesSession(ctx, actor, isAdmin, roomName)
	if err != nil {
		return false, err
	}
	room, err := s.livekitSvc.GetRoom(ctx, session.RoomName)
	if errors.Is(err, ErrLivekitRoomNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return aiNotesEnabled(room.GetMetadata()), nil
}

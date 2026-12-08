package service

import (
	"context"
	"encoding/json"
	"log"
	"sync"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/utils"
)

// LivePollTopic là topic LiveKit data channel của câu hỏi nhanh.
const LivePollTopic = "live_poll"

// Loại gói trên topic live_poll. poll_updated mang số liệu mới (và cả việc công bố, đổi đáp án đúng).
const (
	LivePollEventOpened  = "poll_opened"
	LivePollEventUpdated = "poll_updated"
	LivePollEventClosed  = "poll_closed"
)

const (
	livePollBroadcastTimeout = 3 * time.Second
	// livePollUpdateInterval: một câu hỏi phát số liệu tối đa mỗi chừng này, dù có hàng trăm phiếu cùng lúc.
	livePollUpdateInterval = 500 * time.Millisecond
)

// livePollPacket: gói "live_poll". poll.results chỉ có khi người nhận được phép xem (xem publish).
type livePollPacket struct {
	Type      string          `json:"type"`
	SessionID uuid.UUID       `json:"session_id"`
	Poll      dto.LivePollDTO `json:"poll"`
	Timestamp int64           `json:"timestamp"`
}

// livePollThrottle gộp các lần cập nhật số liệu: lần đầu phát ngay, các lần sau trong khoảng interval dồn thành đúng
// một lần phát cuối khoảng (đọc số liệu mới nhất lúc đó). Chỉ gộp trong một tiến trình.
type livePollThrottle struct {
	mu       sync.Mutex
	interval time.Duration
	state    map[uuid.UUID]*livePollThrottleState
}

type livePollThrottleState struct {
	last  time.Time
	timer *time.Timer
}

func newLivePollThrottle(interval time.Duration) *livePollThrottle {
	return &livePollThrottle{interval: interval, state: map[uuid.UUID]*livePollThrottleState{}}
}

func (t *livePollThrottle) trigger(id uuid.UUID, fire func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.state[id]
	if st == nil {
		st = &livePollThrottleState{}
		t.state[id] = st
	}
	if st.timer != nil {
		return // đã có lần phát cuối khoảng đang chờ, nó sẽ đọc số liệu mới nhất
	}
	if wait := t.interval - time.Since(st.last); wait > 0 {
		st.timer = time.AfterFunc(wait, func() {
			t.mu.Lock()
			if t.state[id] != st { // câu hỏi đã đóng (forget) trong lúc chờ khoá: không phát thêm sau gói đóng
				t.mu.Unlock()
				return
			}
			st.timer, st.last = nil, time.Now()
			t.mu.Unlock()
			utils.SafeGo(fire)
		})
		return
	}
	st.last = time.Now()
	utils.SafeGo(fire)
}

// forget bỏ trạng thái của câu hỏi đã đóng (và huỷ lần phát chờ: gói poll_closed đã mang số liệu cuối).
func (t *livePollThrottle) forget(id uuid.UUID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if st := t.state[id]; st != nil && st.timer != nil {
		st.timer.Stop()
	}
	delete(t.state, id)
}

// publish phát một gói vào phòng LiveKit của phiên. Số liệu chỉ tới người được xem: câu hỏi đã công bố/đóng thì cả
// phòng, còn chưa thì chỉ giáo viên trong phòng (gói poll_opened luôn không có số liệu). Gói không bao giờ mang phiếu
// từng người. Lỗi chỉ ghi log: dữ liệu đã nằm trong DB và client đọc lại được qua REST.
func (s *LivePollService) publish(pollID uuid.UUID, eventType string) {
	if s.sender == nil {
		return
	}
	// Mốc thời gian lấy TRƯỚC khi đọc DB: gói đọc số liệu cũ không thể mang mốc mới hơn gói đóng phát sau nó.
	timestamp := time.Now().UnixMilli()
	ctx, cancel := context.WithTimeout(context.Background(), livePollBroadcastTimeout)
	defer cancel()
	poll, err := s.repo.GetByID(ctx, pollID)
	if err != nil || poll == nil {
		if err != nil {
			log.Printf("[LIVE-POLL] đọc câu hỏi %s để phát %s thất bại: %v", pollID, eventType, err)
		}
		return
	}
	session, err := s.sessionRepo.GetByID(ctx, poll.LivestreamSessionID)
	if err != nil || session == nil {
		if err != nil {
			log.Printf("[LIVE-POLL] đọc phiên %s để phát %s thất bại: %v", poll.LivestreamSessionID, eventType, err)
		}
		return
	}
	var results *dto.LivePollResultsDTO
	var identities []string
	if eventType != LivePollEventOpened {
		if results, err = s.resultsFor(ctx, *poll); err != nil {
			log.Printf("[LIVE-POLL] đọc số liệu %s thất bại: %v", pollID, err)
			return
		}
		if !poll.ResultsVisible() {
			managers, err := s.repo.ManagerUserIDs(ctx, session.ID)
			if err != nil {
				log.Printf("[LIVE-POLL] đọc danh sách giáo viên của phiên %s thất bại: %v", session.ID, err)
				return
			}
			identities = append(identities, session.HostID.String())
			for _, id := range managers {
				if id != session.HostID {
					identities = append(identities, id.String())
				}
			}
		}
	}
	payload, err := json.Marshal(livePollPacket{Type: eventType, SessionID: session.ID, Poll: livePollView(*poll, results), Timestamp: timestamp})
	if err != nil {
		log.Printf("[LIVE-POLL] mã hoá gói %s của câu hỏi %s thất bại: %v", eventType, pollID, err)
		return
	}
	if err := s.sender.SendData(ctx, session.RoomName, dto.SendDataDTO{Data: string(payload), Topic: LivePollTopic, Identities: identities}); err != nil {
		log.Printf("[LIVE-POLL] phát %s vào phòng %s thất bại: %v", eventType, session.RoomName, err)
	}
}

// publishUpdate phát poll_updated qua bộ gộp (dùng cho phiếu bầu).
func (s *LivePollService) publishUpdate(poll *model.LivePoll) {
	s.throttle.trigger(poll.ID, func() { s.publish(poll.ID, LivePollEventUpdated) })
}

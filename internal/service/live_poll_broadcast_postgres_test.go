package service

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func decodePollPacket(t *testing.T, p dto.SendDataDTO) livePollPacket {
	t.Helper()
	if p.Topic != LivePollTopic {
		t.Fatalf("topic = %q, muốn %q", p.Topic, LivePollTopic)
	}
	var pkt livePollPacket
	if err := json.Unmarshal([]byte(p.Data), &pkt); err != nil {
		t.Fatal(err)
	}
	return pkt
}

func TestLivePoll_BroadcastKeepsResultsAwayFromStudentsUntilRevealed(t *testing.T) {
	f := newLivePollFixture(t)
	poll := f.choice()

	opened := f.lk.nextPacket(t)
	pkt := decodePollPacket(t, opened)
	if pkt.Type != LivePollEventOpened || pkt.Poll.ID != poll.ID || pkt.Poll.Results != nil || len(opened.Identities) != 0 {
		t.Fatalf("poll_opened phải tới cả phòng và chưa có số liệu: %+v identities=%v", pkt, opened.Identities)
	}

	if _, err := f.polls.Vote(f.ctx, f.student, f.live.ID, poll.ID, vote(1)); err != nil {
		t.Fatal(err)
	}
	updated := f.lk.nextPacket(t)
	pkt = decodePollPacket(t, updated)
	if pkt.Type != LivePollEventUpdated || pkt.Poll.Results == nil || pkt.Poll.Results.Counts[1] != 1 || pkt.Poll.Results.VoterCount != 1 {
		t.Fatalf("poll_updated: %+v", pkt)
	}
	if len(pkt.Poll.Results.Voters) != 0 || pkt.Poll.MyOption != nil {
		t.Fatalf("gói phát không được mang phiếu từng người: %+v", pkt.Poll)
	}
	// Chưa công bố: chỉ tới host và giáo viên trong phòng, không tới học viên.
	if !slices.Contains(updated.Identities, f.host.String()) || !slices.Contains(updated.Identities, f.teacher.String()) ||
		slices.Contains(updated.Identities, f.student.String()) || len(updated.Identities) != 2 {
		t.Fatalf("người nhận số liệu chưa công bố = %v", updated.Identities)
	}

	if _, err := f.polls.Reveal(f.ctx, f.host, f.live.ID, poll.ID); err != nil {
		t.Fatal(err)
	}
	revealed := f.lk.nextPacket(t)
	pkt = decodePollPacket(t, revealed)
	if pkt.Type != LivePollEventUpdated || !pkt.Poll.Revealed || pkt.Poll.Results == nil || len(revealed.Identities) != 0 {
		t.Fatalf("sau khi công bố gói phải tới cả phòng: %+v identities=%v", pkt, revealed.Identities)
	}

	if _, err := f.polls.Close(f.ctx, f.host, f.live.ID, poll.ID); err != nil {
		t.Fatal(err)
	}
	closed := f.lk.nextPacket(t)
	if pkt = decodePollPacket(t, closed); pkt.Type != LivePollEventClosed || pkt.Poll.Status != model.LivePollStatusClosed || len(closed.Identities) != 0 {
		t.Fatalf("poll_closed: %+v", pkt)
	}
	// Đóng lần hai không phát lại.
	if _, err := f.polls.Close(f.ctx, f.host, f.live.ID, poll.ID); err != nil {
		t.Fatal(err)
	}
	f.lk.noPacket(t)
}

func TestLivePoll_VoteBurstIsThrottledToFewUpdates(t *testing.T) {
	f := newLivePollFixture(t)
	poll := f.choice()
	f.lk.nextPacket(t) // poll_opened

	const voters = 60
	for i := 0; i < voters; i++ {
		var uid uuid.UUID
		if i == 0 {
			uid = f.student
		} else {
			uid = f.student2()
		}
		if _, err := f.polls.Vote(f.ctx, uid, f.live.ID, poll.ID, vote(i%3)); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(livePollUpdateInterval + 400*time.Millisecond) // chờ lần phát cuối khoảng

	var packets []livePollPacket
	for {
		select {
		case p := <-f.lk.sent:
			packets = append(packets, decodePollPacket(t, p))
			continue
		default:
		}
		break
	}
	if len(packets) == 0 || len(packets) > 6 {
		t.Fatalf("%d lượt bình chọn phát %d gói poll_updated, muốn từ 1 đến 6", voters, len(packets))
	}
	if last := packets[len(packets)-1]; last.Poll.Results.VoterCount != voters {
		t.Fatalf("gói cuối phải mang số liệu mới nhất: voter_count = %d, muốn %d", last.Poll.Results.VoterCount, voters)
	}
}

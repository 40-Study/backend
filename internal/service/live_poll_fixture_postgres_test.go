package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// livePollFixture: buổi live của lớp (host, giáo viên lớp, một học viên) + dịch vụ câu hỏi nhanh với LiveKit giả.
type livePollFixture struct {
	*liveRoomFixture
	polls *LivePollService
	live  model.LivestreamSession
	ctx   context.Context
}

func newLivePollFixture(t *testing.T) *livePollFixture {
	t.Helper()
	f := newLiveRoomFixture(t)
	p := &livePollFixture{liveRoomFixture: f, ctx: context.Background()}
	p.polls = NewLivePollService(repository.NewLivePollRepository(f.db), f.svc, repository.NewLivestreamRepository(f.db), f.lk)
	f.svc.SetSessionPollCloser(p.polls.CloseAllForSession)
	p.live = f.session(model.LivestreamStatusLive, -time.Minute, 100, false)
	p.join(f.host, model.ParticipantRoleTeacher)
	p.join(f.teacher, model.ParticipantRoleTeacher)
	p.join(f.student, model.ParticipantRoleStudent)
	return p
}

func (p *livePollFixture) join(userID uuid.UUID, role model.ParticipantRole) {
	p.t.Helper()
	mustCreate(p.t, p.db, &model.Participant{SessionID: p.live.ID, UserID: userID, Role: role, IsActive: true})
}

// student thêm một học viên vào lớp và phòng.
func (p *livePollFixture) student2() uuid.UUID {
	p.t.Helper()
	id := p.user("Học viên thêm")
	mustCreate(p.t, p.db, &model.StudentClass{StudentID: id, ClassID: p.classID, Status: "active"})
	p.join(id, model.ParticipantRoleStudent)
	return id
}

func (p *livePollFixture) create(user uuid.UUID, req dto.CreateLivePollDTO) *dto.LivePollDTO {
	p.t.Helper()
	poll, err := p.polls.Create(p.ctx, user, p.live.ID, req)
	if err != nil {
		p.t.Fatalf("tạo câu hỏi: %v", err)
	}
	return poll
}

func (p *livePollFixture) choice() *dto.LivePollDTO {
	return p.create(p.host, dto.CreateLivePollDTO{Question: "2 + 2 = ?", Options: []string{"3", "4", "5"}})
}

func vote(i int) dto.VoteLivePollDTO { return dto.VoteLivePollDTO{OptionIndex: &i} }

// wantKnown khẳng định lỗi là apperr có mã code (hoặc status khi code rỗng).
func wantPollError(t *testing.T, err error, code string) {
	t.Helper()
	var known *apperr.KnownError
	if !errors.As(err, &known) || known.Code != code {
		t.Fatalf("lỗi = %v, muốn mã %q", err, code)
	}
}

// denied: bị từ chối quyền (403) hoặc không thấy lớp (404, người ngoài lớp), cùng cách các thao tác phiên khác trả.
func denied(err error) bool { return IsForbiddenErr(err) || errors.Is(err, ErrClassNotFound) }

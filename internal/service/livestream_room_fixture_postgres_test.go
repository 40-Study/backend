package service

// Fixture Postgres thật (schema tạm) cho vào phòng, chat và bảng trắng của một buổi live: một lớp (thuộc một khoá có
// instructor) có host, một giáo viên lớp, một học sinh lớp; LiveKit giả ghi lại token đã cấp và các gói data channel đã phát.

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/livekit/protocol/livekit"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
	"study.com/v1/internal/config"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// roomLivekit: LiveKit giả. createRoomErr != nil mô phỏng LiveKit không gọi được.
type roomLivekit struct {
	LivekitServiceInterface
	createRoomErr error
	participants  []*livekit.ParticipantInfo // người đang trong phòng (ListParticipants)
	listErr       error                      // lỗi của ListParticipants (LiveKit không trả lời)

	mu     sync.Mutex
	tokens []dto.JoinTokenDTO
	sent   chan dto.SendDataDTO
}

func newRoomLivekit() *roomLivekit { return &roomLivekit{sent: make(chan dto.SendDataDTO, 16)} }

func (l *roomLivekit) CreateRoom(context.Context, dto.CreateRoomDTO) (*livekit.Room, error) {
	if l.createRoomErr != nil {
		return nil, l.createRoomErr
	}
	return &livekit.Room{}, nil
}
func (l *roomLivekit) DeleteRoom(context.Context, string) error { return nil }

// RemoveParticipant: kick ngắt kết nối LiveKit; bản giả coi như thành công.
func (l *roomLivekit) RemoveParticipant(context.Context, string, string) error { return nil }
func (l *roomLivekit) ListParticipants(context.Context, string) ([]*livekit.ParticipantInfo, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.participants, l.listErr
}
func (l *roomLivekit) CreateJoinToken(_ context.Context, _ string, req dto.JoinTokenDTO) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.tokens = append(l.tokens, req)
	return "token-" + req.Identity, nil
}
func (l *roomLivekit) SendData(_ context.Context, _ string, req dto.SendDataDTO) error {
	// Không chặn khi bộ đệm đầy (vd test kết thúc nhiều phòng mà không đọc gói session_ended).
	select {
	case l.sent <- req:
	default:
	}
	return nil
}

func (l *roomLivekit) tokenCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.tokens)
}

// nextPacket chờ gói data channel kế tiếp (chat phát bất đồng bộ).
func (l *roomLivekit) nextPacket(t *testing.T) dto.SendDataDTO {
	t.Helper()
	select {
	case p := <-l.sent:
		return p
	case <-time.After(5 * time.Second):
		t.Fatal("không thấy gói LiveKit nào được phát")
		return dto.SendDataDTO{}
	}
}

// noPacket khẳng định không có gói nào được phát trong một khoảng ngắn.
func (l *roomLivekit) noPacket(t *testing.T) {
	t.Helper()
	select {
	case p := <-l.sent:
		t.Fatalf("không được phát gói nào, nhưng có %s: %s", p.Topic, p.Data)
	case <-time.After(300 * time.Millisecond):
	}
}

type liveRoomFixture struct {
	t                       *testing.T
	db                      *gorm.DB
	lk                      *roomLivekit
	svc                     *LivestreamService
	classID                 uuid.UUID
	host, teacher, student  uuid.UUID
	instructor              uuid.UUID // instructor của khoá chứa lớp
	studentFullName, hostFN string
}

func newLiveRoomFixture(t *testing.T) *liveRoomFixture {
	t.Helper()
	db := isolatedAPISchema(t)
	f := &liveRoomFixture{t: t, db: db, lk: newRoomLivekit(), studentFullName: "Nguyễn Văn Học", hostFN: "Cô Chủ Phòng"}
	f.host = f.user(f.hostFN)
	f.teacher = f.user("Thầy Trợ Giảng")
	f.student = f.user(f.studentFullName)
	f.instructor = f.user("Giảng Viên Khoá")
	course := model.Course{InstructorID: f.instructor, Title: "Khoá live", Slug: "qa-live-" + uuid.NewString(), Status: model.CourseStatusPublished}
	mustCreate(t, db, &course)
	class := model.Class{Name: "Lớp live " + uuid.NewString()[:8], CourseID: &course.ID}
	mustCreate(t, db, &class)
	f.classID = class.ID
	mustCreate(t, db, &model.TeacherClass{TeacherID: f.teacher, ClassID: class.ID})
	mustCreate(t, db, &model.StudentClass{StudentID: f.student, ClassID: class.ID, Status: "active"})

	mr := miniredis.RunT(t)
	f.svc = NewLivestreamService(repository.NewLivestreamRepository(db), repository.NewParticipantRepository(db),
		repository.NewAnalyticsRepository(db), repository.NewClassRepository(db), repository.NewCourseRepository(db),
		repository.NewEnrollmentRepository(db), redis.NewClient(&redis.Options{Addr: mr.Addr()}), f.lk, nil,
		&config.Config{LivekitURL: "ws://livekit.test"})
	f.svc.SetUserFinder(repository.NewUserRepository(db))
	return f
}

func (f *liveRoomFixture) user(fullName string) uuid.UUID {
	f.t.Helper()
	s := uuid.NewString()
	name := fullName
	u := model.User{Email: "qa-live-" + s + "@40study.test", PasswordHash: "x", UserName: "qa-live-" + s[:8], FullName: &name}
	mustCreate(f.t, f.db, &u)
	return u.ID
}

// session tạo một buổi của lớp với trạng thái, giờ hẹn (lệch so với bây giờ) và sức chứa cho trước.
func (f *liveRoomFixture) session(status model.LivestreamSessionStatus, startIn time.Duration, maxViewers int64, locked bool) model.LivestreamSession {
	f.t.Helper()
	at := time.Now().Add(startIn)
	s := model.LivestreamSession{Title: "Buổi " + string(status), HostID: f.host, ClassID: f.classID, RoomName: uuid.NewString(),
		Status: status, MaxViewers: maxViewers, ScheduledAt: &at, Settings: model.LivestreamSettings{IsScreenShareEnabled: true, WhiteboardLocked: locked}}
	mustCreate(f.t, f.db, &s)
	return s
}

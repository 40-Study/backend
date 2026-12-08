package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
	livekit "github.com/livekit/protocol/livekit"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/config"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	asynq_queue "study.com/v1/internal/queue/asynq"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

type LivestreamServiceInterface interface {
	// Create: hostID la nguoi goi THAT SU (lay tu access token o tang handler), khong nam trong
	// req — xem comment tai dto.CreateLivestreamDTO.
	Create(ctx context.Context, hostID uuid.UUID, req dto.CreateLivestreamDTO) (*model.LivestreamSession, error)
	// GetByID/GetParticipants (F-1, issue #58 review vong 2): userID/isAdmin de kiem thanh vien
	// phien truoc khi tra chi tiet/roster — truoc day 2 handler nay chi co AuthMiddleware, bat ky
	// user dang nhap nao cung doc duoc chi tiet + roster cua phien bat ky.
	GetByID(ctx context.Context, userID uuid.UUID, isAdmin bool, id uuid.UUID) (*dto.LivestreamDetailDTO, error)
	// GetAll: lessonContentID (N10, review vòng 2) lọc phiên theo lesson_content_id, nil = không
	// lọc. userID/isAdmin (F-1): non-admin chi thay phien minh la host/GV lop/instructor
	// khoa/hoc sinh lop — khong duoc liet ke toan he thong.
	GetAll(ctx context.Context, userID uuid.UUID, isAdmin bool, page, pageSize int, status string, hostID *uuid.UUID, lessonContentID *uuid.UUID, classID *uuid.UUID) (*dto.LivestreamListDTO, error)
	// Update/Delete/Start/End: userID la nguoi goi THAT SU (access token), kiem quyen quan tri phien
	// truoc khi lam bat cu thu gi — xem canManageSession. isAdmin (D2, issue #58 review vong 2):
	// admin he thong quan tri duoc phien du khong phai host/GV lop.
	Update(ctx context.Context, userID uuid.UUID, isAdmin bool, id uuid.UUID, req dto.UpdateLivestreamDTO) (*model.LivestreamSession, error)
	Delete(ctx context.Context, userID uuid.UUID, isAdmin bool, id uuid.UUID) error
	Start(ctx context.Context, userID uuid.UUID, isAdmin bool, id uuid.UUID) (*model.LivestreamSession, error)
	End(ctx context.Context, userID uuid.UUID, isAdmin bool, id uuid.UUID) (*model.LivestreamSession, error)
	// Join: userID la nguoi tham gia THAT SU (access token) — xem dto.JoinLivestreamDTO. isAdmin
	// (D2/D3): admin he thong giam sat duoc phien du khong phai thanh vien lop.
	Join(ctx context.Context, sessionID, userID uuid.UUID, isAdmin bool, req dto.JoinLivestreamDTO) (*dto.ParticipantResponseDTO, error)
	// Leave: userID la nguoi roi phong THAT SU (access token), khong con nam trong DTO.
	Leave(ctx context.Context, sessionID, userID uuid.UUID) error
	GetParticipants(ctx context.Context, userID uuid.UUID, isAdmin bool, sessionID uuid.UUID, page, pageSize int) ([]model.Participant, int64, error)
	// MuteParticipant/KickParticipant: actorID la nguoi goi, targetID la doi tuong bi tac dong.
	MuteParticipant(ctx context.Context, actorID uuid.UUID, isAdmin bool, sessionID, targetID uuid.UUID, source string) error
	KickParticipant(ctx context.Context, actorID uuid.UUID, isAdmin bool, sessionID, targetID uuid.UUID) error
	// LockWhiteboard: actorID la nguoi goi (chi host/GV lop/instructor khoa/admin moi duoc khoa bang).
	LockWhiteboard(ctx context.Context, actorID uuid.UUID, isAdmin bool, sessionID uuid.UUID, locked bool) error
	// StartScreenShare/StopScreenShare: actorID la nguoi goi (phai quan tri duoc phien), targetID
	// la nguoi duoc CAP/THU quyen publish (D3) — rong = actor tu chia se (== actorID).
	StartScreenShare(ctx context.Context, actorID uuid.UUID, isAdmin bool, sessionID, targetID uuid.UUID) error
	StopScreenShare(ctx context.Context, actorID uuid.UUID, isAdmin bool, sessionID, targetID uuid.UUID) error
	// EnsureSessionMember/EnsureSessionManage (V3-6, issue #58): loi UY QUYEN dung chung cho
	// ChatService/WhiteboardService — hai module nay cung phai tra loi "nguoi nay co quan he gi
	// voi phien khong" nhung khong nen tu lam lai phep kiem host/GV lop/instructor/hoc sinh da co
	// san o day (resolveJoinRole/canManageSession). Xem tung ham de biet muc kiem khac nhau the nao.
	EnsureSessionMember(ctx context.Context, sessionID, userID uuid.UUID) error
	EnsureSessionManage(ctx context.Context, sessionID, userID uuid.UUID) error
}

type LivestreamService struct {
	repo repository.LivestreamRepositoryInterface
	// classRooms: job phòng buổi học (SetClassSessionRooms); nil = không gắn buổi học.
	classRooms      classSessionRoomBinder
	participantRepo repository.ParticipantRepositoryInterface
	analyticsRepo   repository.AnalyticsRepositoryInterface
	classRepo       repository.ClassRepositoryInterface
	courseRepo      repository.CourseRepositoryInterface
	// enrollmentRepo (finding V3-6, issue #58): du phong cho phien KHONG gan lop (session.ClassID
	// == uuid.Nil) — xem resolveJoinRole. Khong xay ra voi schema hien tai (ClassID NOT NULL)
	// nhung giu de phong mo rong sau nay.
	enrollmentRepo repository.EnrollmentRepositoryInterface
	redis          *redis.Client
	livekitSvc     LivekitServiceInterface
	q              *asynq_queue.Queue
	cfg            *config.Config
	// recordingActive (lane BE-LIVE-GAME, C3): xem SetRecordingActiveSource.
	recordingActive func(ctx context.Context, sessionID uuid.UUID) bool
	// parentRecordingViewer: xem SetParentRecordingViewer.
	parentRecordingViewer ParentRecordingViewer
	// users: xem SetUserFinder (tên hiển thị khi vào phòng lấy từ hồ sơ, không từ body).
	users livestreamUserFinder
	// partnerGate: chặn học viên vào phòng khi đối tác của lớp hết hạn phí sàn. nil = không chặn.
	partnerGate PartnerGate
	// stopRecording: xem SetRecordingStopper.
	stopRecording func(ctx context.Context, sessionID uuid.UUID) error
	// onSessionEnded (UC-G8): kích hoạt đánh giá hiệu suất AI cho toàn bộ học sinh sau khi kết thúc lớp trực tuyến.
	onSessionEnded func(sessionID uuid.UUID)
	// sessionEndedBroadcast: xem SetSessionEndedBroadcaster.
	sessionEndedBroadcast func(ctx context.Context, session *model.LivestreamSession)
	// sessionPollCloser: xem SetSessionPollCloser.
	sessionPollCloser func(ctx context.Context, sessionID uuid.UUID)
}

// SetOnSessionEnded đăng ký callback sau khi phòng livestream kết thúc (UC-G8).
func (s *LivestreamService) SetOnSessionEnded(fn func(sessionID uuid.UUID)) {
	s.onSessionEnded = fn
}

func NewLivestreamService(
	repo repository.LivestreamRepositoryInterface,
	participantRepo repository.ParticipantRepositoryInterface,
	analyticsRepo repository.AnalyticsRepositoryInterface,
	classRepo repository.ClassRepositoryInterface,
	courseRepo repository.CourseRepositoryInterface,
	enrollmentRepo repository.EnrollmentRepositoryInterface,
	redis *redis.Client,
	livekitSvc LivekitServiceInterface,
	q *asynq_queue.Queue,
	cfg *config.Config,
) *LivestreamService {
	return &LivestreamService{
		repo:            repo,
		participantRepo: participantRepo,
		analyticsRepo:   analyticsRepo,
		classRepo:       classRepo,
		courseRepo:      courseRepo,
		enrollmentRepo:  enrollmentRepo,
		redis:           redis,
		livekitSvc:      livekitSvc,
		q:               q,
		cfg:             cfg,
	}
}

func livestreamJoinedKey(sessionID uuid.UUID) string {
	return fmt.Sprintf("livestream:%s:joined", sessionID.String())
}

// Các sentinel uỷ quyền bên dưới là *apperr.KnownError dùng chung toàn tiến trình. Đừng gọi WithFields hay sửa
// trường của chúng: làm vậy sẽ đổi lỗi cho mọi request. Muốn thêm chi tiết, tạo một KnownError mới từ sentinel.
// ErrNotSessionMember: nguoi goi khong co quan he that voi phien livestream — khong phai host,
// khong phai GV lop/instructor khoa, cung khong phai hoc sinh da enroll lop/khoa cua phien. La
// loi UY QUYEN (403), dung sentinel de tang handler phan loai bang errors.Is thay vi so chuoi.
var ErrNotSessionMember = apperr.ForbiddenCode("NOT_SESSION_MEMBER", "forbidden: not a member of this session")

// ErrCannotKickHost (V3-7, issue #58): chan da chinh host ra khoi phong — host la nguoi duy nhat
// con quyen quan tri phien, da host di thi phien khong con ai quan tri duoc nua. La loi UY QUYEN
// (403) chu khong phai loi du lieu (400).
var ErrCannotKickHost = apperr.ForbiddenCode("CANNOT_KICK_HOST", "forbidden: cannot kick the host of this session")

// ErrParticipantKicked (F-5, issue #58 review vong 2): nguoi da bi kick khoi phien co goi lai
// POST /:id/join — truoc day khong co gi ngan lai vi quan he DB (GV lop/hoc sinh lop) khong doi,
// nen resolveJoinRole van cho qua va cap token moi.
var ErrParticipantKicked = apperr.ForbiddenCode("KICKED", "forbidden: kicked from this session")

// ErrParticipantNotFound: người này không có mặt trong phiên (chưa vào, đã rời hoặc đã bị kick) nên không rời/tắt mic được.
// Handler trả 404 thay vì 500 (vd trang gửi leave khi đóng tab sau khi bị kick).
var ErrParticipantNotFound = errors.New("participant not found")

// ErrSessionNotFound (S4): EnsureSessionMember trả sentinel này khi phiên không tồn tại, để nơi gọi
// (AssignmentService.isSessionMember) phân biệt bằng errors.Is thay vì so chuỗi thông điệp — đổi câu
// chữ lỗi trước đây làm học viên nhận 500 thay vì 404. Giữ nguyên thông điệp "session not found".
var ErrSessionNotFound = errors.New("session not found")

// ErrWhiteboardLocked (F-4, issue #58 review vong 2): bang trang dang bi khoa va nguoi goi khong
// phai nguoi quan tri phien — dung cho SaveSnapshot (truoc day khong kiem khoa bang, hoc sinh ghi
// de duoc snapshot ca khi GV da khoa).
var ErrWhiteboardLocked = apperr.ForbiddenCode("WHITEBOARD_LOCKED", "forbidden: whiteboard is locked")

// ErrLivestreamInvalidInput / ErrLivestreamStateConflict (QA hồi quy B-10, B-21): lỗi đầu vào (400) và
// thao tác sai trạng thái (409). Trước đây Create nuốt lỗi parse giờ và End/Start trả errors.New thô,
// handler gom hết về 500 nên client không phân biệt được lỗi của mình với lỗi hạ tầng.
var (
	// Thông điệp tiếng Việt vì web hiển thị nguyên văn `error` của lỗi 4xx lên toast cho giảng viên.
	ErrLivestreamInvalidInput  = errors.New("dữ liệu buổi học không hợp lệ")
	ErrLivestreamStateConflict = errors.New("buổi học không ở trạng thái phù hợp")
)

// Hai nhánh 409 của End (bọc ErrLivestreamStateConflict nên errors.Is cũ vẫn đúng); handler gắn mã riêng cho từng nhánh
// (LivestreamConflictCode) để web chỉ coi "đã kết thúc" là thành công.
var (
	ErrLivestreamAlreadyEnded = fmt.Errorf("%w: buổi học đã kết thúc", ErrLivestreamStateConflict)
	ErrLivestreamNotStarted   = fmt.Errorf("%w: buổi học chưa bắt đầu, chưa thể kết thúc", ErrLivestreamStateConflict)
)

// Mã lỗi ổn định của 409 khi kết thúc buổi học.
const (
	LiveCodeAlreadyEnded = "ERR_LIVE_ALREADY_ENDED"
	LiveCodeNotStarted   = "ERR_LIVE_NOT_STARTED"
)

// LivestreamConflictCode trả mã riêng của lỗi 409 sai trạng thái (rỗng nếu không có mã riêng).
func LivestreamConflictCode(err error) string {
	switch {
	case errors.Is(err, ErrLivestreamAlreadyEnded):
		return LiveCodeAlreadyEnded
	case errors.Is(err, ErrLivestreamNotStarted):
		return LiveCodeNotStarted
	}
	return ""
}

// livestreamClockSkew: dung sai khi so scheduled_at với "bây giờ" — form web chọn giờ theo phút nên
// một buổi "bắt đầu ngay" đã chậm vài giây khi tới server; không muốn chặn nhầm trường hợp đó.
const livestreamClockSkew = time.Minute

// parseLivestreamTime đọc RFC3339 từ DTO; lỗi định dạng là lỗi đầu vào.
func parseLivestreamTime(field, value string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: %s phải theo định dạng RFC3339", ErrLivestreamInvalidInput, field)
	}
	return t, nil
}

// validateLivestreamWindow kiểm cặp giờ bắt đầu/kết thúc dự kiến. requireFuture chỉ bật khi TẠO buổi
// hoặc khi dời giờ bắt đầu: sửa tiêu đề của buổi đang diễn ra không được bị chặn vì giờ đã qua.
func validateLivestreamWindow(start, end *time.Time, requireFuture bool, now time.Time) error {
	if start != nil && requireFuture && start.Before(now.Add(-livestreamClockSkew)) {
		return fmt.Errorf("%w: giờ bắt đầu không được nằm trong quá khứ", ErrLivestreamInvalidInput)
	}
	if end != nil && start == nil {
		return fmt.Errorf("%w: cần giờ bắt đầu khi đặt giờ kết thúc", ErrLivestreamInvalidInput)
	}
	if end != nil && !end.After(*start) {
		return fmt.Errorf("%w: giờ kết thúc phải sau giờ bắt đầu", ErrLivestreamInvalidInput)
	}
	return nil
}

// IsForbiddenErr (finding review V3-6/V3-7, issue #58) — gom moi sentinel UY QUYEN cua nhom
// livestream/chat/whiteboard ve MOT cho, de tang handler khong phai liet ke lai tung sentinel.
func IsForbiddenErr(err error) bool {
	return errors.Is(err, ErrNotClassTeacher) ||
		errors.Is(err, ErrNotClassMember) ||
		errors.Is(err, ErrNotSessionMember) ||
		errors.Is(err, ErrCannotKickHost) ||
		errors.Is(err, ErrParticipantKicked) ||
		errors.Is(err, ErrWhiteboardLocked) ||
		IsPlatformFeeLockError(err)
}

// ForbiddenCode (D4, issue #58 review vong 2): anh xa MOT sentinel uy quyen sang ma loi CO DINH
// ma web ghim vao (truong "message" trong envelope 403) — truoc day moi handler tra chuoi tu do
// ("Forbidden"), khien web khong phan biet duoc "khong phai thanh vien" voi "bang dang khoa" de
// hien thi dung thong bao. Dung thong nhat o moi handler livestream/chat/whiteboard.
func ForbiddenCode(err error) string {
	switch {
	case errors.Is(err, ErrPartnerLocked):
		return ErrPartnerLocked.Code
	case errors.Is(err, ErrPartnerFeeExpiredManage):
		return ErrPartnerFeeExpiredManage.Code
	case errors.Is(err, ErrParticipantKicked):
		return "KICKED"
	case errors.Is(err, ErrWhiteboardLocked):
		return "WHITEBOARD_LOCKED"
	case errors.Is(err, ErrNotSessionMember):
		return "NOT_SESSION_MEMBER"
	case errors.Is(err, ErrCannotKickHost):
		return "CANNOT_KICK_HOST"
	case errors.Is(err, ErrNotClassTeacher), errors.Is(err, ErrNotClassMember):
		return "NOT_SESSION_HOST"
	default:
		return "FORBIDDEN"
	}
}

// isClassTeacherOrInstructor — dinh nghia "giao vien lop/instructor khoa" da duoc rut ve
// class_access.go (V3-7, issue #58) vi nhom handler /lesson-contents/:id/classes cung can dung
// y nguyen phep kiem nay. Giu lai method manh nay lam lop mo mong de noi goi cua
// LivestreamService khong phai truyen repository qua lai.
func (s *LivestreamService) isClassTeacherOrInstructor(ctx context.Context, userID uuid.UUID, class *model.Class) (bool, error) {
	return classTeacherOrInstructor(ctx, s.classRepo, s.courseRepo, userID, class)
}

// EnsureSessionClassWritable (W3-BE): lớp của phiên live phải chưa lưu trữ; dùng cho bài tập gắn phiên (không có class_id).
// Phiên không tồn tại thì không có lớp nào để chặn (nil): lỗi 404 do bước quyền của người gọi quyết định.
func (s *LivestreamService) EnsureSessionClassWritable(ctx context.Context, sessionID uuid.UUID) error {
	session, err := s.repo.GetByID(ctx, sessionID)
	if err != nil {
		return err
	}
	if session == nil || session.ClassID == uuid.Nil {
		return nil
	}
	return ensureClassWritable(ctx, s.classRepo, session.ClassID)
}

// canManageClass tra ErrNotClassTeacher khi userID khong duoc quan tri lop. Uy quyen cho
// ensureClassManage (class_access.go) — mot dinh nghia duy nhat cho ca livestream lan
// class-lesson-content.
func (s *LivestreamService) canManageClass(ctx context.Context, userID, classID uuid.UUID, isAdmin bool) error {
	// W3-BE: người không xem được lớp -> ErrClassNotFound (404, không lộ id), xem được mà không quản lý -> 403.
	return ensureClassManageWrite(ctx, s.classRepo, s.courseRepo, nil, userID, classID, isAdmin)
}

// canManageSession = host cua phien, HOAC admin he thong (D2), HOAC nguoi quan tri duoc lop cua
// phien (canManageClass). isAdmin thao tac tren phien nguoi khac duoc ghi log de audit — admin
// khong phai host van co quyen day du nhung hanh dong cua ho de lai dau vet.
func (s *LivestreamService) canManageSession(ctx context.Context, userID uuid.UUID, isAdmin bool, session *model.LivestreamSession) error {
	if session == nil {
		return ErrSessionNotFound
	}
	if !isAdmin && s.partnerGate != nil && s.partnerGate.ClassLocked(ctx, session.ClassID) {
		return ErrPartnerFeeExpiredManage
	}
	if userID == session.HostID {
		return nil
	}
	if isAdmin {
		log.Printf("[ADMIN-ACTION] user=%s quan tri phien=%s (khong phai host=%s)", userID, session.ID, session.HostID)
		return nil
	}
	return s.canManageClass(ctx, userID, session.ClassID, false)
}

// getManageableSession tai phien va kiem quyen quan tri trong MOT buoc, de moi handler quan tri
// khong the vo tinh bo qua mot trong hai. Xem canManageSession.
func (s *LivestreamService) getManageableSession(ctx context.Context, userID uuid.UUID, isAdmin bool, sessionID uuid.UUID) (*model.LivestreamSession, error) {
	session, err := s.repo.GetByID(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if session == nil {
		return nil, ErrSessionNotFound
	}
	if err := s.canManageSession(ctx, userID, isAdmin, session); err != nil {
		return nil, err
	}
	return session, nil
}

// runSessionAccess: quyền ĐIỀU HÀNH phiên đang/sắp diễn ra (bắt đầu, kết thúc, mute, kick, khoá bảng, chia sẻ màn hình,
// kiểm duyệt chat, quyền quản trị phòng LiveKit): người quản trị được phiên (canManageSession) HOẶC người dạy thay của buổi
// học gắn với phiên này khi buổi đang trong cửa sổ truy cập của họ (substitute_access_window.go). viaSubstitute=true khi quyền
// chỉ đến từ việc dạy thay. Người dạy thay KHÔNG sửa/xoá phiên, không đụng bản ghi hay quản trị lớp: các thao tác đó vẫn dùng
// canManageSession. Lỗi hạ tầng trả về nguyên văn, không biến thành "được phép".
func (s *LivestreamService) runSessionAccess(ctx context.Context, userID uuid.UUID, isAdmin bool, session *model.LivestreamSession) (viaSubstitute bool, err error) {
	manageErr := s.canManageSession(ctx, userID, isAdmin, session)
	if manageErr == nil {
		return false, nil
	}
	open, err := hasOpenSubstituteForLivestream(ctx, s.classRepo, session.ID, userID, time.Now())
	if err != nil {
		return false, fmt.Errorf("failed to verify substitute teacher: %w", err)
	}
	if !open {
		return false, manageErr
	}
	return true, nil
}

// getRunnableSession: như getManageableSession nhưng theo runSessionAccess.
func (s *LivestreamService) getRunnableSession(ctx context.Context, userID uuid.UUID, isAdmin bool, sessionID uuid.UUID) (*model.LivestreamSession, error) {
	session, _, err := s.loadRunnableSession(ctx, userID, isAdmin, sessionID)
	return session, err
}

func (s *LivestreamService) loadRunnableSession(ctx context.Context, userID uuid.UUID, isAdmin bool, sessionID uuid.UUID) (*model.LivestreamSession, bool, error) {
	session, err := s.repo.GetByID(ctx, sessionID)
	if err != nil {
		return nil, false, err
	}
	if session == nil {
		return nil, false, ErrSessionNotFound
	}
	viaSubstitute, err := s.runSessionAccess(ctx, userID, isAdmin, session)
	if err != nil {
		return nil, false, err
	}
	return session, viaSubstitute, nil
}

func (s *LivestreamService) Create(ctx context.Context, hostID uuid.UUID, req dto.CreateLivestreamDTO) (*model.LivestreamSession, error) {
	classID, err := uuid.Parse(req.ClassID)
	if err != nil {
		return nil, errors.New("invalid class_id")
	}

	// N1/V3-6/V3-7 (issue #58): host phai la giao vien cua class_id HOAC instructor cua khoa
	// hoc chua lop do, truoc khi tao bat cu thu gi.
	if err := s.canManageClass(ctx, hostID, classID, false); err != nil {
		return nil, err
	}
	// W3-BE: không tạo phiên live mới cho lớp đã lưu trữ (quyền xét trước).
	if err := ensureClassWritable(ctx, s.classRepo, classID); err != nil {
		return nil, err
	}

	// CourseID optional
	var courseIDPtr *uuid.UUID
	if req.CourseID != "" {
		courseID, err := uuid.Parse(req.CourseID)
		if err != nil {
			return nil, errors.New("invalid course_id")
		}
		courseIDPtr = &courseID
	}

	// LessonContentID optional
	var lessonContentIDPtr *uuid.UUID
	if req.LessonContentID != "" {
		lcID, err := uuid.Parse(req.LessonContentID)
		if err != nil {
			return nil, errors.New("invalid lesson_content_id")
		}
		lessonContentIDPtr = &lcID
	}

	// Dùng SessionID làm room name trong LiveKit để đảm bảo unique và stable
	sessionID := uuid.New()
	roomName := sessionID.String()

	maxViewers := req.MaxViewers
	if maxViewers <= 0 {
		maxViewers = 100
	}

	settings := defaultLivestreamSettings()

	session := &model.LivestreamSession{
		BaseModel:       model.BaseModel{ID: sessionID},
		Title:           req.Title,
		Description:     &req.Description,
		HostID:          hostID,
		ClassID:         classID,
		CourseID:        courseIDPtr,
		LessonContentID: lessonContentIDPtr,
		RoomName:        roomName,
		Status:          model.LivestreamStatusScheduled,
		MaxViewers:      maxViewers,
		IsRecorded:      req.IsRecorded,
		Settings:        settings,
	}

	// Set ScheduledAt trước khi lưu DB. Lỗi giờ là 400 (B-21: buổi ở quá khứ trước đây nhận 201).
	if req.ScheduledAt != "" {
		scheduledTime, err := parseLivestreamTime("scheduled_at", req.ScheduledAt)
		if err != nil {
			return nil, err
		}
		session.ScheduledAt = &scheduledTime
	}
	if req.ScheduledEndAt != "" {
		endTime, err := parseLivestreamTime("scheduled_end_at", req.ScheduledEndAt)
		if err != nil {
			return nil, err
		}
		session.ScheduledEndAt = &endTime
	}
	if err := validateLivestreamWindow(session.ScheduledAt, session.ScheduledEndAt, true, time.Now()); err != nil {
		return nil, err
	}
	if req.Location != "" {
		session.Location = &req.Location
	}

	// Live của lớp trùng một buổi học (chỉ định qua class_session_id, hoặc trùng giờ): dùng phòng của buổi học, không mở
	// phòng thứ hai. Job phòng buổi học mở phòng ở T-15 và gửi thông báo "phòng đã mở", nên không xếp nhắc riêng.
	if bound, handled, err := s.bindToClassSession(ctx, classID, req.ClassSessionID, session); err != nil || handled {
		return bound, err
	}

	if err := s.repo.Create(ctx, session); err != nil {
		return nil, err
	}

	// Enqueue reminder tasks sau khi lưu DB thành công
	if session.ScheduledAt != nil && s.q != nil {
		payload := asynq_queue.ScheduleLivestreamRemindPayload{
			SessionID:   sessionID,
			ClassID:     &classID,
			Title:       req.Title,
			ScheduledAt: *session.ScheduledAt,
		}
		s.q.Enqueue(asynq_queue.TaskScheduleLivestreamRemind, payload, "notifications")
	}

	analytics := &model.LivestreamAnalytics{SessionID: session.ID}
	_ = s.analyticsRepo.Create(ctx, analytics)

	return session, nil
}

// defaultLivestreamSettings: công cụ phòng bật sẵn của phiên mới (tạo tay hoặc tự tạo cho buổi học theo lịch).
func defaultLivestreamSettings() model.LivestreamSettings {
	return model.LivestreamSettings{IsChatEnabled: true, IsQAEnabled: true, IsWhiteboardEnabled: true,
		IsScreenShareEnabled: true, IsPollsEnabled: true}
}

// ensureMemberOfSession la phan than dung chung cho GetByID/GetParticipants/EnsureSessionMember —
// giu MOT dinh nghia "thanh vien" duy nhat (resolveJoinRole), khong lam lai o tung noi goi.
//
// Đường này chỉ ĐỌC (chi tiết phiên, người tham gia, bản ghi, trang AI). Lớp của TỔ CHỨC hết hạn phí sàn: tổ chức chỉ đọc
// (chốt 04/12/2026, GD0 B0e) nên người dạy của phiên (host, giảng viên lớp, người dạy thay) vẫn đọc được; học viên vẫn
// nhận ErrPartnerLocked (khoá học viên không đổi). Lớp cá nhân của giảng viên hết hạn giữ khoá toàn bộ (luật 02/12).
func (s *LivestreamService) ensureMemberOfSession(ctx context.Context, userID uuid.UUID, session *model.LivestreamSession) error {
	orgReadOnly := false
	if err := s.partnerSessionGate(ctx, userID, session); err != nil {
		og, ok := s.partnerGate.(orgClassLockGate)
		if !ok || !og.OrgClassLocked(ctx, session.ClassID) {
			return err
		}
		orgReadOnly = true
	}
	// R3-5 (issue #58 review vong 3): truoc day chi uy quyen cho resolveJoinRole, khong kiem
	// IsKicked nhu EnsureSessionMember (duong gac cua chat/bang trang) — hai dinh nghia "thanh
	// vien phien" lech nhau ngay trong cung file (dung rui ro R2-9 da canh bao): nguoi bi kick
	// van doc duoc chi tiet phien (GetByID) va danh sach nguoi tham gia (GetParticipants) du
	// khong con gui chat/ghi bang duoc. Host khong the tu kick chinh minh (chan o KickParticipant/
	// V3-7) nen bo qua kiem cho nhanh host.
	if userID != session.HostID {
		participant, err := s.participantRepo.GetBySessionAndUser(ctx, session.ID, userID)
		if err != nil {
			return fmt.Errorf("failed to verify participant state: %w", err)
		}
		if participant != nil && participant.IsKicked {
			return ErrParticipantKicked
		}
	}
	role, err := s.resolveJoinRole(ctx, userID, session)
	if err != nil {
		return err
	}
	if orgReadOnly && role != model.ParticipantRoleTeacher && role != model.ParticipantRoleAssistant {
		return ErrPartnerLocked
	}
	return nil
}

func (s *LivestreamService) GetByID(ctx context.Context, userID uuid.UUID, isAdmin bool, id uuid.UUID) (*dto.LivestreamDetailDTO, error) {
	session, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if session == nil {
		return nil, nil
	}

	// F-1 (issue #58 review vong 2): truoc day handler nay chi co AuthMiddleware — bat ky user
	// dang nhap nao cung xem duoc chi tiet (kem room_name + roster realtime tu LiveKit) cua phien
	// bat ky, ke ca phien cua lop/org khac.
	if !isAdmin {
		if err := s.ensureMemberOfSession(ctx, userID, session); err != nil {
			return nil, err
		}
	}

	detail := &dto.LivestreamDetailDTO{
		LivestreamResponseDTO: s.responseFor(*session, userID),
	}
	if session.Status == model.LivestreamStatusLive {
		s.fillLivekitDetail(ctx, session.RoomName, detail)
	}
	// C3: bản ghi Egress đang mở trong DB cũng tính là "đang ghi" (LiveKit chỉ báo khi GetRoom thành công).
	if !detail.ActiveRecording && s.recordingActive != nil && s.recordingActive(ctx, session.ID) {
		detail.ActiveRecording = true
	}

	return detail, nil
}

// livekitDetailTimeout: trần thời gian cho số liệu realtime LiveKit trong GetByID. LiveKit chậm/không tới được thì
// chi tiết phiên vẫn trả ngay (không kèm số liệu realtime) thay vì treo tới khi client hết thời gian chờ — client cần
// chi tiết này để biết ai là host.
var livekitDetailTimeout = 3 * time.Second

// fillLivekitDetail gọi GetRoom và ListParticipants song song, cùng chung một context có hạn livekitDetailTimeout.
// Lỗi hay quá hạn đều bỏ qua: số liệu LiveKit chỉ là phần thêm của chi tiết phiên.
func (s *LivestreamService) fillLivekitDetail(ctx context.Context, roomName string, detail *dto.LivestreamDetailDTO) {
	lkCtx, cancel := context.WithTimeout(ctx, livekitDetailTimeout)
	defer cancel()

	type roomResult struct {
		room *livekit.Room
		err  error
	}
	type participantsResult struct {
		participants []*livekit.ParticipantInfo
		err          error
	}
	// Kênh có buffer: goroutine gọi chậm (client không tôn trọng ctx) vẫn gửi xong và kết thúc dù ta đã thôi chờ.
	roomCh := make(chan roomResult, 1)
	partCh := make(chan participantsResult, 1)
	go func() {
		room, err := s.livekitSvc.GetRoom(lkCtx, roomName)
		roomCh <- roomResult{room: room, err: err}
	}()
	go func() {
		participants, err := s.livekitSvc.ListParticipants(lkCtx, roomName)
		partCh <- participantsResult{participants: participants, err: err}
	}()

	select {
	case r := <-roomCh:
		if r.err == nil && r.room != nil {
			detail.ActiveParticipants = int(r.room.NumParticipants)
			detail.NumPublishers = int(r.room.NumPublishers)
			detail.ActiveRecording = r.room.ActiveRecording
		}
	case <-lkCtx.Done():
	}
	select {
	case r := <-partCh:
		if r.err == nil {
			for _, p := range r.participants {
				detail.Participants = append(detail.Participants, dto.LivekitParticipantDTO{
					Identity:     p.Identity,
					Name:         p.Name,
					State:        p.State.String(),
					JoinedAt:     p.JoinedAt,
					NumTracks:    len(p.Tracks),
					IsPublishing: len(p.Tracks) > 0,
				})
			}
		}
	case <-lkCtx.Done():
	}
}

func (s *LivestreamService) GetAll(ctx context.Context, userID uuid.UUID, isAdmin bool, page, pageSize int, status string, hostID *uuid.UUID, lessonContentID *uuid.UUID, classID *uuid.UUID) (*dto.LivestreamListDTO, error) {
	page, pageSize = utils.NormalizePagination(page, pageSize)
	// F-1 (issue #58 review vong 2): truoc day khong loc theo nguoi goi — bat ky user dang nhap
	// nao cung liet ke duoc TOAN BO phien cua he thong. Loc thuc su nam o tang repo (mot truy
	// van, giu dung tinh chinh xac cua phan trang).
	sessions, total, err := s.repo.GetAll(ctx, userID, isAdmin, page, pageSize, status, hostID, lessonContentID, classID)
	if err != nil {
		return nil, err
	}

	// Không có phiên vẫn trả [] (không phải null) để client lọc / map được.
	data := make([]dto.LivestreamResponseDTO, 0, len(sessions))
	for _, session := range sessions {
		data = append(data, s.responseFor(session, userID))
	}

	return &dto.LivestreamListDTO{
		Data:     data,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}, nil
}

func (s *LivestreamService) Update(ctx context.Context, userID uuid.UUID, isAdmin bool, id uuid.UUID, req dto.UpdateLivestreamDTO) (*model.LivestreamSession, error) {
	session, err := s.getManageableSession(ctx, userID, isAdmin, id)
	if err != nil {
		return nil, err
	}
	// W3-BE: lớp đã lưu trữ chỉ đọc (quyền đã xét ở getManageableSession).
	if err := ensureClassWritable(ctx, s.classRepo, session.ClassID); err != nil {
		return nil, err
	}

	if req.Title != nil {
		session.Title = *req.Title
	}
	if req.Description != nil {
		session.Description = req.Description
	}
	if req.MaxViewers != nil {
		session.MaxViewers = *req.MaxViewers
	}

	// B-09: đổi lịch/phòng. Chỉ buổi chưa bắt đầu mới dời giờ được; trước đây trường này bị bỏ qua mà
	// vẫn trả 200 nên GV tưởng đã lưu.
	if req.ScheduledAt != nil || req.ScheduledEndAt != nil || req.Location != nil {
		if (req.ScheduledAt != nil || req.ScheduledEndAt != nil) && session.Status != model.LivestreamStatusScheduled {
			return nil, fmt.Errorf("%w: chỉ đổi được giờ của buổi chưa bắt đầu", ErrLivestreamStateConflict)
		}
		if req.ScheduledAt != nil {
			t, err := parseLivestreamTime("scheduled_at", *req.ScheduledAt)
			if err != nil {
				return nil, err
			}
			session.ScheduledAt = &t
		}
		if req.ScheduledEndAt != nil {
			if *req.ScheduledEndAt == "" {
				session.ScheduledEndAt = nil
			} else {
				t, err := parseLivestreamTime("scheduled_end_at", *req.ScheduledEndAt)
				if err != nil {
					return nil, err
				}
				session.ScheduledEndAt = &t
			}
		}
		if req.Location != nil {
			if *req.Location == "" {
				session.Location = nil
			} else {
				session.Location = req.Location
			}
		}
		if err := validateLivestreamWindow(session.ScheduledAt, session.ScheduledEndAt, req.ScheduledAt != nil, time.Now()); err != nil {
			return nil, err
		}
	}

	if err := s.repo.Update(ctx, session); err != nil {
		return nil, err
	}

	if req.ScheduledAt != nil && session.ScheduledAt != nil && s.q != nil {
		if err := s.q.Enqueue(asynq_queue.TaskScheduleLivestreamRemind, asynq_queue.ScheduleLivestreamRemindPayload{SessionID: session.ID, ClassID: &session.ClassID, Title: session.Title, ScheduledAt: *session.ScheduledAt}, "notifications"); err != nil {
			log.Printf("reschedule room auto-start: %v", err)
		}
	}
	return session, nil
}

func (s *LivestreamService) Delete(ctx context.Context, userID uuid.UUID, isAdmin bool, id uuid.UUID) error {
	session, err := s.getManageableSession(ctx, userID, isAdmin, id)
	if err != nil {
		return err
	}
	if err := ensureClassWritable(ctx, s.classRepo, session.ClassID); err != nil {
		return err
	}

	s.deleteRoomLogged(ctx, session, "xoá buổi")
	return s.repo.Delete(ctx, id)
}

func (s *LivestreamService) Start(ctx context.Context, userID uuid.UUID, isAdmin bool, id uuid.UUID) (*model.LivestreamSession, error) {
	session, viaSubstitute, err := s.loadRunnableSession(ctx, userID, isAdmin, id)
	if err != nil {
		return nil, err
	}
	// Buổi có lịch chỉ bắt đầu được trong khung phòng [T - 15 phút, E + 15 phút), cho mọi vai trò.
	if err := checkRoomWindow(session, time.Now()); err != nil {
		return nil, err
	}
	// Người dạy thay chỉ bắt đầu được trong khung giờ vào sớm của host (checkJoinable); host/quản trị giữ nguyên như trước.
	if viaSubstitute {
		if err := s.checkSubstituteStartWindow(ctx, session, userID, time.Now()); err != nil {
			return nil, err
		}
	}
	// W3-BE: lớp đã lưu trữ chỉ đọc (quyền đã xét ở getManageableSession).
	if err := ensureClassWritable(ctx, s.classRepo, session.ClassID); err != nil {
		return nil, err
	}
	return s.startSession(ctx, session)
}

// StartAsSystem mo phien cho task auto-start chay NEN (asynq TaskAutoStartLivestream) — task nay
// khong co nguoi goi, khong co access token, va khong den tu HTTP: no duoc len lich tu luc tao
// phien. Actor cua no chinh la host cua phien (nguoi da duoc kiem quyen ngay tai Create), nen day
// KHONG phai duong vong quyen: khong co tham so nao den tu client. Ten ham co chu "AsSystem" de
// bat ky ai doc code cung thay ngay day la duong noi bo — KHONG GOI TU HANDLER, khong nam trong
// LivestreamServiceInterface (chi app.go giu con tro cu the *LivestreamService de goi truc tiep).
func (s *LivestreamService) StartAsSystem(ctx context.Context, id uuid.UUID) (*model.LivestreamSession, error) {
	return s.startAsSystemAt(ctx, id, time.Now())
}

// startAsSystemAt: thân của StartAsSystem với đồng hồ truyền vào (job mở phòng buổi học dùng đồng hồ của lượt quét).
func (s *LivestreamService) startAsSystemAt(ctx context.Context, id uuid.UUID, now time.Time) (*model.LivestreamSession, error) {
	session, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if session == nil {
		return nil, errors.New("session not found")
	}
	// A delayed task created before rescheduling must not open the room at the old time.
	if session.ScheduledAt != nil && now.Before(session.ScheduledAt.Add(-asynq_queue.AutoOpenRoomBefore)) {
		return session, nil
	}
	// Task/lượt quét cũ chạy sau mốc đóng phòng không bao giờ mở lại phòng.
	if session.RoomClosed(now) {
		return session, nil
	}
	return s.startSession(ctx, session)
}

// livestreamRoomEmptyTimeout: số giây LiveKit giữ phòng trống trước khi tự xoá. Mọi phòng do backend tạo dùng cùng giá trị.
const livestreamRoomEmptyTimeout = 3600

// standardRoomRequest: cấu hình phòng LiveKit chuẩn của một phiên (empty_timeout, giới hạn người, metadata cài đặt phòng).
// Dùng chung cho startSession và ensureEarlyJoinRoom để phòng luôn được tạo bởi backend với cùng cấu hình, không để LiveKit
// tự tạo phòng với cấu hình mặc định (empty_timeout 300 giây) khi có người cầm token vào trước.
func standardRoomRequest(session *model.LivestreamSession) dto.CreateRoomDTO {
	settingsJSON, _ := json.Marshal(session.Settings)
	return dto.CreateRoomDTO{
		RoomName:        session.RoomName,
		EmptyTimeout:    livestreamRoomEmptyTimeout,
		MaxParticipants: uint32(session.MaxViewers),
		Metadata:        string(settingsJSON),
	}
}

// ensureEarlyJoinRoom: phiên chưa live (vào sớm trong khung T-15 phút, hoặc job/Dạy ngay chưa mở được phòng vì LiveKit lỗi) chỉ
// được cấp token khi phòng đã có trên LiveKit với cấu hình chuẩn. CreateRoom của LiveKit idempotent (phòng đã có thì trả phòng
// đó) nên gọi lặp an toàn. Không đổi trạng thái phiên: chuyển sang live (kèm thông báo "phòng đã mở", điểm danh) vẫn là việc
// của job mở phòng / Start / Dạy ngay. LiveKit lỗi thì trả lỗi đã phân loại (503/502) thay vì token vào một phòng không có.
func (s *LivestreamService) ensureEarlyJoinRoom(ctx context.Context, session *model.LivestreamSession) error {
	if session.Status == model.LivestreamStatusLive {
		return nil
	}
	callCtx, cancel := context.WithTimeout(ctx, liveRoomCallTimeout)
	defer cancel()
	if _, err := s.livekitSvc.CreateRoom(callCtx, standardRoomRequest(session)); err != nil {
		kind := classifyCreateRoomError(err)
		logCreateRoomFailure(s.cfg, session.RoomName, kind, err)
		return fmt.Errorf("failed to create livekit room: %w", kind)
	}
	return nil
}

// startSession la phan than dung chung cua Start/StartAsSystem (mot nguon su that duy nhat).
func (s *LivestreamService) startSession(ctx context.Context, session *model.LivestreamSession) (*model.LivestreamSession, error) {
	if session.Status != model.LivestreamStatusScheduled {
		return nil, fmt.Errorf("%w: buổi học đã bắt đầu hoặc đã kết thúc", ErrLivestreamStateConflict)
	}

	// Tạo room LiveKit khi start
	if _, err := s.livekitSvc.CreateRoom(ctx, standardRoomRequest(session)); err != nil {
		// Chưa ghi DB nên phiên vẫn "scheduled". Lỗi mạng -> 503, lỗi khác của LiveKit -> 502 (xem classifyCreateRoomError).
		kind := classifyCreateRoomError(err)
		logCreateRoomFailure(s.cfg, session.RoomName, kind, err)
		return nil, fmt.Errorf("failed to create livekit room: %w", kind)
	}

	if err := s.repo.StartSession(ctx, session.ID); err != nil {
		// Cleanup room nếu update DB fail
		s.deleteRoomLogged(ctx, session, "dọn phòng sau khi ghi DB bắt đầu buổi lỗi")
		return nil, err
	}

	started, err := s.repo.GetByID(ctx, session.ID)
	if err != nil {
		return nil, err
	}
	// StartSession chỉ đổi hàng còn "scheduled": buổi vừa bị kết thúc/huỷ/xoá giữa chừng thì không để lại phòng mồ côi.
	if started == nil || started.Status != model.LivestreamStatusLive {
		s.deleteRoomLogged(ctx, session, "dọn phòng của buổi vừa kết thúc/huỷ giữa chừng")
		return nil, fmt.Errorf("%w: buổi học đã kết thúc hoặc bị huỷ", ErrLivestreamStateConflict)
	}
	return started, nil
}

func (s *LivestreamService) End(ctx context.Context, userID uuid.UUID, isAdmin bool, id uuid.UUID) (*model.LivestreamSession, error) {
	session, err := s.getRunnableSession(ctx, userID, isAdmin, id)
	if err != nil {
		return nil, err
	}

	// B-21: sai trạng thái là 409 (đúng người), có mã riêng để web phân biệt "đã kết thúc" (coi như xong) với "chưa kết thúc được".
	if err := checkEndable(session, time.Now()); err != nil {
		return nil, err
	}

	s.stopOpenRecording(ctx, id)
	if err := s.repo.EndSession(ctx, id); err != nil {
		return nil, err
	}
	s.closeSessionPolls(ctx, id)
	// Phiên là phòng của một buổi học: kết thúc tay cũng chốt buổi completed (job đóng phòng chỉ chốt phiên còn live nên không
	// còn thấy phiên này nữa).
	if s.classRooms != nil {
		if err := s.classRooms.CompleteEndedEarly(ctx, id); err != nil {
			log.Printf("[LIVE] chốt buổi học của phiên %s completed thất bại: %v", id, err)
		}
	}

	// DB đã chốt ended (nguồn sự thật: không ai vào lại được, checkJoinable chặn). Xoá phòng lỗi thì vẫn trả phiên đã kết thúc,
	// kèm cờ room_close_failed để client biết người trong phòng có thể chưa bị ngắt.
	roomErr := s.closeLivekitRoom(ctx, id, session.RoomName)
	// Cleanup Redis joined set
	if s.redis != nil {
		s.redis.Del(ctx, livestreamJoinedKey(id))
	}
	// Học sinh không ở trong phòng (đang mở trang lịch) không nhận gói session_ended của LiveKit: báo qua socket để lịch làm mới.
	s.broadcastSessionEnded(ctx, session)

	if s.onSessionEnded != nil {
		s.onSessionEnded(id)
	}

	ended, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if ended != nil && roomErr != nil {
		ended.RoomCloseFailed = true
	}
	return ended, nil
}

// checkEndable: phiên live kết thúc được; phiên scheduled (vd "Dạy ngay" mà phòng chưa mở được) kết thúc được khi đã tới khung
// giờ vào phòng của host (cùng điều kiện checkJoinable); phiên đã kết thúc/huỷ trả ErrLivestreamAlreadyEnded.
func checkEndable(session *model.LivestreamSession, now time.Time) error {
	switch session.Status {
	case model.LivestreamStatusLive:
		return nil
	case model.LivestreamStatusEnded, model.LivestreamStatusCancelled:
		return ErrLivestreamAlreadyEnded
	case model.LivestreamStatusScheduled:
		if checkJoinable(session, true, now) == nil {
			return nil
		}
	}
	return ErrLivestreamNotStarted
}

// LiveTopicSessionEnded: topic của gói data báo buổi học đã kết thúc, gửi cho mọi người trong phòng ngay trước khi xoá phòng.
// Client nghe gói này (ngoài sự kiện ROOM_DELETED của LiveKit) để rời phòng và làm mới lịch.
const LiveTopicSessionEnded = "session_ended"

// closeLivekitRoom báo session_ended cho cả phòng rồi xoá phòng LiveKit (ngắt mọi người). Phòng chưa từng mở / đã xoá
// (not_found) là xong. Lỗi khác được ghi log và trả về để người gọi đánh dấu; không hoàn tác việc chốt ended ở DB.
func (s *LivestreamService) closeLivekitRoom(ctx context.Context, id uuid.UUID, roomName string) error {
	if s.livekitSvc == nil {
		return nil
	}
	payload, _ := json.Marshal(map[string]string{"type": LiveTopicSessionEnded, "session_id": id.String()})
	if err := s.livekitSvc.SendData(ctx, roomName, dto.SendDataDTO{Data: string(payload), Topic: LiveTopicSessionEnded}); err != nil && !isLivekitRoomNotFound(err) {
		log.Printf("[LIVEKIT] gửi session_ended vào phòng %s thất bại: %v", roomName, err)
	}
	if err := s.livekitSvc.DeleteRoom(ctx, roomName); err != nil && !isLivekitRoomNotFound(err) {
		log.Printf("[LIVEKIT] CẢNH BÁO: phiên %s đã chốt ended nhưng xoá phòng %s thất bại, người trong phòng có thể chưa bị ngắt: %v", id, roomName, err)
		return err
	}
	return nil
}

// deleteRoomLogged xoá phòng LiveKit của phiên mà không chặn thao tác đang làm (giữ hành vi cũ), nhưng ghi log lỗi kèm
// phòng, phiên và loại lỗi thay vì nuốt im lặng. Phòng không (còn) tồn tại là bình thường, không ghi.
func (s *LivestreamService) deleteRoomLogged(ctx context.Context, session *model.LivestreamSession, why string) {
	err := s.livekitSvc.DeleteRoom(ctx, session.RoomName)
	if err == nil || isLivekitRoomNotFound(err) {
		return
	}
	log.Printf("[LIVEKIT] xoá phòng %s của phiên %s (%s) thất bại, %s, LiveKit tại %s: %v", session.RoomName, session.ID, why,
		LivekitFailureReason(classifyLivekitError(err)), livekitAdminAddr(s.cfg), err)
}

// SetRecordingStopper: hàm dừng bản ghi đang mở của phiên (LivestreamRecordingService.StopAsSystem) cho EndAsSystem.
func (s *LivestreamService) SetRecordingStopper(stop func(ctx context.Context, sessionID uuid.UUID) error) {
	s.stopRecording = stop
}

// stopOpenRecording dừng bản ghi đang mở của phiên trước khi đóng phòng (kết thúc tay lẫn job nền). Không có bản ghi hay không
// có dịch vụ ghi hình là bình thường; lỗi khác chỉ ghi log để không chặn việc đóng phòng.
func (s *LivestreamService) stopOpenRecording(ctx context.Context, id uuid.UUID) {
	if s.stopRecording == nil {
		return
	}
	if err := s.stopRecording(ctx, id); err != nil && !errors.Is(err, ErrNoOpenRecording) && !errors.Is(err, ErrRecordingUnavailable) {
		log.Printf("[LIVE] dừng ghi hình phiên %s khi đóng phòng thất bại: %v", id, err)
	}
}

// EndAsSystem đóng phiên cho job nền (buổi học theo lịch hết giờ +15 phút), không có người gọi nên không xét quyền,
// không gọi từ handler. Phiên còn scheduled (phòng chưa từng mở được, vd LiveKit lỗi suốt buổi) hoặc live đều chốt
// ended; phiên đã kết thúc/huỷ thì không làm gì (chạy lại an toàn). Dừng ghi hình, báo session_ended và xoá phòng LiveKit
// (nếu còn), dọn Redis.
func (s *LivestreamService) EndAsSystem(ctx context.Context, id uuid.UUID) error {
	session, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return err
	}
	if session == nil || (session.Status != model.LivestreamStatusScheduled && session.Status != model.LivestreamStatusLive) {
		return nil
	}
	s.stopOpenRecording(ctx, id)
	if err := s.repo.EndSession(ctx, id); err != nil {
		return err
	}
	s.closeSessionPolls(ctx, id)
	// Phiên scheduled cũng có thể đã có phòng (mở rồi StartSession lỗi, token cũ tạo lại phòng): luôn thử xoá, not_found là xong.
	_ = s.closeLivekitRoom(ctx, id, session.RoomName)
	if s.redis != nil {
		s.redis.Del(ctx, livestreamJoinedKey(id))
	}
	// Hết giờ tự đóng: người đang mở trang lịch cũng phải thấy buổi đã kết thúc (không còn nút "Vào phòng").
	s.broadcastSessionEnded(ctx, session)
	return nil
}

// SetSessionEndedBroadcaster đăng ký hàm báo (socket) cho người trong lớp khi một buổi live kết thúc; nil (test) = không báo.
func (s *LivestreamService) SetSessionEndedBroadcaster(fn func(ctx context.Context, session *model.LivestreamSession)) {
	s.sessionEndedBroadcast = fn
}

func (s *LivestreamService) broadcastSessionEnded(ctx context.Context, session *model.LivestreamSession) {
	if s.sessionEndedBroadcast != nil && session != nil {
		s.sessionEndedBroadcast(ctx, session)
	}
}

// resolveJoinRole (finding review V3-6, issue #58; sua D1 vong 2) quyet dinh vai tro cua nguoi
// tham gia phien, dua tren QUAN HE THAT trong DB — khong bao gio dua tren gia tri client gui len:
//
//	teacher  : host phien, GV cua lop, instructor cua khoa chua lop, hoac nguoi day thay cua buoi hoc gan voi phien
//	student  : hoc sinh da enroll CHINH LOP cua phien
//	ErrNotSessionMember: khong co quan he nao o tren -> khong duoc vao phong
//
// D1 (issue #58 review vong 2, sua F-6): truoc day co them nhanh du phong enroll theo KHOA
// (Enrollment.GetByUserAndCourse) khi khong phai hoc sinh CUA LOP — khien hoc sinh lop B (cung
// khoa) join duoc phien cua lop A, doc/ghi chat va bang trang cua lop A. Phien luon gan mot lop
// cu the (session.ClassID NOT NULL trong model) nen fallback do khong con dieu kien de kich hoat
// dung: fallback Enrollment CHI con y nghia neu mot phien nao do KHONG gan lop
// (session.ClassID == uuid.Nil) — khong xay ra voi schema hien tai, giu lai de phong mo rong.
func (s *LivestreamService) resolveJoinRole(ctx context.Context, userID uuid.UUID, session *model.LivestreamSession) (model.ParticipantRole, error) {
	if userID == session.HostID {
		return model.ParticipantRoleTeacher, nil
	}

	if session.ClassID == uuid.Nil {
		if session.CourseID == nil {
			return "", ErrNotSessionMember
		}
		enrollment, err := s.enrollmentRepo.GetByUserAndCourse(ctx, userID, *session.CourseID)
		if err != nil {
			return "", fmt.Errorf("failed to verify course enrollment: %w", err)
		}
		if enrollment == nil {
			return "", ErrNotSessionMember
		}
		return model.ParticipantRoleStudent, nil
	}

	class, err := s.classRepo.GetByID(ctx, session.ClassID)
	if err != nil {
		return "", fmt.Errorf("failed to load class: %w", err)
	}
	if class == nil {
		// Lớp đã xoá mềm: lỗi chuẩn (404 ở handler), không phải một errors.New trùng chữ mà handler không nhận ra (500).
		return "", ErrClassNotFound
	}

	isTeacher, err := s.isClassTeacherOrInstructor(ctx, userID, class)
	if err != nil {
		return "", err
	}
	if isTeacher {
		return model.ParticipantRoleTeacher, nil
	}

	// Người dạy thay của buổi học gắn với phiên này vào phòng với vai giảng viên (không thêm vào teacher_classes).
	isSubstitute, err := hasOpenSubstituteForLivestream(ctx, s.classRepo, session.ID, userID, time.Now())
	if err != nil {
		return "", fmt.Errorf("failed to verify substitute teacher: %w", err)
	}
	if isSubstitute {
		return model.ParticipantRoleTeacher, nil
	}

	isStudent, err := s.classRepo.StudentClassExists(ctx, session.ClassID, userID)
	if err != nil {
		return "", fmt.Errorf("failed to verify class enrollment: %w", err)
	}
	if isStudent {
		return model.ParticipantRoleStudent, nil
	}

	return "", ErrNotSessionMember
}

// EnsureSessionMember (V3-6, issue #58; toi uu F-8 vong 2): tra ErrNotSessionMember neu userID
// khong co quan he gi voi phien — dung cho doc/ghi chat va bang trong mot phien (chi thanh vien
// phien do moi duoc tham gia). Day la duong NONG (chay tren MOI tin nhan chat, MOI su kien bang
// trang), nen chi tra loi CO/KHONG (khong can vai tro chinh xac nhu resolveJoinRole) qua MOT truy
// van gop IsUserRelatedToClass — tong cong 2 truy van (session + membership), thay vi toi da 4
// truy van rieng le cua duong Join.
func (s *LivestreamService) EnsureSessionMember(ctx context.Context, sessionID, userID uuid.UUID) error {
	session, err := s.repo.GetByID(ctx, sessionID)
	if err != nil {
		return err
	}
	if session == nil {
		return ErrSessionNotFound
	}
	if err := s.partnerSessionGate(ctx, userID, session); err != nil {
		return err
	}
	if userID == session.HostID {
		return nil
	}

	// R2-2 (issue #58 review vong 3, BLOCKER): F-5 (vong 2) chi chan nguoi bi kick o duong Join —
	// EnsureSessionMember la cong gac cua chat gui/doc VA bang trang doc/ghi/broadcast, khong kiem
	// IsKicked, nen nguoi bi kick van gui chat va ghi bang binh thuong qua REST du da bi ngat khoi
	// LiveKit. Kiem TRUOC ca quan he lop — day la ly do tu choi cu the hon "khong phai thanh vien"
	// (ho VAN la thanh vien lop, chi la da bi kick khoi buoi hoc nay). Lam tang tu 2 len 3 truy
	// van cho duong khong phai host (session + participant + membership) — danh doi chap nhan
	// duoc vi day la loi CHAN MERGE, F-8 chi la toi uu "cang re cang tot" o vong truoc.
	participant, err := s.participantRepo.GetBySessionAndUser(ctx, sessionID, userID)
	if err != nil {
		return fmt.Errorf("failed to verify participant state: %w", err)
	}
	if participant != nil && participant.IsKicked {
		return ErrParticipantKicked
	}

	if session.ClassID == uuid.Nil {
		if session.CourseID == nil {
			return ErrNotSessionMember
		}
		enrollment, err := s.enrollmentRepo.GetByUserAndCourse(ctx, userID, *session.CourseID)
		if err != nil {
			return fmt.Errorf("failed to verify course enrollment: %w", err)
		}
		if enrollment == nil {
			return ErrNotSessionMember
		}
		return nil
	}

	related, err := s.classRepo.IsUserRelatedToClass(ctx, session.ClassID, userID)
	if err != nil {
		return fmt.Errorf("failed to verify session membership: %w", err)
	}
	if !related {
		// Người dạy thay chỉ là thành viên của phiên gắn với buổi của mình (không mở rộng IsUserRelatedToClass theo lớp).
		isSubstitute, err := hasOpenSubstituteForLivestream(ctx, s.classRepo, session.ID, userID, time.Now())
		if err != nil {
			return fmt.Errorf("failed to verify substitute teacher: %w", err)
		}
		if !isSubstitute {
			return ErrNotSessionMember
		}
	}
	return nil
}

// hasRoomAdminRights: quyền quản trị phòng LiveKit (kick/mute/xoá phòng trực tiếp qua token) chỉ cho người quản trị được
// phiên (host, admin, GV lớp, instructor khoá: canManageSession). Người dạy thay vào với vai teacher (publish đầy đủ) nhưng
// không được quản trị phòng, nên không thể vòng qua kiểm quyền REST của getManageableSession. Lỗi hạ tầng: không cấp quyền.
func (s *LivestreamService) hasRoomAdminRights(ctx context.Context, session *model.LivestreamSession, userID uuid.UUID, isAdmin bool, role model.ParticipantRole) bool {
	if role != model.ParticipantRoleTeacher {
		return false
	}
	if userID == session.HostID || isAdmin {
		return true
	}
	_, err := s.runSessionAccess(ctx, userID, false, session)
	return err == nil
}

// EnsureSessionManage (V3-6, issue #58): uy quyen cho canManageSession (host/GV lop/instructor
// khoa) — dung cho thao tac kiem duyet cua ChatService (ghim/xoa tin nhan cua NGUOI KHAC). Khong
// co nhanh admin (D2 chi ap dung cho quan tri PHIEN LIVE — End/Kick/Mute/khoa bang — khong mo
// rong sang kiem duyet chat).
func (s *LivestreamService) EnsureSessionManage(ctx context.Context, sessionID, userID uuid.UUID) error {
	_, err := s.getRunnableSession(ctx, userID, false, sessionID)
	return err
}

// ManageLiveSession: như EnsureSessionManage nhưng trả luôn phiên đã tải, để người gọi không tải lại lần nữa.
func (s *LivestreamService) ManageLiveSession(ctx context.Context, sessionID, userID uuid.UUID) (*model.LivestreamSession, error) {
	return s.getRunnableSession(ctx, userID, false, sessionID)
}

// participantGrant giữ quyền cam/mic mặc định; khóa bảng không tắt data channel.
func participantGrant(role model.ParticipantRole, whiteboardLocked bool) (canPublish, canSubscribe, canPublishData bool) {
	isManager := role == model.ParticipantRoleTeacher
	canPublish = isManager || role == model.ParticipantRoleStudent
	canSubscribe = true
	canPublishData = true
	return
}

// participantSources giữ chia sẻ màn hình riêng với quyền cam/mic mặc định.
func participantSources(role model.ParticipantRole, screenShare bool) []string {
	if role == model.ParticipantRoleTeacher {
		return nil
	}
	sources := []string{"camera", "microphone"}
	if screenShare {
		sources = append(sources, "screen_share", "screen_share_audio")
	}
	return sources
}

func (s *LivestreamService) Join(ctx context.Context, sessionID, userID uuid.UUID, isAdmin bool, _ dto.JoinLivestreamDTO) (*dto.ParticipantResponseDTO, error) {
	// V3-6 (issue #58): userID la nguoi goi THAT SU (access token), khong con lay tu body.
	session, err := s.repo.GetByID(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if session == nil {
		return nil, ErrSessionNotFound
	}

	// V3-6 (issue #58): chi nguoi co quan he that voi phien moi vao duoc, va vai tro do SERVER
	// suy ra tu quan he do (khong nhan tu body). Kiem TRUOC trang thai/suc chua: nguoi ngoai (vd phu
	// huynh) luon nhan 403, khong duoc biet qua 409 SESSION_ENDED/phong day rang phien ton tai va dang
	// o trang thai nao. Thu tu loi cua thanh vien hop le giu nguyen (trang thai -> kick -> suc chua).
	role, err := s.resolveJoinRole(ctx, userID, session)
	if err != nil {
		if !isAdmin {
			return nil, err
		}
		// D2/D3 (issue #58 review vong 2): admin he thong giam sat duoc phien du khong phai
		// thanh vien lop — cap quyen tuong duong giao vien (chi de xem/quan tri, khong phai vi
		// admin "hoc" lop nay).
		role = model.ParticipantRoleTeacher
		log.Printf("[ADMIN-ACTION] user=%s tham gia phien=%s voi tu cach giam sat (khong phai thanh vien lop)", userID, sessionID)
	}

	// Phí sàn: lớp của đối tác đang hết hạn -> không ai (trừ admin) vào phòng, kể cả host / giảng viên.
	if !isAdmin {
		if err := s.partnerSessionGate(ctx, userID, session); err != nil {
			return nil, err
		}
	}

	// Phiên đã kết thúc/huỷ không cấp token; chưa live chỉ vào được từ 15 phút trước giờ hẹn (mọi vai trò).
	now := time.Now()
	if err := checkJoinable(session, userID == session.HostID, now); err != nil {
		return nil, err
	}
	// Buổi lẻ (không gắn buổi học) đóng cứng ở E + 15 phút kể cả khi job đóng phòng chạy trễ; token cấp ra hết hạn đúng
	// mốc đó. Buổi gắn buổi học do job của buổi học quản (có hoãn đóng khi host còn trong phòng).
	tokenTTL, err := s.oneOffJoinTTL(ctx, session, now)
	if err != nil {
		return nil, err
	}

	// F-5 (issue #58 review vong 2): nguoi da bi kick khoi PHIEN NAY khong duoc vao lai (ho VAN la
	// hoc sinh cua lop nen qua duoc buoc thanh vien o tren, chi la da bi kick khoi buoi hoc nay).
	existing, err := s.participantRepo.GetBySessionAndUser(ctx, sessionID, userID)
	if err != nil {
		return nil, err
	}
	if existing != nil && existing.IsKicked {
		return nil, ErrParticipantKicked
	}

	// Phòng đầy chỉ chặn người MỚI: người đang có mặt (mất mạng, tải lại trang, đổi thiết bị) đã được tính trong số
	// đếm nên vào lại không làm phòng đông thêm; host luôn vào được phòng của mình.
	if err := s.checkCapacity(ctx, session, userID, existing); err != nil {
		return nil, err
	}

	// Phiên chưa live mà đã qua checkJoinable: tạo phòng chuẩn trước khi cấp token (xem ensureEarlyJoinRoom).
	if err := s.ensureEarlyJoinRoom(ctx, session); err != nil {
		return nil, err
	}

	roomAdmin := s.hasRoomAdminRights(ctx, session, userID, isAdmin, role)
	canPublish, canSubscribe, canPublishData := participantGrant(role, session.Settings.WhiteboardLocked)
	displayName, err := s.participantDisplayName(ctx, userID)
	if err != nil {
		return nil, err
	}

	// Đã từng vào phiên (đang có mặt hoặc đã rời) thì dùng lại đúng dòng cũ, không tạo dòng mới; người lạ thì tạo, và hai
	// request đến cùng lúc chỉ một bên tạo được (CreateIfAbsent), bên thua đọc lại dòng của bên thắng.
	isNew := false
	if existing == nil {
		candidate := &model.Participant{SessionID: sessionID, UserID: userID, Role: role, IsActive: true}
		created, err := s.participantRepo.CreateIfAbsent(ctx, candidate)
		if err != nil {
			return nil, err
		}
		if created {
			isNew, existing = true, candidate
		} else if existing, err = s.participantRepo.GetBySessionAndUser(ctx, sessionID, userID); err != nil {
			return nil, err
		} else if existing == nil {
			return nil, errors.New("participant row vanished after concurrent join")
		} else if existing.IsKicked {
			return nil, ErrParticipantKicked
		}
	}
	if !isNew {
		// Đổi vai (vd host vào lại): chỉ ghi cột role và chỉ khi chưa bị kick. Không ghi lại cả dòng đã đọc, vì như vậy một
		// lệnh kick xen vào giữa lần đọc và lần ghi này sẽ bị xoá mất.
		if existing.Role != role {
			applied, err := s.participantRepo.UpdateRole(ctx, existing.ID, role)
			if err != nil {
				return nil, err
			}
			if !applied {
				return nil, ErrParticipantKicked
			}
			existing.Role = role
		}
		// Đã rời (POST /leave) rồi vào lại: đang có mặt trở lại, xoá mốc rời cũ. Không dòng nào được cập nhật nghĩa là dòng
		// vừa bị kick sau lần đọc ở trên: từ chối thay vì cấp token cho người đã bị kick.
		if existing.LeftAt != nil || !existing.IsActive {
			applied, err := s.participantRepo.SetRejoined(ctx, existing.ID)
			if err != nil {
				return nil, err
			}
			if !applied {
				return nil, ErrParticipantKicked
			}
			existing.IsActive, existing.LeftAt = true, nil
		}
	}

	res := s.toParticipantResponseDTO(existing)
	res.ID = existing.ID
	res.UserName = displayName
	res.HostID = session.HostID
	res.IsHost = userID == session.HostID
	res.CanManage = roomAdmin
	// V3-6 (issue #58): Identity PHAI la userID that (da xac thuc tu access token). Truoc day
	// lay req.UserID tu body nen token mang danh tinh cua nguoi khac neu client khai vay.
	token, err := s.livekitSvc.CreateJoinToken(ctx, session.RoomName, dto.JoinTokenDTO{
		Identity:          userID.String(),
		Name:              displayName,
		IsHost:            roomAdmin,
		CanPublish:        ptrBool(canPublish),
		CanPublishSources: participantSources(role, false),
		CanSubscribe:      ptrBool(canSubscribe),
		CanPublishData:    ptrBool(canPublishData),
		ValidFor:          tokenTTL,
		Attributes:        participantAttributes(role),
	})
	if err != nil {
		return nil, err
	}
	res.Token = token
	res.ServerURL = s.cfg.LivekitURL
	res.RoomName = session.RoomName
	if isNew {
		// tăng total viewers lên 1 đơn vị (chỉ lần đầu của mỗi người trong phiên)
		_ = s.analyticsRepo.IncrementTotalViewers(ctx, sessionID)
		s.updatePeakViewers(ctx, sessionID, session.RoomName)
	}

	// Track joined user in Redis for reminder filtering (TTL 24h as fallback cleanup)
	key := livestreamJoinedKey(sessionID)
	s.redis.SAdd(ctx, key, userID.String())
	s.redis.Expire(ctx, key, 24*time.Hour)
	return res, nil
}

func (s *LivestreamService) Leave(ctx context.Context, sessionID, userID uuid.UUID) error {
	// V3-6 (issue #58): userID la nguoi goi THAT SU (access token), khong con lay tu body — truoc
	// day bat ky ai cung co the da MOT NGUOI KHAC ra khoi phong bang cach khai user_id cua ho.
	participant, err := s.participantRepo.GetBySessionAndUser(ctx, sessionID, userID)
	if err != nil {
		return err
	}
	// Chỉ người đang có mặt mới rời được: người đã rời/bị kick không được dời mốc left_at hay xoá dấu kick.
	if participant == nil || !participant.IsActive {
		return ErrParticipantNotFound
	}

	return s.participantRepo.SetLeft(ctx, participant.ID)
}

func (s *LivestreamService) GetParticipants(ctx context.Context, userID uuid.UUID, isAdmin bool, sessionID uuid.UUID, page, pageSize int) ([]model.Participant, int64, error) {
	// F-1 (issue #58 review vong 2): truoc day khong kiem gi — bat ky user dang nhap nao cung
	// doc duoc roster (user_id, role, joined_at) cua phien bat ky.
	if !isAdmin {
		session, err := s.repo.GetByID(ctx, sessionID)
		if err != nil {
			return nil, 0, err
		}
		if session == nil {
			return nil, 0, errors.New("session not found")
		}
		if err := s.ensureMemberOfSession(ctx, userID, session); err != nil {
			return nil, 0, err
		}
	}
	participants, total, err := s.participantRepo.GetBySession(ctx, sessionID, page, pageSize)
	if err != nil {
		return nil, 0, err
	}
	for i := range participants {
		participants[i].UserName = userDisplayName(participants[i].User)
	}
	return participants, total, nil
}

func (s *LivestreamService) MuteParticipant(ctx context.Context, actorID uuid.UUID, isAdmin bool, sessionID, targetID uuid.UUID, source string) error {
	// V3-6 (issue #58): mute la thao tac quan tri — actorID (nguoi goi) phai la host/GV lop/
	// instructor khoa/admin; targetID la nguoi bi mute.
	session, err := s.getRunnableSession(ctx, actorID, isAdmin, sessionID)
	if err != nil {
		return err
	}

	participant, err := s.participantRepo.GetBySessionAndUser(ctx, sessionID, targetID)
	if err != nil {
		return err
	}
	if participant == nil {
		return ErrParticipantNotFound
	}

	if participant.IsKicked {
		return ErrParticipantKicked
	}
	if !participant.IsActive {
		return ErrParticipantNotFound // đã rời phòng: không còn track nào để tắt
	}
	role, err := s.resolveJoinRole(ctx, targetID, session)
	if err != nil {
		return err
	}
	if role != model.ParticipantRoleStudent {
		return ErrNotClassTeacher
	}
	trackSource := livekit.TrackSource_MICROPHONE
	switch source {
	case "", "microphone":
	case "camera":
		trackSource = livekit.TrackSource_CAMERA
	default:
		return errors.New("invalid media source")
	}
	err = s.livekitSvc.MutePublishedTracks(ctx, session.RoomName, targetID.String(), trackSource)
	return livekitCallFailure(s.cfg, "tắt cam/mic người tham gia", session.RoomName, err)
}

func (s *LivestreamService) KickParticipant(ctx context.Context, actorID uuid.UUID, isAdmin bool, sessionID, targetID uuid.UUID) error {
	// V3-6 (issue #58): kick la thao tac quan tri — actorID (nguoi goi) phai la host/GV lop/
	// instructor khoa/admin; targetID la nguoi bi da ra.
	session, err := s.getRunnableSession(ctx, actorID, isAdmin, sessionID)
	if err != nil {
		return err
	}

	// V3-7 (issue #58): chan tu-da HOST ra khoi phong cua chinh minh.
	if targetID == session.HostID {
		return ErrCannotKickHost
	}

	// F-5 (issue #58 review vong 2): ghi BEN trang thai bi kick — truoc day chi goi
	// RemoveParticipant (ngat ket noi realtime), khong doi gi trong DB, nen nguoi bi kick goi lai
	// POST /:id/join la vao lai duoc ngay (resolveJoinRole van thay dung quan he lop).
	// Ghi DB TRƯỚC khi ngắt LiveKit: ngược lại người bị đá khỏi phòng nhưng chưa có dấu kick sẽ gọi Join lại ngay và nhận
	// token mới trong khoảng hở giữa hai bước. Ngắt LiveKit lỗi thì kick vẫn còn hiệu lực và gọi lại sẽ ngắt tiếp.
	if err := s.markParticipantKicked(ctx, sessionID, targetID); err != nil {
		return err
	}
	// LiveKit trả not_found khi người đó không còn kết nối (đã rời, mất mạng) hoặc phòng video đã đóng: dấu kick đã ghi
	// nên họ không vào lại được, không có gì để ngắt nữa, coi là thành công thay vì báo 502 cho giáo viên.
	if err := s.livekitSvc.RemoveParticipant(ctx, session.RoomName, targetID.String()); err != nil && !isLivekitNotFound(err) {
		return livekitCallFailure(s.cfg, "mời người tham gia ra khỏi phòng", session.RoomName, err)
	}
	return nil
}

// markParticipantKicked ghi dấu kick bền cho (phiên, người). Dòng của người đã rời (is_active=false) vẫn phải được đánh
// dấu, không thì họ vào lại được; đã kick rồi thì giữ nguyên kicked_at/left_at đầu tiên. Người chưa từng vào (chưa có dòng)
// cũng bị chặn: chèn sẵn một dòng đã kick (vai học sinh, đúng vai họ sẽ có khi vào), nên Join sau đó thấy dòng và từ chối.
// CreateIfAbsent thua (Join đồng thời vừa tạo dòng) thì đánh dấu dòng của bên thắng.
func (s *LivestreamService) markParticipantKicked(ctx context.Context, sessionID, targetID uuid.UUID) error {
	participant, err := s.participantRepo.GetBySessionAndUser(ctx, sessionID, targetID)
	if err != nil {
		return err
	}
	inserted := false
	if participant == nil {
		now := time.Now()
		candidate := &model.Participant{
			SessionID: sessionID, UserID: targetID, Role: model.ParticipantRoleStudent,
			JoinedAt: now, LeftAt: &now, IsKicked: true, KickedAt: &now,
		}
		created, err := s.participantRepo.CreateIfAbsent(ctx, candidate)
		if err != nil {
			return err
		}
		if created {
			participant, inserted = candidate, true
		} else if participant, err = s.participantRepo.GetBySessionAndUser(ctx, sessionID, targetID); err != nil {
			return err
		} else if participant == nil {
			return errors.New("participant row vanished after concurrent kick")
		}
	}
	// is_active có default true nên INSERT với false vẫn ra true: MarkKicked đưa dòng vừa chèn về đúng trạng thái đã rời.
	if inserted || !participant.IsKicked {
		return s.participantRepo.MarkKicked(ctx, participant.ID)
	}
	return nil
}

func (s *LivestreamService) LockWhiteboard(ctx context.Context, actorID uuid.UUID, isAdmin bool, sessionID uuid.UUID, locked bool) error {
	// V3-6 (issue #58): khoa/mo bang la thao tac quan tri.
	session, err := s.getRunnableSession(ctx, actorID, isAdmin, sessionID)
	if err != nil {
		return err
	}

	session.Settings.WhiteboardLocked = locked
	// Gộp vào metadata hiện có thay vì ghi đè: phòng còn các khoá khác (vd ai_notes) không được mất.
	settingsJSON, _ := json.Marshal(session.Settings)
	var settingsPatch map[string]any
	_ = json.Unmarshal(settingsJSON, &settingsPatch)
	if _, err := s.updateRoomMetadataMerged(ctx, session.RoomName, settingsPatch); err != nil {
		return livekitCallFailure(s.cfg, "khoá/mở bảng trắng", session.RoomName, err)
	}

	if err := s.repo.Update(ctx, session); err != nil {
		return err
	}

	// Khoa bang KHONG doi grant LiveKit cua ai (truoc day D3 tat CanPublishData cua moi hoc sinh,
	// lam hong gio tay/chat/xin chia se man hinh khi bang khoa). Chan ve dua vao metadata phong
	// vua cap nhat (client chan ve va bo qua su kien ve cua nguoi khong quan ly) va SaveSnapshot.
	return nil
}

func (s *LivestreamService) StartScreenShare(ctx context.Context, actorID uuid.UUID, isAdmin bool, sessionID, targetID uuid.UUID) error {
	session, err := s.getRunnableSession(ctx, actorID, isAdmin, sessionID)
	if err != nil {
		return err
	}
	// Thêm nguồn màn hình, giữ quyền cam/mic và trạng thái khóa bảng.
	role, roleErr := s.resolveJoinRole(ctx, targetID, session)
	if roleErr != nil {
		role = model.ParticipantRoleStudent // fallback an toan: khong ro vai tro thi coi quyen thap nhat
	}
	_, _, canPublishData := participantGrant(role, session.Settings.WhiteboardLocked)
	_, err = s.livekitSvc.UpdateParticipant(ctx, session.RoomName, targetID.String(), dto.UpdateParticipantDTO{
		CanPublish:        ptrBool(true),
		CanPublishSources: participantSources(role, true),
		CanPublishData:    ptrBool(canPublishData),
	})
	return livekitCallFailure(s.cfg, "cấp quyền chia sẻ màn hình", session.RoomName, err)
}

func (s *LivestreamService) StopScreenShare(ctx context.Context, actorID uuid.UUID, isAdmin bool, sessionID, targetID uuid.UUID) error {
	session, err := s.getRunnableSession(ctx, actorID, isAdmin, sessionID)
	if err != nil {
		return err
	}
	// Chỉ thu nguồn màn hình của học sinh; giữ nguyên cam/mic.
	role, roleErr := s.resolveJoinRole(ctx, targetID, session)
	if roleErr == nil && role == model.ParticipantRoleTeacher {
		return nil
	}
	if roleErr != nil {
		role = model.ParticipantRoleStudent
	}
	_, _, canPublishData := participantGrant(role, session.Settings.WhiteboardLocked)
	_, err = s.livekitSvc.UpdateParticipant(ctx, session.RoomName, targetID.String(), dto.UpdateParticipantDTO{
		CanPublish:        ptrBool(true),
		CanPublishSources: participantSources(role, false),
		CanPublishData:    ptrBool(canPublishData),
	})
	return livekitCallFailure(s.cfg, "thu quyền chia sẻ màn hình", session.RoomName, err)
}

// responseFor: DTO theo người xem (review L3). Buổi quá giờ chưa từng bắt đầu hiển thị "ended" cho mọi người, trừ CHỦ
// buổi (host) — họ vẫn Start được nên giữ "scheduled", và is_overdue=true ở cả hai để UI đánh dấu quá giờ. Giữ khớp với
// bộ lọc ?status= ở repository (livestreamStatusCondition).
func (s *LivestreamService) responseFor(session model.LivestreamSession, viewerID uuid.UUID) dto.LivestreamResponseDTO {
	// Chủ buổi KHÔNG còn được giữ "scheduled" sau mốc đóng phòng: buổi không bắt đầu được nữa (xem EffectiveStatus).
	_ = viewerID
	return s.toResponseDTO(session)
}

func (s *LivestreamService) toResponseDTO(session model.LivestreamSession) dto.LivestreamResponseDTO {
	var startedAt, endedAt *string
	if session.StartedAt != nil {
		t := session.StartedAt.Format(time.RFC3339)
		startedAt = &t
	}
	if session.EndedAt != nil {
		t := session.EndedAt.Format(time.RFC3339)
		endedAt = &t
	}

	settingsJSON, _ := json.Marshal(session.Settings)

	var scheduledAt *string
	if session.ScheduledAt != nil {
		t := session.ScheduledAt.Format(time.RFC3339)
		scheduledAt = &t
	}

	var scheduledEndAt *string
	if session.ScheduledEndAt != nil {
		t := session.ScheduledEndAt.Format(time.RFC3339)
		scheduledEndAt = &t
	}

	className, courseName := classCourseNames(session.Class, session.CourseID, session.Course)
	return dto.LivestreamResponseDTO{
		ID:              session.ID,
		Title:           session.Title,
		Description:     ptrToStr(session.Description),
		HostID:          session.HostID,
		ClassID:         session.ClassID,
		CourseID:        session.CourseID,
		ClassName:       className,
		CourseName:      courseName,
		LessonContentID: session.LessonContentID,
		RoomName:        session.RoomName,
		Status:          string(session.EffectiveStatus(time.Now())),
		IsOverdue:       session.IsOverdue(time.Now()),
		StartedAt:       startedAt,
		EndedAt:         endedAt,
		ScheduledAt:     scheduledAt,
		ScheduledEndAt:  scheduledEndAt,
		Location:        session.Location,
		MaxViewers:      session.MaxViewers,
		IsRecorded:      session.IsRecorded,
		Settings:        string(settingsJSON),
		CreatedAt:       session.CreatedAt.Format(time.RFC3339),
	}
}

func (s *LivestreamService) toParticipantResponseDTO(p *model.Participant) *dto.ParticipantResponseDTO {
	var leftAt *string
	if p.LeftAt != nil {
		t := p.LeftAt.Format(time.RFC3339)
		leftAt = &t
	}
	return &dto.ParticipantResponseDTO{
		ID:        p.ID,
		SessionID: p.SessionID,
		UserID:    p.UserID,
		Role:      string(p.Role),
		JoinedAt:  p.JoinedAt.Format(time.RFC3339),
		LeftAt:    leftAt,
		IsActive:  p.IsActive,
	}
}

func (s *LivestreamService) updatePeakViewers(ctx context.Context, sessionID uuid.UUID, roomName string) {
	participants, err := s.livekitSvc.ListParticipants(ctx, roomName)
	if err != nil || len(participants) == 0 {
		return
	}
	_ = s.analyticsRepo.UpdatePeakViewers(ctx, sessionID, len(participants))
}

func ptrBool(v bool) *bool {
	return &v
}

func ptrToStr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// SetPartnerGate nối kiểm tra khoá phí sàn cho Join (gọi một lần lúc khởi tạo).
func (s *LivestreamService) SetPartnerGate(g PartnerGate) { s.partnerGate = g }

// orgClassLockGate: phần tuỳ chọn của PartnerGate (PlatformFeeLock có) cho biết lớp bị khoá vì TỔ CHỨC chủ lớp hết hạn.
type orgClassLockGate interface {
	OrgClassLocked(ctx context.Context, classID uuid.UUID) bool
}

// partnerSessionGate: phiên thuộc lớp của đối tác đang hết hạn phí sàn -> học viên nhận ErrPartnerLocked, host nhận
// ErrPartnerFeeExpiredManage (vào phòng, chat, bảng trắng; đường đọc ensureMemberOfSession nới cho lớp tổ chức). Host
// cũng bị chặn ở đây vì đổi vai / rời tổ chức thì middleware không còn chặn host.
func (s *LivestreamService) partnerSessionGate(ctx context.Context, userID uuid.UUID, session *model.LivestreamSession) error {
	if s.partnerGate == nil || session == nil || !s.partnerGate.ClassLocked(ctx, session.ClassID) {
		return nil
	}
	if userID == session.HostID {
		return ErrPartnerFeeExpiredManage
	}
	return ErrPartnerLocked
}

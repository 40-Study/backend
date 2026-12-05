package service

// "Dạy ngay" (Postgres thật, LiveKit giả): buổi học thật bắt đầu từ bây giờ, phòng mở ngay, lặp lại không tạo thêm, và quyền
// giống hệt tạo buổi học.

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func newStartNowFixture(t *testing.T, now time.Time) (*liveRoomFixture, *ClassStartNowService) {
	t.Helper()
	f, rooms := newClassSessionLiveRoomFixture(t)
	sched := NewScheduleService(repository.NewScheduleRepository(f.db), repository.NewClassRepository(f.db), repository.NewCourseRepository(f.db), nil, nil)
	f.svc.SetClassSessionRooms(rooms) // như app.go: kết thúc phòng tay chốt buổi học gắn với phòng
	svc := NewClassStartNowService(f.db, sched, rooms)
	svc.now = func() time.Time { return now }
	rooms.now = svc.now
	return f, svc
}

func (f *liveRoomFixture) sessionCount() int64 {
	var n int64
	f.db.Model(&model.ClassSession{}).Where("class_id = ?", f.classID).Count(&n)
	return n
}

func TestStartNow_CreatesRealSessionAndOpensRoom_Postgres(t *testing.T) {
	now := liveRoomNow.Add(37 * time.Second) // 10:00:37 -> bắt đầu 10:00
	f, svc := newStartNowFixture(t, now)
	ctx := context.Background()
	// Học viên chỉ thấy lớp của khoá cohort trên lịch khi có ghi danh khoá (luật của lịch, không phải của "Dạy ngay").
	var class model.Class
	if err := f.db.First(&class, "id = ?", f.classID).Error; err != nil || class.CourseID == nil {
		t.Fatalf("lớp của fixture phải gắn khoá: %v", err)
	}
	if err := f.db.Model(&model.Course{}).Where("id = ?", *class.CourseID).Update("delivery_mode", "cohort").Error; err != nil {
		t.Fatal(err)
	}
	mustCreate(t, f.db, &model.Enrollment{UserID: f.student, CourseID: *class.CourseID})

	out, err := svc.StartNow(ctx, f.classID, f.teacher, false, dto.StartClassNowDTO{DurationMinutes: 90, Topic: "Ôn tập giữa kỳ"})
	if err != nil {
		t.Fatal(err)
	}
	if out.AlreadyRunning || out.ClassID != f.classID || out.Date != "2031-03-04" || out.StartTime != "10:00" || out.EndTime != "11:30" ||
		out.JoinURL != "/rooms/"+out.LivestreamID.String() || out.RoomName == "" {
		t.Fatalf("phản hồi sai: %+v", out)
	}
	cs := reloadClassSession(t, f, out.SessionID)
	if cs.Topic == nil || *cs.Topic != "Ôn tập giữa kỳ" || cs.Status != model.SessionScheduled || cs.LivestreamSession == nil {
		t.Fatalf("buổi phải có chủ đề và phiên live: %+v", cs)
	}
	live := cs.LivestreamSession
	if live.ID != out.LivestreamID || live.Status != model.LivestreamStatusLive || live.HostID != f.teacher {
		t.Fatalf("phòng phải live ngay, host là giảng viên của lớp: %+v", live)
	}
	notices := roomOpenedNotices(t, f)
	for _, who := range []uuid.UUID{f.teacher, f.student} {
		if len(notices[who]) != 1 || *notices[who][0].ReferenceID != live.ID {
			t.Fatalf("giảng viên và học viên nhận đúng 1 thông báo phòng đã mở: %+v", notices[who])
		}
	}
	if _, err := f.svc.Join(ctx, live.ID, f.student, false, dto.JoinLivestreamDTO{}); err != nil {
		t.Fatalf("học viên vào phòng: %v", err)
	}
	// Buổi nằm trên lịch của giảng viên và của học viên, kèm phòng đang live.
	sched := svc.schedule
	for _, who := range []struct {
		id   uuid.UUID
		role string
	}{{f.teacher, "TEACHER"}, {f.student, "STUDENT"}} {
		tt, err := sched.GetMyTimetableWithSessions(ctx, who.id, who.role, liveRoomNow.AddDate(0, 0, -1), liveRoomNow.AddDate(0, 0, 1), dto.TimetableOrgFilter{})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, e := range tt.Entries {
			if e.SessionID != nil && *e.SessionID == out.SessionID {
				found = e.LivestreamStatus != nil && *e.LivestreamStatus == "live"
			}
		}
		if !found {
			t.Fatalf("%s phải thấy buổi vừa mở trên lịch với phòng live", who.role)
		}
	}
	// Mặc định 60 phút khi không gửi thời lượng (lớp khác ngày để khỏi trùng).
	f2, svc2 := newStartNowFixture(t, now)
	def, err := svc2.StartNow(ctx, f2.classID, f2.teacher, false, dto.StartClassNowDTO{})
	if err != nil || def.EndTime != "11:00" {
		t.Fatalf("mặc định 60 phút: %+v, %v", def, err)
	}
}

func TestStartNow_IsIdempotentOnRepeatAndConcurrentClicks_Postgres(t *testing.T) {
	f, svc := newStartNowFixture(t, liveRoomNow)
	ctx := context.Background()
	results := make([]*dto.StartClassNowResponseDTO, 6)
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := svc.StartNow(ctx, f.classID, f.teacher, false, dto.StartClassNowDTO{})
			if err != nil {
				t.Errorf("lần bấm %d: %v", i, err)
				return
			}
			results[i] = out
		}()
	}
	wg.Wait()
	if t.Failed() {
		return
	}
	for _, r := range results {
		if r.SessionID != results[0].SessionID || r.LivestreamID != results[0].LivestreamID {
			t.Fatalf("mọi lần bấm phải ra cùng một buổi và một phòng: %+v vs %+v", r, results[0])
		}
	}
	again, err := svc.StartNow(ctx, f.classID, f.teacher, false, dto.StartClassNowDTO{DurationMinutes: 30})
	if err != nil || !again.AlreadyRunning || again.SessionID != results[0].SessionID || again.EndTime != "11:00" {
		t.Fatalf("bấm lại phải trả buổi đang chạy (giữ nguyên giờ cũ): %+v, %v", again, err)
	}
	var lives int64
	f.db.Model(&model.LivestreamSession{}).Where("class_id = ?", f.classID).Count(&lives)
	if f.sessionCount() != 1 || lives != 1 {
		t.Fatalf("chỉ một buổi và một phiên live, có %d buổi, %d phiên", f.sessionCount(), lives)
	}
	for who, n := range roomOpenedNotices(t, f) {
		if len(n) != 1 {
			t.Fatalf("%s nhận %d thông báo, muốn 1", who, len(n))
		}
	}
}

func TestStartNow_OverlapRules_Postgres(t *testing.T) {
	f, svc := newStartNowFixture(t, liveRoomNow)
	ctx := context.Background()
	// Buổi theo lịch đang diễn ra (09:30-10:30): trả buổi đó và mở phòng của nó, không tạo buổi mới.
	running := classSessionAt(f, 1, "09:30", "10:30", nil)
	out, err := svc.StartNow(ctx, f.classID, f.teacher, false, dto.StartClassNowDTO{})
	if err != nil || out.SessionID != running.ID || !out.AlreadyRunning || out.StartTime != "09:30" || f.sessionCount() != 1 {
		t.Fatalf("buổi đang diễn ra phải được dùng lại: %+v, %v", out, err)
	}
	if got := reloadClassSession(t, f, running.ID); got.LivestreamSession == nil || got.LivestreamSession.Status != model.LivestreamStatusLive {
		t.Fatalf("phòng của buổi đang diễn ra phải được mở ngay: %+v", got.LivestreamSession)
	}

	// Buổi SẮP diễn ra trùng khung 60 phút: giữ luật trùng giờ của tạo buổi, không tạo gì.
	f2, svc2 := newStartNowFixture(t, liveRoomNow)
	classSessionAt(f2, 1, "10:30", "11:30", nil)
	if _, err := svc2.StartNow(ctx, f2.classID, f2.teacher, false, dto.StartClassNowDTO{}); !errors.Is(err, ErrSessionOverlap) || f2.sessionCount() != 1 {
		t.Fatalf("trùng buổi sắp diễn ra phải là ErrSessionOverlap và không tạo buổi, nhận %v (%d buổi)", err, f2.sessionCount())
	} else if code := knownCode(err); code != "ERR_START_NOW_CLASS_OVERLAP" {
		t.Fatalf("trùng buổi của chính lớp: muốn ERR_START_NOW_CLASS_OVERLAP, nhận %q", code)
	}
	// Rút ngắn xuống 30 phút thì vừa khít trước buổi sau.
	if out, err := svc2.StartNow(ctx, f2.classID, f2.teacher, false, dto.StartClassNowDTO{DurationMinutes: 30}); err != nil || out.EndTime != "10:30" {
		t.Fatalf("30 phút vừa khít trước buổi 10:30: %+v, %v", out, err)
	}
	// Buổi đã huỷ không tính là đang diễn ra.
	f3, svc3 := newStartNowFixture(t, liveRoomNow)
	cancelled := classSessionAt(f3, 1, "09:30", "10:30", nil)
	f3.db.Model(&cancelled).Update("status", model.SessionCancelled)
	if out, err := svc3.StartNow(ctx, f3.classID, f3.teacher, false, dto.StartClassNowDTO{}); err != nil || out.SessionID == cancelled.ID || out.AlreadyRunning {
		t.Fatalf("buổi đã huỷ không được dùng lại: %+v, %v", out, err)
	}
}

func TestStartNow_OnlyClassManagersAndOpenableClasses_Postgres(t *testing.T) {
	f, svc := newStartNowFixture(t, liveRoomNow)
	ctx := context.Background()
	outsider := f.user("Giảng viên lớp khác")
	for name, who := range map[string]uuid.UUID{"học viên của lớp": f.student, "giảng viên lớp khác": outsider, "người lạ": uuid.New()} {
		if out, err := svc.StartNow(ctx, f.classID, who, false, dto.StartClassNowDTO{}); err == nil || out != nil {
			t.Fatalf("%s không được mở phòng: %+v", name, out)
		}
	}
	if f.sessionCount() != 0 {
		t.Fatalf("bị từ chối thì không được tạo buổi, có %d", f.sessionCount())
	}
	for _, minutes := range []int{-5, 10, 29, 241, 1000} {
		if _, err := svc.StartNow(ctx, f.classID, f.teacher, false, dto.StartClassNowDTO{DurationMinutes: minutes}); err == nil {
			t.Fatalf("thời lượng %d phút phải bị từ chối", minutes)
		}
	}
	f.db.Model(&model.Class{}).Where("id = ?", f.classID).Update("status", "draft")
	if _, err := svc.StartNow(ctx, f.classID, f.teacher, false, dto.StartClassNowDTO{}); !errors.Is(err, errStartNowClassInactive) {
		t.Fatalf("lớp chưa hoạt động: %v", err)
	}
	f.db.Model(&model.Class{}).Where("id = ?", f.classID).Update("status", "archived")
	if _, err := svc.StartNow(ctx, f.classID, f.teacher, false, dto.StartClassNowDTO{}); err == nil {
		t.Fatal("lớp đã lưu trữ không mở được")
	}
	if f.sessionCount() != 0 {
		t.Fatalf("không buổi nào được tạo, có %d", f.sessionCount())
	}
}

func TestStartNow_LiveKitDownKeepsSessionAndRetrySucceeds_Postgres(t *testing.T) {
	f, svc := newStartNowFixture(t, liveRoomNow)
	ctx := context.Background()
	f.lk.createRoomErr = errors.New("livekit unreachable")
	_, err := svc.StartNow(ctx, f.classID, f.teacher, false, dto.StartClassNowDTO{})
	var known *apperr.KnownError
	if !errors.As(err, &known) || known.Code != "ERR_ROOM_NOT_OPEN" || known.Fields["reason"] != LivekitReasonRequestFailed {
		t.Fatalf("LiveKit lỗi: muốn ERR_ROOM_NOT_OPEN kèm reason, nhận %v", err)
	}
	if f.sessionCount() != 1 {
		t.Fatalf("buổi vẫn được giữ để thử lại, có %d", f.sessionCount())
	}
	f.lk.createRoomErr = nil
	out, err := svc.StartNow(ctx, f.classID, f.teacher, false, dto.StartClassNowDTO{})
	if err != nil || !out.AlreadyRunning || f.sessionCount() != 1 {
		t.Fatalf("thử lại phải mở phòng của đúng buổi cũ: %+v, %v (%d buổi)", out, err, f.sessionCount())
	}
	if got := reloadClassSession(t, f, out.SessionID); got.LivestreamSession == nil || got.LivestreamSession.Status != model.LivestreamStatusLive {
		t.Fatalf("phòng phải live sau khi thử lại: %+v", got.LivestreamSession)
	}
}

func TestStartNow_NearMidnightClampsOrRefuses_Postgres(t *testing.T) {
	ctx := context.Background()
	f, svc := newStartNowFixture(t, time.Date(2031, 3, 4, 23, 40, 10, 0, sessionDayZone))
	out, err := svc.StartNow(ctx, f.classID, f.teacher, false, dto.StartClassNowDTO{DurationMinutes: 120})
	if err != nil || out.StartTime != "23:40" || out.EndTime != "23:59" || out.Date != "2031-03-04" {
		t.Fatalf("sát nửa đêm phải cắt ở 23:59: %+v, %v", out, err)
	}
	f2, svc2 := newStartNowFixture(t, time.Date(2031, 3, 4, 23, 50, 0, 0, sessionDayZone))
	if _, err := svc2.StartNow(ctx, f2.classID, f2.teacher, false, dto.StartClassNowDTO{}); !errors.Is(err, errStartNowTooLate) || f2.sessionCount() != 0 {
		t.Fatalf("còn dưới 15 phút trong ngày phải bị từ chối và không tạo buổi: %v (%d buổi)", err, f2.sessionCount())
	}
}

// Phòng của buổi còn đang diễn ra bị kết thúc bằng cách khác (không phải nút "Kết thúc buổi học", vd phiên bị đóng): bấm "Dạy ngay"
// lại mở phòng MỚI cho đúng buổi đó (không 503 mãi mãi, không tạo buổi thứ hai), phòng cũ giữ nguyên trạng thái đã kết thúc.
func TestStartNow_ReopensAFreshRoomWhenTheRoomEndedButTheSessionDidNot_Postgres(t *testing.T) {
	f, svc := newStartNowFixture(t, liveRoomNow)
	ctx := context.Background()
	first, err := svc.StartNow(ctx, f.classID, f.teacher, false, dto.StartClassNowDTO{})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.repo.EndSession(ctx, first.LivestreamID); err != nil {
		t.Fatalf("đóng phiên: %v", err)
	}
	if cs := reloadClassSession(t, f, first.SessionID); cs.Status != model.SessionScheduled {
		t.Fatalf("buổi còn scheduled khi chỉ phiên bị đóng: %+v", cs)
	}
	second, err := svc.StartNow(ctx, f.classID, f.teacher, false, dto.StartClassNowDTO{})
	if err != nil {
		t.Fatalf("bấm lại sau khi kết thúc phòng: %v", err)
	}
	if second.SessionID != first.SessionID || second.LivestreamID == first.LivestreamID || !second.AlreadyRunning || f.sessionCount() != 1 {
		t.Fatalf("phải mở phòng mới cho đúng buổi cũ: %+v / %+v (%d buổi)", first, second, f.sessionCount())
	}
	var old, fresh model.LivestreamSession
	f.db.First(&old, "id = ?", first.LivestreamID)
	f.db.First(&fresh, "id = ?", second.LivestreamID)
	if old.Status != model.LivestreamStatusEnded || fresh.Status != model.LivestreamStatusLive || fresh.HostID != f.teacher {
		t.Fatalf("phòng cũ đã kết thúc, phòng mới live: %s / %s", old.Status, fresh.Status)
	}
	if _, err := f.svc.Join(ctx, fresh.ID, f.student, false, dto.JoinLivestreamDTO{}); err != nil {
		t.Fatalf("học viên vào phòng mới: %v", err)
	}
	// Bấm thêm lần nữa: dùng lại phòng mới, không tạo phòng thứ ba.
	third, err := svc.StartNow(ctx, f.classID, f.teacher, false, dto.StartClassNowDTO{})
	if err != nil || third.LivestreamID != second.LivestreamID {
		t.Fatalf("phòng mới còn live thì dùng lại: %+v, %v", third, err)
	}
}

// Chủ khoá bấm cho lớp chưa có giảng viên nào: 409 rõ ràng, không tạo buổi; có giảng viên rồi thì mở được.
func TestStartNow_ClassWithoutTeacherIsAClearConflict_Postgres(t *testing.T) {
	f, svc := newStartNowFixture(t, liveRoomNow)
	ctx := context.Background()
	f.db.Where("class_id = ?", f.classID).Delete(&model.TeacherClass{})
	if _, err := svc.StartNow(ctx, f.classID, f.instructor, false, dto.StartClassNowDTO{}); !errors.Is(err, errStartNowNoHost) || f.sessionCount() != 0 {
		t.Fatalf("lớp không giảng viên: muốn ERR_CLASS_NO_TEACHER và không tạo buổi, nhận %v (%d buổi)", err, f.sessionCount())
	}
	mustCreate(t, f.db, &model.TeacherClass{TeacherID: f.teacher, ClassID: f.classID})
	if out, err := svc.StartNow(ctx, f.classID, f.instructor, false, dto.StartClassNowDTO{}); err != nil || out.AlreadyRunning {
		t.Fatalf("có giảng viên thì chủ khoá mở được phòng: %+v, %v", out, err)
	}
}

func knownCode(err error) string {
	var known *apperr.KnownError
	if errors.As(err, &known) {
		return known.Code
	}
	return ""
}

// Trùng giờ với buổi của giảng viên ở LỚP KHÁC: mã riêng (rút ngắn thời lượng không giúp được), không tạo buổi.
func TestStartNow_TeacherBusyInAnotherClassHasItsOwnCode_Postgres(t *testing.T) {
	f, svc := newStartNowFixture(t, liveRoomNow)
	ctx := context.Background()
	other := model.Class{Name: "Lớp khác " + uuid.NewString()[:8], Status: "active"}
	mustCreate(t, f.db, &other)
	mustCreate(t, f.db, &model.TeacherClass{TeacherID: f.teacher, ClassID: other.ID})
	busy := model.ClassSession{ClassID: other.ID, SessionNumber: 1, Date: time.Date(2031, 3, 4, 0, 0, 0, 0, sessionDayZone),
		StartTime: "10:30", EndTime: "11:30", Status: model.SessionScheduled}
	mustCreate(t, f.db, &busy)
	// Người bấm là chủ lớp (người tạo): không dạy và không xem được lớp kia, nên báo trùng giờ mà không lộ tên lớp.
	owner := f.user("Chủ lớp")
	if err := f.db.Model(&model.Class{}).Where("id = ?", f.classID).Update("created_by", owner).Error; err != nil {
		t.Fatal(err)
	}
	_, err := svc.StartNow(ctx, f.classID, owner, false, dto.StartClassNowDTO{})
	if !errors.Is(err, ErrSessionOverlap) || knownCode(err) != "ERR_START_NOW_TEACHER_OVERLAP" || f.sessionCount() != 0 ||
		!strings.Contains(err.Error(), "10:30–11:30") {
		t.Fatalf("giảng viên bận lớp khác: muốn ERR_START_NOW_TEACHER_OVERLAP và không tạo buổi, nhận %v (%q, %d buổi)", err, knownCode(err), f.sessionCount())
	}
	if strings.Contains(err.Error(), other.Name) || !strings.Contains(err.Error(), "một lớp khác") {
		t.Fatalf("không được lộ tên lớp người bấm không xem được: %v", err)
	}
	// Chính giảng viên bận dạy lớp kia nên xem được: tên lớp được nêu, không lặp chữ "lớp" khi tên đã mở đầu bằng "Lớp".
	_, err = svc.StartNow(ctx, f.classID, f.teacher, false, dto.StartClassNowDTO{})
	if knownCode(err) != "ERR_START_NOW_TEACHER_OVERLAP" || f.sessionCount() != 0 ||
		!strings.Contains(err.Error(), "dạy "+other.Name+" lúc") || strings.Contains(strings.ToLower(err.Error()), "lớp lớp") {
		t.Fatalf("người xem được lớp kia phải thấy tên lớp đúng một chữ \"lớp\": %v", err)
	}
	// Rút ngắn xuống 30 phút thì hết trùng.
	if out, err := svc.StartNow(ctx, f.classID, f.teacher, false, dto.StartClassNowDTO{DurationMinutes: 30}); err != nil || out.EndTime != "10:30" {
		t.Fatalf("30 phút vừa khít trước buổi 10:30: %+v, %v", out, err)
	}
}

// Bug Discord "Dạy ngay → phòng chưa mở, lát sau vẫn vào được": 503 mang session_id của buổi đã tạo; "Thử mở lại" gửi session_id
// mở phòng của đúng buổi đó (không tạo buổi thứ hai). Trong lúc phòng chưa mở, vào phòng không được cấp token (LiveKit lỗi thì
// trả lỗi, không để LiveKit tự tạo phòng với cấu hình mặc định); buổi không còn diễn ra thì 409 ERR_START_NOW_SESSION_GONE.
func TestStartNow_RetryWithSessionIDOpensTheSameSession_Postgres(t *testing.T) {
	f, svc := newStartNowFixture(t, liveRoomNow.Add(20*time.Second))
	ctx := context.Background()
	f.lk.createRoomErr = errors.New("livekit unreachable")
	_, err := svc.StartNow(ctx, f.classID, f.teacher, false, dto.StartClassNowDTO{})
	var known *apperr.KnownError
	if !errors.As(err, &known) || known.Code != "ERR_ROOM_NOT_OPEN" {
		t.Fatalf("muốn ERR_ROOM_NOT_OPEN, có %v", err)
	}
	rawID, _ := known.Fields["session_id"].(string)
	sessionID, perr := uuid.Parse(rawID)
	if perr != nil || f.sessionCount() != 1 {
		t.Fatalf("503 phải mang session_id của buổi đã tạo: %+v (%d buổi)", known.Fields, f.sessionCount())
	}
	if cs := reloadClassSession(t, f, sessionID); cs.LivestreamSession != nil {
		if rawLive, _ := known.Fields["livestream_id"].(string); rawLive != cs.LivestreamSession.ID.String() {
			t.Fatalf("livestream_id trong 503 phải là phòng đã gắn: %+v", known.Fields)
		}
		// Phòng chưa mở: vào phòng không được cấp token khi LiveKit vẫn lỗi.
		if _, err := f.svc.Join(ctx, cs.LivestreamSession.ID, f.student, false, dto.JoinLivestreamDTO{}); err == nil || f.lk.tokenCount() != 0 {
			t.Fatalf("phòng chưa mở được thì không cấp token: %v (%d token)", err, f.lk.tokenCount())
		}
	}

	f.lk.createRoomErr = nil
	out, err := svc.StartNow(ctx, f.classID, f.teacher, false, dto.StartClassNowDTO{SessionID: &sessionID})
	if err != nil || out.SessionID != sessionID || !out.AlreadyRunning || f.sessionCount() != 1 {
		t.Fatalf("thử mở lại phải mở phòng của đúng buổi cũ: %+v, %v (%d buổi)", out, err, f.sessionCount())
	}
	if got := reloadClassSession(t, f, sessionID); got.LivestreamSession == nil || got.LivestreamSession.Status != model.LivestreamStatusLive {
		t.Fatalf("phòng phải live sau khi thử lại: %+v", got.LivestreamSession)
	}

	// Buổi đã huỷ / không thuộc lớp / không tồn tại: 409, không tạo buổi mới.
	f.db.Model(&model.ClassSession{}).Where("id = ?", sessionID).Update("status", model.SessionCancelled)
	for _, id := range []uuid.UUID{sessionID, uuid.New()} {
		if _, err := svc.StartNow(ctx, f.classID, f.teacher, false, dto.StartClassNowDTO{SessionID: &id}); !errors.Is(err, errStartNowSessionGone) {
			t.Fatalf("buổi không còn diễn ra: muốn ERR_START_NOW_SESSION_GONE, có %v", err)
		}
	}
	if f.sessionCount() != 1 {
		t.Fatalf("thử mở lại không bao giờ tạo buổi mới, có %d buổi", f.sessionCount())
	}
}

// Buổi Dạy ngay có giờ bắt đầu làm tròn xuống phút hiện tại: không bắn nhắc "Đến giờ vào học" (đã có "Phòng học đã mở"). Buổi tạo
// trước giờ bắt đầu vẫn được nhắc như cũ.
func TestStartNow_NoStartTimeReminder_Postgres(t *testing.T) {
	now := liveRoomNow.Add(37 * time.Second)
	f, svc := newStartNowFixture(t, now)
	ctx := context.Background()
	out, err := svc.StartNow(ctx, f.classID, f.teacher, false, dto.StartClassNowDTO{})
	if err != nil {
		t.Fatal(err)
	}
	// Đồng hồ của fixture là giả (2031): đặt created_at bằng lúc bấm như ngoài đời.
	if err := f.db.Model(&model.ClassSession{}).Where("id = ?", out.SessionID).Update("created_at", now).Error; err != nil {
		t.Fatal(err)
	}
	// Buổi khác của lớp tạo từ trước, bắt đầu cùng lúc với lượt quét sau: vẫn được nhắc.
	other := classSessionAt(f, 9, "12:00", "13:00", nil)
	reminders := NewLessonReminderService(f.db, nil)
	for _, at := range []time.Time{now, now.Add(30 * time.Second), now.Add(90 * time.Second)} {
		if err := reminders.Sweep(ctx, at); err != nil {
			t.Fatal(err)
		}
	}
	count := func(ref uuid.UUID) int64 {
		var n int64
		f.db.Model(&model.Notification{}).Where("notification_type = ? AND reference_id = ?", "lesson_reminder", ref).Count(&n)
		return n
	}
	if n := count(out.SessionID); n != 0 {
		t.Fatalf("buổi Dạy ngay không nhận nhắc nào, có %d", n)
	}
	if err := reminders.Sweep(ctx, time.Date(2031, 3, 4, 12, 0, 10, 0, sessionDayZone)); err != nil {
		t.Fatal(err)
	}
	if count(other.ID) == 0 {
		t.Fatal("buổi tạo trước giờ bắt đầu vẫn nhận 'Đến giờ vào học'")
	}
}

package service

// GD1 B1d (Postgres thật): gắn phòng học vào lớp/buổi, chặn trùng phòng (ERR_ROOM_BUSY), không xoá phòng đang dùng / chi
// nhánh còn phòng, lịch tổng gắn cờ trùng giảng viên (kể cả tổ chức khác, chỉ lộ id) và trùng phòng.

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type orgRoomEnv struct {
	*r5ClassEnv
	repo     *repository.OrgBranchRepository
	branches *OrgBranchService
	overview *OrgScheduleService
	day      string // ngày tương lai (YYYY-MM-DD) cho các buổi
}

func newOrgRoomEnv(t *testing.T) *orgRoomEnv {
	t.Helper()
	e := &orgRoomEnv{r5ClassEnv: newR5ClassEnv(t)}
	e.repo = repository.NewOrgBranchRepository(e.db)
	e.classes.WithRooms(e.repo)
	e.schedule.WithRooms(e.repo)
	e.branches = NewOrgBranchService(e.repo)
	e.overview = NewOrgScheduleService(e.repo)
	e.day = time.Now().In(vnZone).AddDate(0, 0, 10).Format("2006-01-02")
	return e
}

func (e *orgRoomEnv) room(t *testing.T, org uuid.UUID, name string) dto.OrgRoomResponseDTO {
	t.Helper()
	ctx := context.Background()
	b, err := e.branches.CreateBranch(ctx, org, dto.CreateOrgBranchDTO{Name: "CN " + name + " " + uuid.NewString()[:4]})
	if err != nil {
		t.Fatal(err)
	}
	r, err := e.branches.CreateRoom(ctx, org, dto.CreateOrgRoomDTO{BranchID: b.ID, Name: name})
	if err != nil {
		t.Fatal(err)
	}
	return *r
}

// orgAClassTaughtBy: lớp tổ chức A do teacher dạy (giảng viên khác nhau thì không trùng giảng viên).
func (e *orgRoomEnv) orgAClassTaughtBy(t *testing.T, teacher model.User) model.Class {
	t.Helper()
	class := model.Class{Name: "B1d " + uuid.NewString()[:6], Status: "active", OrganizationID: &e.orgA.ID}
	mustCreate(t, e.db, &class)
	mustCreate(t, e.db, &model.TeacherClass{TeacherID: teacher.ID, ClassID: class.ID, Role: "primary"})
	return class
}

func wantRoomCode(t *testing.T, op string, err error, code string) {
	t.Helper()
	var known *apperr.KnownError
	if !errors.As(err, &known) || known.Code != code {
		t.Fatalf("%s: err=%v, muốn mã %s", op, err, code)
	}
}

func TestOrgRoom_AssignValidation_Postgres(t *testing.T) {
	e := newOrgRoomEnv(t)
	ctx := context.Background()
	roomA, roomB := e.room(t, e.orgA.ID, "A101"), e.room(t, e.orgB.ID, "B101")
	inA, personal := e.classInOrgA(t), e.personalClassOfOrgMember(t)

	// Phòng của tổ chức khác: 400 ERR_ROOM_INVALID; lớp cá nhân: ERR_ROOM_ORG_CLASS_ONLY.
	_, err := e.classes.UpdateClass(ctx, inA.ID, e.systemAdmin.ID, true, dto.UpdateClassDTO{RoomID: &roomB.ID})
	wantRoomCode(t, "lớp A gắn phòng của B", err, ErrRoomInvalidCode)
	_, err = e.classes.UpdateClass(ctx, personal.ID, e.systemAdmin.ID, true, dto.UpdateClassDTO{RoomID: &roomA.ID})
	wantRoomCode(t, "lớp cá nhân gắn phòng", err, ErrRoomOrgClassOnlyCode)
	bogus := uuid.New()
	_, err = e.classes.UpdateClass(ctx, inA.ID, e.systemAdmin.ID, true, dto.UpdateClassDTO{RoomID: &bogus})
	wantRoomCode(t, "phòng không tồn tại", err, ErrRoomInvalidCode)

	// Phòng đúng tổ chức: được; chủ tổ chức A (quyền quản lý lớp) cũng gắn được.
	got, err := e.classes.UpdateClass(ctx, inA.ID, e.ownerA.ID, false, dto.UpdateClassDTO{RoomID: &roomA.ID})
	if err != nil || got.RoomID == nil || *got.RoomID != roomA.ID {
		t.Fatalf("gắn phòng A cho lớp A: %+v %v", got, err)
	}
	// Phòng ngưng hoạt động không gắn mới được.
	inactive := "inactive"
	roomA2 := e.room(t, e.orgA.ID, "A102")
	if _, err := e.branches.UpdateRoom(ctx, e.orgA.ID, roomA2.ID, dto.UpdateOrgRoomDTO{Status: &inactive}); err != nil {
		t.Fatal(err)
	}
	_, err = e.classes.UpdateClass(ctx, inA.ID, e.systemAdmin.ID, true, dto.UpdateClassDTO{RoomID: &roomA2.ID})
	wantRoomCode(t, "phòng ngưng hoạt động", err, ErrRoomInvalidCode)
	// Buổi của lớp A không gắn được phòng của B.
	_, err = e.schedule.CreateSession(ctx, inA.ID, e.systemAdmin.ID, true, dto.CreateClassSessionDTO{Date: e.day, StartTime: "08:00", EndTime: "09:00", RoomID: &roomB.ID})
	wantRoomCode(t, "buổi lớp A gắn phòng của B", err, ErrRoomInvalidCode)
	// Gỡ phòng.
	got, err = e.classes.UpdateClass(ctx, inA.ID, e.systemAdmin.ID, true, dto.UpdateClassDTO{ClearRoom: true})
	if err != nil || got.RoomID != nil {
		t.Fatalf("gỡ phòng: %+v %v", got, err)
	}

	// Tạo lớp tổ chức kèm phòng: phòng của tổ chức khác bị từ chối, phòng đúng tổ chức được lưu.
	_, err = e.classes.CreateClass(ctx, e.systemAdmin.ID, true, dto.CreateClassDTO{Name: "Lớp mới", OrganizationID: &e.orgA.ID, RoomID: &roomB.ID})
	wantRoomCode(t, "tạo lớp A với phòng B", err, ErrRoomInvalidCode)
	_, err = e.classes.CreateClass(ctx, e.systemAdmin.ID, true, dto.CreateClassDTO{Name: "Lớp cá nhân", RoomID: &roomA.ID})
	wantRoomCode(t, "tạo lớp cá nhân với phòng", err, ErrRoomOrgClassOnlyCode)
	created, err := e.classes.CreateClass(ctx, e.systemAdmin.ID, true, dto.CreateClassDTO{Name: "Lớp mới A", OrganizationID: &e.orgA.ID, RoomID: &roomA.ID})
	if err != nil || created.RoomID == nil || *created.RoomID != roomA.ID {
		t.Fatalf("tạo lớp A với phòng A: %+v %v", created, err)
	}
}

func TestOrgRoom_RoomBusyAndInUse_Postgres(t *testing.T) {
	e := newOrgRoomEnv(t)
	ctx := context.Background()
	room := e.room(t, e.orgA.ID, "A201")
	t1, t2, t3 := e.user("gv1"), e.user("gv2"), e.user("gv3")
	c1, c2, c3 := e.orgAClassTaughtBy(t, t1), e.orgAClassTaughtBy(t, t2), e.orgAClassTaughtBy(t, t3)

	s1, err := e.schedule.CreateSession(ctx, c1.ID, e.systemAdmin.ID, true, dto.CreateClassSessionDTO{Date: e.day, StartTime: "08:00", EndTime: "09:30", RoomID: &room.ID})
	if err != nil || s1.RoomID == nil {
		t.Fatalf("buổi 1 với phòng: %+v %v", s1, err)
	}
	// Lớp khác, giảng viên khác, cùng phòng, trùng giờ: 409 ERR_ROOM_BUSY.
	_, err = e.schedule.CreateSession(ctx, c2.ID, e.systemAdmin.ID, true, dto.CreateClassSessionDTO{Date: e.day, StartTime: "09:00", EndTime: "10:00", RoomID: &room.ID})
	wantRoomCode(t, "trùng phòng", err, ErrRoomBusyCode)
	if !strings.Contains(err.Error(), "A201") {
		t.Fatalf("câu báo trùng phòng phải nêu tên phòng A201: %q", err.Error())
	}
	// Nối tiếp (09:30) không trùng.
	s2, err := e.schedule.CreateSession(ctx, c2.ID, e.systemAdmin.ID, true, dto.CreateClassSessionDTO{Date: e.day, StartTime: "09:30", EndTime: "10:30", RoomID: &room.ID})
	if err != nil {
		t.Fatalf("buổi nối tiếp: %v", err)
	}
	// Dời buổi 2 vào giờ buổi 1: ERR_ROOM_BUSY.
	start := "08:30"
	_, err = e.schedule.UpdateSession(ctx, s2.ID, e.systemAdmin.ID, true, dto.UpdateClassSessionDTO{StartTime: &start})
	wantRoomCode(t, "dời vào giờ trùng phòng", err, ErrRoomBusyCode)
	// Gỡ phòng riêng của buổi 2 rồi dời: được (lớp 2 không có phòng mặc định).
	if _, err := e.schedule.UpdateSession(ctx, s2.ID, e.systemAdmin.ID, true, dto.UpdateClassSessionDTO{ClearRoom: true, StartTime: &start}); err != nil {
		t.Fatalf("gỡ phòng rồi dời: %v", err)
	}
	// Đặt lại phòng cho buổi 2 (đang trùng giờ buổi 1): ERR_ROOM_BUSY.
	_, err = e.schedule.UpdateSession(ctx, s2.ID, e.systemAdmin.ID, true, dto.UpdateClassSessionDTO{RoomID: &room.ID})
	wantRoomCode(t, "đặt phòng vào buổi trùng giờ", err, ErrRoomBusyCode)
	// Đặt phòng mặc định cho lớp 2: buổi sắp tới của lớp 2 (không có phòng riêng) trùng giờ buổi 1 -> ERR_ROOM_BUSY.
	_, err = e.classes.UpdateClass(ctx, c2.ID, e.systemAdmin.ID, true, dto.UpdateClassDTO{RoomID: &room.ID})
	wantRoomCode(t, "phòng mặc định của lớp trùng buổi khác", err, ErrRoomBusyCode)

	// Lớp 3 dùng phòng mặc định; buổi không có phòng riêng thừa hưởng phòng lớp và bị chặn khi trùng.
	if _, err := e.classes.UpdateClass(ctx, c3.ID, e.systemAdmin.ID, true, dto.UpdateClassDTO{RoomID: &room.ID}); err != nil {
		t.Fatalf("phòng mặc định lớp 3: %v", err)
	}
	_, err = e.schedule.CreateSession(ctx, c3.ID, e.systemAdmin.ID, true, dto.CreateClassSessionDTO{Date: e.day, StartTime: "08:15", EndTime: "08:45"})
	wantRoomCode(t, "buổi thừa hưởng phòng lớp trùng", err, ErrRoomBusyCode)

	// Trùng giảng viên giữ luật cũ (ErrSessionOverlap), không bị đổi thành ERR_ROOM_BUSY.
	_, err = e.schedule.CreateSession(ctx, c1.ID, e.systemAdmin.ID, true, dto.CreateClassSessionDTO{Date: e.day, StartTime: "08:00", EndTime: "09:00"})
	if !errors.Is(err, ErrSessionOverlap) {
		t.Fatalf("trùng lớp/giảng viên: err=%v, muốn ErrSessionOverlap", err)
	}

	// Xoá phòng đang dùng (lớp 3 + buổi 1 sắp tới): 409; chi nhánh còn phòng: 409.
	wantRoomCode(t, "xoá phòng đang dùng", e.branches.DeleteRoom(ctx, e.orgA.ID, room.ID), ErrOrgRoomInUseCode)
	wantRoomCode(t, "xoá chi nhánh còn phòng", e.branches.DeleteBranch(ctx, e.orgA.ID, room.BranchID), ErrOrgBranchHasRoomsCode)
	// Tổ chức khác không thấy / không xoá được phòng của A (404).
	wantRoomCode(t, "B xoá phòng của A", e.branches.DeleteRoom(ctx, e.orgB.ID, room.ID), ErrOrgRoomNotFoundCode)
	_, err = e.branches.GetBranch(ctx, e.orgB.ID, room.BranchID)
	wantRoomCode(t, "B đọc chi nhánh của A", err, ErrOrgBranchNotFoundCode)

	// Huỷ buổi 1, gỡ phòng lớp 3: phòng hết dùng -> xoá được, rồi xoá được chi nhánh.
	if err := e.schedule.CancelSession(ctx, s1.ID, e.systemAdmin.ID, true, ""); err != nil {
		t.Fatalf("huỷ buổi 1: %v", err)
	}
	if _, err := e.classes.UpdateClass(ctx, c3.ID, e.systemAdmin.ID, true, dto.UpdateClassDTO{ClearRoom: true}); err != nil {
		t.Fatal(err)
	}
	if err := e.branches.DeleteRoom(ctx, e.orgA.ID, room.ID); err != nil {
		t.Fatalf("xoá phòng hết dùng: %v", err)
	}
	if err := e.branches.DeleteBranch(ctx, e.orgA.ID, room.BranchID); err != nil {
		t.Fatalf("xoá chi nhánh hết phòng: %v", err)
	}
}

func TestOrgRoom_Overview_Conflicts_Postgres(t *testing.T) {
	e := newOrgRoomEnv(t)
	ctx := context.Background()
	room := e.room(t, e.orgA.ID, "A301")
	shared, other := e.user("gv-chung"), e.user("gv-khac")
	c1, c2 := e.orgAClassTaughtBy(t, shared), e.orgAClassTaughtBy(t, other)
	classB := e.classInOrgB(t)
	mustCreate(t, e.db, &model.TeacherClass{TeacherID: shared.ID, ClassID: classB.ID, Role: "primary"})
	day, _ := time.Parse("2006-01-02", e.day)

	insert := func(class model.Class, start, end string, roomID *uuid.UUID) model.ClassSession {
		s := model.ClassSession{ClassID: class.ID, SessionNumber: 1, Date: day, StartTime: model.TimeOfDay(start), EndTime: model.TimeOfDay(end),
			Status: model.SessionScheduled, RoomID: roomID}
		mustCreate(t, e.db, &s)
		return s
	}
	// Dữ liệu trùng chèn thẳng (đường tạo buổi chặn trùng phòng; sinh hàng loạt / dữ liệu cũ thì không).
	a1 := insert(c1, "08:00", "09:00", &room.ID)
	a2 := insert(c2, "08:30", "09:30", &room.ID)
	b1 := insert(classB, "08:45", "09:15", nil) // giảng viên chung dạy ở tổ chức B cùng lúc
	free := insert(c2, "13:00", "14:00", nil)

	got, err := e.overview.Overview(ctx, e.orgA.ID, dto.OrgScheduleQuery{From: e.day, To: e.day})
	if err != nil {
		t.Fatal(err)
	}
	byID := map[uuid.UUID]dto.OrgScheduleEntryDTO{}
	for _, en := range got.Entries {
		byID[en.SessionID] = en
	}
	if len(got.Entries) != 3 || got.ConflictCount != 2 {
		t.Fatalf("entries=%d conflict_count=%d, muốn 3/2 (không có buổi của B): %+v", len(got.Entries), got.ConflictCount, got.Entries)
	}
	if _, leaked := byID[b1.ID]; leaked {
		t.Fatal("lịch tổng của A chứa buổi của tổ chức B")
	}
	e1 := byID[a1.ID]
	if e1.Room == nil || e1.Room.ID != room.ID || e1.Room.Source != "session" || e1.Room.BranchName == nil {
		t.Fatalf("phòng của buổi a1: %+v", e1.Room)
	}
	if len(e1.Conflicts.Room) != 1 || e1.Conflicts.Room[0] != a2.ID {
		t.Fatalf("trùng phòng a1: %v, muốn [a2]", e1.Conflicts.Room)
	}
	if len(e1.Conflicts.Teacher) != 1 || e1.Conflicts.Teacher[0].TeacherID != shared.ID ||
		len(e1.Conflicts.Teacher[0].OtherOrgSessionIDs) != 1 || e1.Conflicts.Teacher[0].OtherOrgSessionIDs[0] != b1.ID ||
		len(e1.Conflicts.Teacher[0].SessionIDs) != 0 {
		t.Fatalf("trùng giảng viên a1: %+v, muốn buổi B chỉ ở other_org_session_ids", e1.Conflicts.Teacher)
	}
	if len(e1.Teachers) != 1 || e1.Teachers[0].ID != shared.ID || e1.Teachers[0].Role != "primary" {
		t.Fatalf("giảng viên a1: %+v", e1.Teachers)
	}
	if en := byID[a2.ID]; !en.HasConflict || len(en.Conflicts.Teacher) != 0 || len(en.Conflicts.Room) != 1 {
		t.Fatalf("a2: %+v", en)
	}
	if en := byID[free.ID]; en.HasConflict || en.Room != nil {
		t.Fatalf("buổi trống: %+v", en)
	}

	// Lọc theo phòng / chi nhánh / giảng viên.
	for name, q := range map[string]dto.OrgScheduleQuery{
		"room":    {From: e.day, To: e.day, RoomID: &room.ID},
		"branch":  {From: e.day, To: e.day, BranchID: &room.BranchID},
		"teacher": {From: e.day, To: e.day, TeacherID: &other.ID},
	} {
		got, err := e.overview.Overview(ctx, e.orgA.ID, q)
		if err != nil {
			t.Fatal(err)
		}
		want := 2
		if name == "teacher" {
			want = 2 // a2 + free (lớp c2)
		}
		if len(got.Entries) != want {
			t.Errorf("lọc %s: %d buổi, muốn %d", name, len(got.Entries), want)
		}
	}
	// Tổ chức B nhìn lịch của mình: thấy b1, trùng giảng viên với a1 chỉ qua id.
	gotB, err := e.overview.Overview(ctx, e.orgB.ID, dto.OrgScheduleQuery{From: e.day, To: e.day})
	if err != nil || len(gotB.Entries) != 1 || gotB.Entries[0].SessionID != b1.ID {
		t.Fatalf("lịch B: %+v %v", gotB, err)
	}
	if c := gotB.Entries[0].Conflicts.Teacher; len(c) != 1 || len(c[0].OtherOrgSessionIDs) != 1 || c[0].OtherOrgSessionIDs[0] != a1.ID {
		t.Fatalf("trùng giảng viên của b1: %+v", c)
	}
	// Khoảng ngày sai.
	_, err = e.overview.Overview(ctx, e.orgA.ID, dto.OrgScheduleQuery{From: "2026-01-01", To: "2026-12-31"})
	wantRoomCode(t, "khoảng quá dài", err, ErrOrgScheduleRangeCode)
	_, err = e.overview.Overview(ctx, e.orgA.ID, dto.OrgScheduleQuery{From: e.day})
	wantRoomCode(t, "thiếu to", err, ErrOrgScheduleRangeCode)
}

func TestOrgBranch_CRUD_NameUnique_Postgres(t *testing.T) {
	e := newOrgRoomEnv(t)
	ctx := context.Background()
	b, err := e.branches.CreateBranch(ctx, e.orgA.ID, dto.CreateOrgBranchDTO{Name: "  Cơ sở 1  "})
	if err != nil || b.Name != "Cơ sở 1" || b.Status != "active" {
		t.Fatalf("tạo chi nhánh: %+v %v", b, err)
	}
	_, err = e.branches.CreateBranch(ctx, e.orgA.ID, dto.CreateOrgBranchDTO{Name: "cơ sở 1"})
	wantRoomCode(t, "trùng tên chi nhánh (hoa thường)", err, ErrOrgBranchNameTakenCode)
	// Cùng tên ở tổ chức khác: được.
	if _, err := e.branches.CreateBranch(ctx, e.orgB.ID, dto.CreateOrgBranchDTO{Name: "Cơ sở 1"}); err != nil {
		t.Fatalf("cùng tên ở tổ chức khác: %v", err)
	}
	// Unique index chặn cả khi bỏ qua bước kiểm (đua).
	err = e.repo.CreateBranch(ctx, &model.OrgBranch{OrganizationID: e.orgA.ID, Name: "CƠ SỞ 1", Status: "active"})
	if !repository.IsDuplicateKey(err) {
		t.Fatalf("partial unique index: err=%v, muốn duplicate key", err)
	}
	r, err := e.branches.CreateRoom(ctx, e.orgA.ID, dto.CreateOrgRoomDTO{BranchID: b.ID, Name: "P1"})
	if err != nil || r.BranchName != "Cơ sở 1" {
		t.Fatalf("tạo phòng: %+v %v", r, err)
	}
	_, err = e.branches.CreateRoom(ctx, e.orgA.ID, dto.CreateOrgRoomDTO{BranchID: b.ID, Name: "p1"})
	wantRoomCode(t, "trùng tên phòng", err, ErrOrgRoomNameTakenCode)
	// Chi nhánh của tổ chức khác trong body: 400 ERR_BRANCH_INVALID (kể cả tên phòng trùng ở đó).
	bB, _ := e.branches.ListBranches(ctx, e.orgB.ID, "", "")
	_, err = e.branches.CreateRoom(ctx, e.orgA.ID, dto.CreateOrgRoomDTO{BranchID: bB[0].ID, Name: "P1"})
	wantRoomCode(t, "phòng vào chi nhánh của B", err, ErrOrgBranchInvalidCode)
	capacity := 30
	up, err := e.branches.UpdateRoom(ctx, e.orgA.ID, r.ID, dto.UpdateOrgRoomDTO{Capacity: &capacity})
	if err != nil || up.Capacity == nil || *up.Capacity != 30 {
		t.Fatalf("sửa sức chứa: %+v %v", up, err)
	}
	up, err = e.branches.UpdateRoom(ctx, e.orgA.ID, r.ID, dto.UpdateOrgRoomDTO{ClearCapacity: true})
	if err != nil || up.Capacity != nil {
		t.Fatalf("xoá sức chứa: %+v %v", up, err)
	}
	// Xoá phòng rồi tạo lại cùng tên (partial index bỏ dòng đã xoá).
	if err := e.branches.DeleteRoom(ctx, e.orgA.ID, r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.branches.CreateRoom(ctx, e.orgA.ID, dto.CreateOrgRoomDTO{BranchID: b.ID, Name: "P1"}); err != nil {
		t.Fatalf("tạo lại tên đã xoá: %v", err)
	}
	list, err := e.branches.ListBranches(ctx, e.orgA.ID, "", "")
	if err != nil || len(list) != 1 || list[0].RoomCount != 1 {
		t.Fatalf("danh sách chi nhánh A: %+v %v", list, err)
	}
}

// Đơn nghỉ đã duyệt "không cần người dạy thay": buổi vẫn ở lịch tổng nhưng gắn cờ giảng viên vắng; có người dạy thay thì hết cờ.
func TestOrgSchedule_FlagsApprovedLeaveWithoutSubstitute_Postgres(t *testing.T) {
	e := newOrgRoomEnv(t)
	ctx := context.Background()
	teacher, sub := e.user("gv-nghi"), e.user("gv-day-thay")
	class := e.orgAClassTaughtBy(t, teacher)
	day, _ := time.Parse("2006-01-02", e.day)
	mk := func(num int, start string) model.ClassSession {
		s := model.ClassSession{ClassID: class.ID, SessionNumber: num, Date: day, StartTime: model.TimeOfDay(start),
			EndTime: model.TimeOfDay("10:00"), Status: model.SessionScheduled}
		mustCreate(t, e.db, &s)
		return s
	}
	absent, covered, normal := mk(1, "08:00"), mk(2, "09:00"), mk(3, "09:30")
	mustCreate(t, e.db, &model.TeacherLeaveRequest{TeacherID: teacher.ID, SessionID: absent.ID, Reason: "bận", Status: model.TeacherLeaveApproved})
	mustCreate(t, e.db, &model.TeacherLeaveRequest{TeacherID: teacher.ID, SessionID: covered.ID, Reason: "bận", Status: model.TeacherLeaveApproved})
	if err := e.db.Model(&model.ClassSession{}).Where("id = ?", covered.ID).Update("substitute_teacher_id", sub.ID).Error; err != nil {
		t.Fatal(err)
	}

	got, err := e.overview.Overview(ctx, e.orgA.ID, dto.OrgScheduleQuery{From: e.day, To: e.day})
	if err != nil {
		t.Fatal(err)
	}
	byID := map[uuid.UUID]dto.OrgScheduleEntryDTO{}
	for _, en := range got.Entries {
		byID[en.SessionID] = en
	}
	if a := byID[absent.ID]; !a.TeacherAbsent || len(a.Teachers) != 1 || !a.Teachers[0].Absent || a.Teachers[0].ID != teacher.ID {
		t.Fatalf("buổi nghỉ chưa có người dạy thay phải gắn cờ vắng: %+v", a)
	}
	if c := byID[covered.ID]; c.TeacherAbsent || len(c.Teachers) != 1 || c.Teachers[0].ID != sub.ID || c.Teachers[0].Absent {
		t.Fatalf("buổi đã có người dạy thay không gắn cờ: %+v", c)
	}
	if n := byID[normal.ID]; n.TeacherAbsent {
		t.Fatalf("buổi thường không gắn cờ: %+v", n)
	}
}

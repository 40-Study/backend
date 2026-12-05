package service

// GD1 B1d (review, Postgres thật): trùng giờ với CHÍNH lớp vẫn là ErrSessionOverlap (Dạy ngay giữ mã và đường lấy lại buổi khi
// bấm đúp), hai lớp đặt cùng phòng đồng thời chỉ một lọt (khoá phòng-ngày), sinh hàng loạt bỏ qua ngày trùng phòng, xác nhận lịch
// báo trùng phòng theo chỉ số buổi, buổi bù tránh khung phòng bận, mở lại lớp lưu trữ gỡ phòng đã xoá.

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// orgRoomRows: tổ chức + chi nhánh + phòng đang hoạt động, tạo thẳng vào DB.
func orgRoomRows(t *testing.T, db *gorm.DB) (org model.Organization, room model.OrgRoom) {
	t.Helper()
	org = model.Organization{Name: "TT B1d " + uuid.NewString()[:6]}
	mustCreate(t, db, &org)
	branch := model.OrgBranch{OrganizationID: org.ID, Name: "CN " + uuid.NewString()[:6], Status: model.OrgBranchStatusActive}
	mustCreate(t, db, &branch)
	room = model.OrgRoom{OrganizationID: org.ID, BranchID: branch.ID, Name: "P1", Status: model.OrgBranchStatusActive}
	mustCreate(t, db, &room)
	return org, room
}

func setClassOrgRoom(t *testing.T, db *gorm.DB, classID, orgID, roomID uuid.UUID) {
	t.Helper()
	if err := db.Model(&model.Class{}).Where("id = ?", classID).Updates(map[string]any{"organization_id": orgID, "room_id": roomID}).Error; err != nil {
		t.Fatal(err)
	}
}

// Lớp có phòng mặc định: Dạy ngay trùng buổi sắp tới của CHÍNH lớp vẫn ERR_START_NOW_CLASS_OVERLAP (không phải ERR_ROOM_BUSY),
// và bấm đồng thời nhiều lần vẫn ra đúng một buổi.
func TestOrgRoom_StartNowKeepsClassOverlapAndRace_Postgres(t *testing.T) {
	ctx := context.Background()
	f, svc := newStartNowFixture(t, liveRoomNow)
	org, room := orgRoomRows(t, f.db)
	setClassOrgRoom(t, f.db, f.classID, org.ID, room.ID)
	svc.schedule.WithRooms(repository.NewOrgBranchRepository(f.db))
	classSessionAt(f, 1, "10:30", "11:30", nil)
	_, err := svc.StartNow(ctx, f.classID, f.teacher, false, dto.StartClassNowDTO{})
	if !errors.Is(err, ErrSessionOverlap) || knownCode(err) != "ERR_START_NOW_CLASS_OVERLAP" || f.sessionCount() != 1 {
		t.Fatalf("trùng chính lớp: muốn ERR_START_NOW_CLASS_OVERLAP, nhận %v (%q, %d buổi)", err, knownCode(err), f.sessionCount())
	}

	f2, svc2 := newStartNowFixture(t, liveRoomNow)
	org2, room2 := orgRoomRows(t, f2.db)
	setClassOrgRoom(t, f2.db, f2.classID, org2.ID, room2.ID)
	svc2.schedule.WithRooms(repository.NewOrgBranchRepository(f2.db))
	ids := make([]uuid.UUID, 5)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := svc2.StartNow(ctx, f2.classID, f2.teacher, false, dto.StartClassNowDTO{})
			if err != nil {
				t.Errorf("lần bấm %d: %v (%q)", i, err, knownCode(err))
				return
			}
			ids[i] = out.SessionID
		}()
	}
	wg.Wait()
	if t.Failed() {
		return
	}
	for _, id := range ids {
		if id != ids[0] {
			t.Fatalf("mọi lần bấm phải ra cùng một buổi: %v", ids)
		}
	}
	if f2.sessionCount() != 1 {
		t.Fatalf("chỉ một buổi, có %d", f2.sessionCount())
	}
}

func TestOrgRoom_ConcurrentBookingAndSameClassOverlap_Postgres(t *testing.T) {
	e := newOrgRoomEnv(t)
	ctx := context.Background()
	room := e.room(t, e.orgA.ID, "A301")

	// Cùng lớp (phòng mặc định), cùng khung, đồng thời: một buổi, còn lại ErrSessionOverlap (không phải ERR_ROOM_BUSY).
	own := e.orgAClassTaughtBy(t, e.user("gv-own"))
	if _, err := e.classes.UpdateClass(ctx, own.ID, e.systemAdmin.ID, true, dto.UpdateClassDTO{RoomID: &room.ID}); err != nil {
		t.Fatal(err)
	}
	errs := make([]error, 5)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = e.schedule.CreateSession(ctx, own.ID, e.systemAdmin.ID, true, dto.CreateClassSessionDTO{Date: e.day, StartTime: "08:00", EndTime: "09:00"})
		}()
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, ErrSessionOverlap) || knownCode(err) == ErrRoomBusyCode:
			t.Fatalf("cùng lớp trùng giờ phải là ErrSessionOverlap, nhận %v (%q)", err, knownCode(err))
		}
	}
	if ok != 1 {
		t.Fatalf("cùng lớp đồng thời: %d buổi được tạo, muốn 1", ok)
	}

	// Bốn lớp khác nhau (giảng viên khác nhau) đặt cùng phòng cùng khung đồng thời: đúng một lọt, còn lại ERR_ROOM_BUSY.
	classes := make([]model.Class, 4)
	for i := range classes {
		classes[i] = e.orgAClassTaughtBy(t, e.user("gv-race"))
	}
	errs = make([]error, len(classes))
	for i := range classes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = e.schedule.CreateSession(ctx, classes[i].ID, e.systemAdmin.ID, true,
				dto.CreateClassSessionDTO{Date: e.day, StartTime: "10:00", EndTime: "11:00", RoomID: &room.ID})
		}()
	}
	wg.Wait()
	ok = 0
	for _, err := range errs {
		if err == nil {
			ok++
			continue
		}
		wantRoomCode(t, "đặt phòng đồng thời", err, ErrRoomBusyCode)
	}
	if ok != 1 {
		t.Fatalf("đặt cùng phòng đồng thời: %d lọt, muốn 1", ok)
	}
}

func TestOrgRoom_GenerateSkipsRoomBusyAndFromScheduleBlocks_Postgres(t *testing.T) {
	e := newOrgRoomEnv(t)
	ctx := context.Background()
	room := e.room(t, e.orgA.ID, "A401")
	gen, other := e.orgAClassTaughtBy(t, e.user("gv-gen")), e.orgAClassTaughtBy(t, e.user("gv-other"))
	if _, err := e.classes.UpdateClass(ctx, gen.ID, e.systemAdmin.ID, true, dto.UpdateClassDTO{RoomID: &room.ID}); err != nil {
		t.Fatal(err)
	}
	first := time.Now().In(vnZone).AddDate(0, 0, 14)
	first = time.Date(first.Year(), first.Month(), first.Day(), 0, 0, 0, 0, time.UTC)
	sch := model.ClassSchedule{ClassID: gen.ID, DayOfWeek: int(first.Weekday()), StartTime: "08:00", EndTime: "09:00", IsActive: true, EffectiveFrom: first}
	mustCreate(t, e.db, &sch)
	second := first.AddDate(0, 0, 7)
	if _, err := e.schedule.CreateSession(ctx, other.ID, e.systemAdmin.ID, true,
		dto.CreateClassSessionDTO{Date: ymd(second), StartTime: "08:30", EndTime: "09:30", RoomID: &room.ID}); err != nil {
		t.Fatal(err)
	}
	// Từ lịch lặp vào ngày phòng bận: 409 ERR_ROOM_BUSY.
	_, _, err := e.schedule.CreateSessionFromSchedule(ctx, gen.ID, e.systemAdmin.ID, true, dto.CreateSessionFromScheduleDTO{ScheduleID: sch.ID.String(), Date: ymd(second)})
	wantRoomCode(t, "tạo từ lịch lặp vào ngày phòng bận", err, ErrRoomBusyCode)

	created, skipped, err := e.schedule.GenerateSessions(ctx, gen.ID, e.systemAdmin.ID, true,
		dto.GenerateSessionsDTO{StartDate: ymd(first), EndDate: ymd(first.AddDate(0, 0, 14))})
	if err != nil {
		t.Fatal(err)
	}
	if len(created) != 2 || len(skipped) != 1 || skipped[0].Date != ymd(second) || skipped[0].Reason != dto.SkippedSessionRoomBusy {
		t.Fatalf("sinh buổi: %d tạo, skipped=%+v; muốn 2 tạo và %s room_busy", len(created), skipped, ymd(second))
	}
}

func TestOrgRoom_PlanConfirmAndMakeupRespectRoom_Postgres(t *testing.T) {
	ctx := context.Background()
	e := newPlanEnv(t, 1)
	db := e.f.db
	org, room := orgRoomRows(t, db)
	setClassOrgRoom(t, db, e.class.ID, org.ID, room.ID)
	e.svc.WithRooms(repository.NewOrgBranchRepository(db))
	other := model.Class{Name: "Lớp khác " + uuid.NewString()[:6], Status: "active", OrganizationID: &org.ID, RoomID: &room.ID}
	mustCreate(t, db, &other)

	mon := futureMonday()
	busy := model.ClassSession{ClassID: other.ID, SessionNumber: 1, Date: mon, StartTime: "09:00", EndTime: "11:00", Status: model.SessionScheduled}
	mustCreate(t, db, &busy)
	slots := []dto.WeeklySlotDTO{{DayOfWeek: 1, StartTime: "08:00", EndTime: "10:00"}, {DayOfWeek: 4, StartTime: "18:00", EndTime: "20:00"}}
	plan := dto.ConfirmSchedulePlanDTO{StartDate: ymd(mon), Slots: slots, Sessions: []dto.ConfirmSessionDTO{
		{Date: ymd(mon), StartTime: "08:00", EndTime: "10:00", LessonID: &e.lessons[0].ID},
		{Date: ymd(mon.AddDate(0, 0, 3)), StartTime: "18:00", EndTime: "20:00", LessonID: &e.lessons[1].ID},
	}}
	_, err := e.svc.ConfirmSchedulePlan(ctx, e.class.ID, e.owner.ID, false, plan)
	wantRoomCode(t, "xác nhận lịch trùng phòng", err, ErrRoomBusyCode)
	if idx, ok := rowIndex(err); !ok || idx != 0 {
		t.Fatalf("lỗi trùng phòng phải chỉ buổi 0: %d %v (%v)", idx, ok, err)
	}
	if e.count(t, "class_sessions") != 0 {
		t.Fatal("xác nhận hỏng không được để lại buổi")
	}

	// Phòng rảnh ngày đầu nhưng bận thứ 2 tuần sau: buổi bù bỏ khung đó, sang thứ 5 tuần sau.
	db.Model(&busy).Update("date", mon.AddDate(0, 0, 7))
	res, err := e.svc.ConfirmSchedulePlan(ctx, e.class.ID, e.owner.ID, false, plan)
	if err != nil {
		t.Fatal(err)
	}
	out, err := e.svc.CancelSessionWithResult(ctx, res.Sessions[0].ID, e.owner.ID, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if out.MakeupSession == nil || out.MakeupSession.Date != ymd(mon.AddDate(0, 0, 10)) {
		t.Fatalf("buổi bù = %+v, muốn %s (khung thứ 2 tuần sau phòng bận)", out.MakeupSession, ymd(mon.AddDate(0, 0, 10)))
	}
}

// Mở lại lớp đã lưu trữ mà phòng mặc định đã ngưng hoạt động: gỡ phòng; phòng còn tốt thì giữ.
func TestOrgRoom_UnarchiveClearsDeadRoom_Postgres(t *testing.T) {
	e := newOrgRoomEnv(t)
	ctx := context.Background()
	room := e.room(t, e.orgA.ID, "A501")
	c := e.orgAClassTaughtBy(t, e.user("gv-arch"))
	if _, err := e.classes.UpdateClass(ctx, c.ID, e.systemAdmin.ID, true, dto.UpdateClassDTO{RoomID: &room.ID}); err != nil {
		t.Fatal(err)
	}
	archived, active, inactive := classStatusArchived, "active", "inactive"
	if _, err := e.classes.UpdateClass(ctx, c.ID, e.systemAdmin.ID, true, dto.UpdateClassDTO{Status: &archived}); err != nil {
		t.Fatal(err)
	}
	got, err := e.classes.UpdateClass(ctx, c.ID, e.systemAdmin.ID, true, dto.UpdateClassDTO{Status: &active})
	if err != nil || got.RoomID == nil || *got.RoomID != room.ID {
		t.Fatalf("phòng còn tốt phải giữ khi mở lại: %+v %v", got, err)
	}
	if _, err := e.classes.UpdateClass(ctx, c.ID, e.systemAdmin.ID, true, dto.UpdateClassDTO{Status: &archived}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.branches.UpdateRoom(ctx, e.orgA.ID, room.ID, dto.UpdateOrgRoomDTO{Status: &inactive}); err != nil {
		t.Fatal(err)
	}
	got, err = e.classes.UpdateClass(ctx, c.ID, e.systemAdmin.ID, true, dto.UpdateClassDTO{Status: &active})
	if err != nil || got.RoomID != nil {
		t.Fatalf("phòng ngưng hoạt động phải bị gỡ khi mở lại lớp: %+v %v", got, err)
	}
	var stored model.Class
	e.db.First(&stored, "id = ?", c.ID)
	if stored.RoomID != nil {
		t.Fatalf("DB còn room_id %v", stored.RoomID)
	}
}

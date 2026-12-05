package service

// Dữ liệu mẫu bảng công: hai lớp của tổ chức A (giảng viên chính T1 và T2), một lớp cá nhân và một lớp của tổ chức B cùng do T1
// dạy, buổi học đủ loại (đã hoàn tất, quá giờ nhưng cột status còn scheduled, huỷ, dạy thay, dạy thay bởi chính giảng viên chính,
// tháng khác), livestream trong và ngoài tháng. Số mong đợi tính tay ở orgTimesheetExpect.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// orgTimesheetEnv: tổ chức A có đủ vai mặc định, mỗi vai một người; B có chủ riêng. Vai mặc định thật
// (BackfillOrgRolePermissions), PermissionChecker thật, cổng phí sàn giả.
type orgTimesheetEnv struct {
	*orgAccessEnv
	orgA, orgB model.Organization
	a          map[string]model.User // owner, admin, academic, accountant, teacher, student (đều là thành viên A)
	ownerB     model.User
	outsider   model.User
}

func newOrgTimesheetEnv(t *testing.T) *orgTimesheetEnv {
	t.Helper()
	e := &orgTimesheetEnv{orgAccessEnv: newOrgAccessEnv(t), a: map[string]model.User{}}
	e.orgA, e.orgB = e.org(), e.org()
	e.backfill()
	for key, role := range map[string]string{
		"owner": repository.OrgOwnerRoleName, "admin": repository.OrgAdminRoleName, "academic": repository.OrgAcademicRoleName,
		"accountant": repository.OrgAccountantRoleName, "teacher": repository.OrgTeacherRoleName, "student": repository.OrgStudentRoleName,
	} {
		u := e.user(key)
		e.grantOrgRole(u, e.orgA, e.roleNamed(e.orgA, role))
		e.a[key] = u
	}
	e.ownerB = e.user("owner-b")
	e.grantOrgRole(e.ownerB, e.orgB, e.roleNamed(e.orgB, repository.OrgOwnerRoleName))
	e.outsider = e.user("outsider")
	return e
}

func (e *orgTimesheetEnv) actor(u model.User) OrgActor { return OrgActor{UserID: u.ID} }

// member: người dùng mới là thành viên active của tổ chức org (vai ORG_TEACHER).
func (e *orgTimesheetEnv) member(org model.Organization) model.User {
	e.t.Helper()
	u := e.user("member")
	e.grantOrgRole(u, org, e.roleNamed(org, repository.OrgTeacherRoleName))
	return u
}

// orgLockedGate: cổng phí sàn giả, chỉ trả lời "tổ chức đang khoá" (service nhận qua orgLockChecker).
type orgLockedGate struct {
	PartnerGate
	locked map[uuid.UUID]bool
}

func (g orgLockedGate) OwnerLocked(_ context.Context, _ string, id uuid.UUID) (bool, *time.Time) {
	return g.locked[id], nil
}

func orgLockedCtx(orgs ...model.Organization) context.Context {
	g := orgLockedGate{locked: map[uuid.UUID]bool{}}
	for _, o := range orgs {
		g.locked[o.ID] = true
	}
	return WithPartnerGate(context.Background(), g)
}

// orgWantErr: err phải là lỗi nghiệp vụ want (errors.Is trên con trỏ KnownError).
func orgWantErr(t *testing.T, label string, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("%s: err = %v, muốn %v", label, err, want)
	}
}

func orgNoErr(t *testing.T, label string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", label, err)
	}
}

// orgTsNow: "bây giờ" cố định của bảng công test, 05/12/2026 10:00 giờ VN; tháng 11/2026 đã kết thúc.
var orgTsNow = time.Date(2026, 12, 5, 10, 0, 0, 0, orgTimesheetLoc)

const orgTsMonth = "2026-11"

type orgTsData struct {
	t1, t2                       model.User
	class1, class2, personal, bC model.Class
	students                     []model.User
}

func (e *orgTimesheetEnv) classWith(org *model.Organization, primary model.User) model.Class {
	e.t.Helper()
	c := model.Class{Name: "Lớp công " + uuid.NewString()[:6], Status: "active"}
	if org != nil {
		c.OrganizationID = &org.ID
	}
	mustCreate(e.t, e.db, &c)
	mustCreate(e.t, e.db, &model.TeacherClass{TeacherID: primary.ID, ClassID: c.ID, Role: "primary"})
	return c
}

var orgTsSeq = 0

// session tạo buổi học; substitute nil = giảng viên của lớp tự dạy.
func (e *orgTimesheetEnv) session(c model.Class, date, start, end string, status model.ClassSessionStatus, substitute *model.User) model.ClassSession {
	e.t.Helper()
	d, err := time.Parse("2006-01-02", date)
	if err != nil {
		e.t.Fatal(err)
	}
	orgTsSeq++
	s := model.ClassSession{ClassID: c.ID, SessionNumber: orgTsSeq, Date: d, StartTime: model.TimeOfDay(start), EndTime: model.TimeOfDay(end), Status: status}
	if substitute != nil {
		s.SubstituteTeacherID = &substitute.ID
	}
	mustCreate(e.t, e.db, &s)
	return s
}

func (e *orgTimesheetEnv) attend(s model.ClassSession, student model.User) {
	e.t.Helper()
	mustCreate(e.t, e.db, &model.SessionAttendance{SessionID: s.ID, StudentID: student.ID, Status: model.AttendancePresent})
}

// live tạo livestream với giờ bắt đầu / kết thúc UTC.
func (e *orgTimesheetEnv) live(c model.Class, host model.User, status model.LivestreamSessionStatus, start, end string) {
	e.t.Helper()
	l := model.LivestreamSession{Title: "Live", HostID: host.ID, ClassID: c.ID, RoomName: "room-" + uuid.NewString(), Status: status}
	if start != "" {
		st, err := time.Parse(time.RFC3339, start)
		if err != nil {
			e.t.Fatal(err)
		}
		l.StartedAt = &st
	}
	if end != "" {
		en, err := time.Parse(time.RFC3339, end)
		if err != nil {
			e.t.Fatal(err)
		}
		l.EndedAt = &en
	}
	mustCreate(e.t, e.db, &l)
}

// seedTimesheet dựng bộ dữ liệu của tháng 2026-11 (xem orgTimesheetExpect).
func (e *orgTimesheetEnv) seedTimesheet() orgTsData {
	e.t.Helper()
	d := orgTsData{t1: e.member(e.orgA), t2: e.member(e.orgA), students: []model.User{e.user("hs1"), e.user("hs2")}}
	d.class1, d.class2 = e.classWith(&e.orgA, d.t1), e.classWith(&e.orgA, d.t2)
	d.personal = e.classWith(nil, d.t1)
	d.bC = e.classWith(&e.orgB, d.t1)
	done, sched, cancelled := model.SessionCompleted, model.SessionScheduled, model.SessionCancelled

	s1 := e.session(d.class1, "2026-11-03", "08:00", "09:30", done, nil) // T1, 90', có điểm danh
	e.attend(s1, d.students[0])
	e.attend(s1, d.students[1])
	e.session(d.class1, "2026-11-05", "08:00", "09:30", sched, nil)        // T1, 90', quá giờ nhưng status còn scheduled
	s3 := e.session(d.class1, "2026-11-10", "08:00", "10:00", done, &d.t2) // T2 dạy thay, 120', có điểm danh
	e.attend(s3, d.students[0])
	e.session(d.class1, "2026-11-12", "08:00", "09:00", cancelled, nil) // huỷ: không tính
	e.session(d.class1, "2026-11-30", "19:00", "20:00", sched, nil)     // T1, 60' (quá giờ)
	e.session(d.class1, "2026-10-31", "08:00", "09:00", done, nil)      // tháng 10
	e.session(d.class1, "2026-12-01", "08:00", "09:00", done, nil)      // tháng 12
	e.session(d.class2, "2026-11-04", "14:00", "15:00", done, nil)      // T2, 60'
	e.session(d.class2, "2026-11-06", "14:00", "15:00", done, &d.t2)    // substitute trùng giảng viên chính: không phải dạy thay
	e.session(d.class2, "2026-11-07", "09:00", "10:00", done, &d.t1)    // T1 dạy thay, 60'
	e.session(d.personal, "2026-11-08", "09:00", "10:00", done, nil)    // lớp cá nhân: không tính
	e.session(d.bC, "2026-11-09", "09:00", "10:00", done, nil)          // tổ chức B: không tính cho A

	e.live(d.class1, d.t1, model.LivestreamStatusEnded, "2026-11-03T01:00:00Z", "2026-11-03T02:15:00Z") // 75'
	e.live(d.class1, d.t1, model.LivestreamStatusEnded, "2026-10-31T18:00:00Z", "2026-10-31T18:30:00Z") // 01/11 giờ VN: trong tháng, 30'
	e.live(d.class1, d.t1, model.LivestreamStatusEnded, "2026-11-30T23:30:00Z", "2026-12-01T00:30:00Z") // 01/12 giờ VN: ngoài tháng
	e.live(d.class1, d.t1, model.LivestreamStatusScheduled, "", "")                                     // chưa bao giờ bắt đầu
	e.live(d.bC, d.t1, model.LivestreamStatusEnded, "2026-11-09T01:00:00Z", "2026-11-09T02:00:00Z")     // tổ chức B
	e.live(d.class2, d.t2, model.LivestreamStatusEnded, "2026-11-04T07:00:00Z", "2026-11-04T07:45:00Z") // 45'
	return d
}

// orgTimesheetExpect: số liệu đúng của T1, T2 tháng 2026-11 theo dữ liệu seedTimesheet (tính tay).
var orgTimesheetExpect = map[string]tsCounts{
	"t1": {Sessions: 4, Substitute: 1, Minutes: 300, Attendance: 1, LiveSessions: 2, LiveMinutes: 105},
	"t2": {Sessions: 3, Substitute: 1, Minutes: 240, Attendance: 1, LiveSessions: 1, LiveMinutes: 45},
}

func (e *orgTimesheetEnv) timesheetSvc(now time.Time) *OrgTimesheetService {
	s := NewOrgTimesheetService(repository.NewOrgTimesheetRepository(e.db), e.classRepo, e.checker)
	s.now = func() time.Time { return now }
	return s
}

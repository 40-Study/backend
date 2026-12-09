package router

// Postgres + route thật): bảng công qua HTTP.
//   - cổng theo tổ chức cho route phía tổ chức, /me chỉ cần đăng nhập và chỉ trả dữ liệu của chính mình;
//   - /timesheets/me/:month không bị route /:month bắt nhầm;
//   - luồng sinh -> giảng viên xác nhận -> duyệt -> khoá tháng, tháng đã khoá bất biến, nhật ký tổ chức.
//
// Đặt /:month trước /me thì ca /me ĐỎ; bỏ cổng ở route ghi thì ca giáo vụ ĐỎ.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestOrgTimesheetRoute_LuongGiangVienDuyetKhoa(t *testing.T) {
	e := newOrgTimesheetRouteEnv(t)
	a, b := e.orgA, e.orgB
	_, ownerTok := e.orgActor(a, repository.OrgOwnerRoleName)
	_, academicTok := e.orgActor(a, repository.OrgAcademicRoleName)
	_, ownerBTok := e.orgActor(b, repository.OrgOwnerRoleName)
	teacher, teacherTok := e.orgActor(a, repository.OrgTeacherRoleName)
	_, otherTok := e.orgActor(a, repository.OrgTeacherRoleName)

	// Một lớp của A do giảng viên dạy, 2 buổi đã hoàn tất tháng trước (giờ VN).
	now := time.Now().In(time.FixedZone("ICT", 7*3600))
	last := time.Date(now.Year(), now.Month()-1, 1, 0, 0, 0, 0, time.UTC)
	month, thisMonth := last.Format("2006-01"), time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).Format("2006-01")
	class := model.Class{Name: "Lớp công", Status: "active", OrganizationID: &a.ID}
	e.must(e.db.Create(&class).Error)
	e.must(e.db.Create(&model.TeacherClass{TeacherID: teacher.ID, ClassID: class.ID, Role: "primary"}).Error)
	for i, day := range []int{5, 12} {
		e.must(e.db.Create(&model.ClassSession{ClassID: class.ID, SessionNumber: i + 1, Date: last.AddDate(0, 0, day-1),
			StartTime: "08:00", EndTime: "09:30", Status: model.SessionCompleted}).Error)
	}
	base := fmt.Sprintf("/api/organizations/%s/timesheets", a.ID)

	discoveryPath := "/api/me/timesheet-organizations/" + month
	if st, _ := e.do("", "GET", discoveryPath, ""); st != fiber.StatusUnauthorized {
		t.Fatalf("discover organizations without token: %d", st)
	}
	if st, raw := e.do(teacherTok, "GET", discoveryPath, ""); st != fiber.StatusOK ||
		!bytes.Contains([]byte(raw), []byte(a.ID.String())) || bytes.Contains([]byte(raw), []byte(b.ID.String())) {
		t.Fatalf("discover only personal organizations: %d %s", st, raw)
	}
	if st, _ := e.do(teacherTok, "GET", "/api/me/timesheet-organizations/2026-13", ""); st != fiber.StatusBadRequest {
		t.Fatalf("discover organizations with invalid month: %d", st)
	}

	if st, _ := e.do("", "GET", base+"/"+month, ""); st != fiber.StatusUnauthorized {
		t.Fatalf("không token: %d", st)
	}
	// Quyền tổ chức: giáo vụ xem được, không sinh được; giảng viên và chủ B không vào route tổ chức.
	if st, _ := e.do(academicTok, "GET", base+"/"+month, ""); st != fiber.StatusOK {
		t.Errorf("academic xem: %d", st)
	}
	for name, tok := range map[string]string{"academic": academicTok, "teacher": teacherTok, "owner-b": ownerBTok} {
		if st, _ := e.do(tok, "POST", base+"/"+month+"/generate", ""); st != fiber.StatusForbidden {
			t.Errorf("%s generate: %d, muốn 403", name, st)
		}
	}
	for name, tok := range map[string]string{"teacher": teacherTok, "owner-b": ownerBTok} {
		if st, _ := e.do(tok, "GET", base+"/"+month, ""); st != fiber.StatusForbidden {
			t.Errorf("%s xem bảng công tổ chức: %d, muốn 403", name, st)
		}
	}

	// Giảng viên: /me không bị /:month bắt; người khác trong tổ chức thấy bản rỗng của chính mình.
	st, raw := e.do(teacherTok, "GET", base+"/me/"+month, "")
	if st != fiber.StatusOK {
		t.Fatalf("teacher /me: %d %s", st, raw)
	}
	var my struct {
		Data struct {
			Timesheet struct {
				SessionsCount int `json:"sessions_count"`
				TaughtMinutes int `json:"taught_minutes"`
			} `json:"timesheet"`
			Sessions []any `json:"sessions"`
		} `json:"data"`
	}
	_ = json.Unmarshal([]byte(raw), &my)
	if my.Data.Timesheet.SessionsCount != 2 || my.Data.Timesheet.TaughtMinutes != 180 || len(my.Data.Sessions) != 2 {
		t.Fatalf("/me sai số liệu: %s", raw)
	}
	if st, raw := e.do(otherTok, "GET", base+"/me/"+month, ""); st != fiber.StatusOK || !bytes.Contains([]byte(raw), []byte(`"sessions_count":0`)) {
		t.Errorf("người khác /me phải rỗng: %d %s", st, raw)
	}
	if st, _ := e.do(otherTok, "POST", base+"/me/"+month+"/confirm", ""); st != fiber.StatusNotFound {
		t.Errorf("người không có buổi xác nhận: %d, muốn 404", st)
	}
	if st, _ := e.do(teacherTok, "GET", base+"/me/2026-13", ""); st != fiber.StatusBadRequest {
		t.Errorf("tháng sai: %d, muốn 400", st)
	}

	// Luồng: sinh -> xác nhận -> duyệt -> khoá.
	if st, raw := e.do(ownerTok, "POST", base+"/"+month+"/generate", ""); st != fiber.StatusOK {
		t.Fatalf("generate: %d %s", st, raw)
	}
	if st, _ := e.do(ownerTok, "POST", fmt.Sprintf("%s/%s/teachers/%s/approve", base, month, teacher.ID), ""); st != fiber.StatusConflict {
		t.Errorf("duyệt khi chưa xác nhận: %d, muốn 409", st)
	}
	if st, raw := e.do(teacherTok, "POST", base+"/me/"+month+"/confirm", ""); st != fiber.StatusOK {
		t.Fatalf("confirm: %d %s", st, raw)
	}
	if st, raw := e.do(ownerTok, "POST", fmt.Sprintf("%s/%s/teachers/%s/approve", base, month, teacher.ID), ""); st != fiber.StatusOK {
		t.Fatalf("approve: %d %s", st, raw)
	}
	if st, _ := e.do(ownerTok, "GET", fmt.Sprintf("%s/%s/teachers/%s/sessions", base, month, teacher.ID), ""); st != fiber.StatusOK {
		t.Errorf("sessions: %d", st)
	}
	if st, _ := e.do(ownerTok, "POST", base+"/"+thisMonth+"/lock", ""); st != fiber.StatusConflict {
		t.Errorf("khoá tháng chưa kết thúc: %d, muốn 409", st)
	}
	if st, _ := e.do(academicTok, "POST", base+"/"+month+"/lock", ""); st != fiber.StatusForbidden {
		t.Errorf("giáo vụ khoá tháng: %d, muốn 403", st)
	}
	if st, raw := e.do(ownerTok, "POST", base+"/"+month+"/lock", ""); st != fiber.StatusOK {
		t.Fatalf("lock: %d %s", st, raw)
	}
	for _, c := range []struct{ tok, method, path string }{
		{ownerTok, "POST", base + "/" + month + "/generate"},
		{teacherTok, "POST", base + "/me/" + month + "/confirm"},
		{ownerTok, "POST", fmt.Sprintf("%s/%s/teachers/%s/approve", base, month, teacher.ID)},
	} {
		if st, raw := e.do(c.tok, c.method, c.path, ""); st != fiber.StatusConflict || !bytes.Contains([]byte(raw), []byte("TIMESHEET_LOCKED")) {
			t.Errorf("%s %s sau khoá: %d %s, muốn 409 TIMESHEET_LOCKED", c.method, c.path, st, raw)
		}
	}

	// Nhật ký: xác nhận (submit), duyệt từng dòng và khoá tháng (approve) gắn tổ chức A.
	submit, approve := e.auditRows(model.AuditActionTimesheetSubmit), e.auditRows(model.AuditActionTimesheetApprove)
	if len(submit) != 1 || len(approve) != 2 {
		t.Fatalf("nhật ký submit=%d approve=%d, muốn 1 và 2", len(submit), len(approve))
	}
	for _, r := range append(submit, approve...) {
		if r.OrganizationID == nil || *r.OrganizationID != a.ID {
			t.Errorf("nhật ký bảng công phải gắn tổ chức A: %+v", r)
		}
	}
}

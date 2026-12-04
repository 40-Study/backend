package router

// ORG-1.6 / ORG-1.7: xếp phòng cho lớp và buổi học, cảnh báo xung đột khi tạo/sửa buổi, lịch tổng của tổ chức (route thật,
// Postgres thật). Buổi của lớp tổ chức khác, lớp cá nhân và buổi đã huỷ không bao giờ vào lịch tổng.

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func decodeSchedule(t *testing.T, raw string) dto.OrgScheduleResponseDTO {
	t.Helper()
	var b struct {
		Data dto.OrgScheduleResponseDTO `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		t.Fatalf("lịch tổng không đọc được: %v %s", err, raw)
	}
	return b.Data
}

func hasConflict(c []dto.OrgScheduleConflictDTO, kind string) bool {
	for _, x := range c {
		if x.Type == kind {
			return true
		}
	}
	return false
}

func TestOrgFacility_XepPhongCanhBaoXungDotVaLichTong(t *testing.T) {
	e := newFacilityEnv(t)
	a, b := e.orgA, e.orgB
	base := "/api/organizations/" + a.ID.String()

	// Chi nhánh + hai phòng của A, một phòng của B.
	_, raw := e.req(e.owner, "POST", base+"/branches", map[string]any{"name": "Cơ sở 1"})
	branch := idOf(t, raw)
	_, raw = e.req(e.owner, "POST", base+"/branches/"+branch+"/rooms", map[string]any{"name": "P101"})
	r1 := idOf(t, raw)
	_, raw = e.req(e.owner, "POST", base+"/branches/"+branch+"/rooms", map[string]any{"name": "P102"})
	r2 := idOf(t, raw)
	_, raw = e.req(e.ownerB, "POST", "/api/organizations/"+b.ID.String()+"/branches", map[string]any{"name": "B1"})
	_, raw = e.req(e.ownerB, "POST", "/api/organizations/"+b.ID.String()+"/branches/"+idOf(t, raw)+"/rooms", map[string]any{"name": "PB"})
	roomB := idOf(t, raw)

	t1, t2 := e.user("t1"), e.user("t2")
	mkClass := func(name string, org *model.Organization, teacher *model.User) model.Class {
		c := model.Class{Name: name, Status: "active"}
		if org != nil {
			c.OrganizationID = &org.ID
		}
		e.must(e.db.Create(&c).Error)
		if teacher != nil {
			e.must(e.db.Create(&model.TeacherClass{TeacherID: teacher.ID, ClassID: c.ID, Role: "primary"}).Error)
		}
		return c
	}
	c1, c2 := mkClass("Lớp 1", &a, &t1), mkClass("Lớp 2", &a, &t2)
	cb, cp := mkClass("Lớp B", &b, nil), mkClass("Lớp cá nhân", nil, &t1)

	// Xếp phòng cho lớp: ORG_OWNER / ORG_ACADEMIC được; phòng tổ chức khác 400; bỏ phòng bằng chuỗi rỗng.
	classPath := "/api/classes/" + c1.ID.String()
	if status, raw := e.req(e.owner, "PUT", classPath, map[string]any{"room_id": r1}); status != fiber.StatusOK || !strings.Contains(raw, r1) {
		t.Fatalf("chủ xếp phòng cho lớp: %d %s", status, raw)
	}
	if status, raw := e.req(e.academic, "PUT", classPath, map[string]any{"room_id": roomB}); status != fiber.StatusBadRequest || !strings.Contains(raw, "ROOM_NOT_IN_ORG") {
		t.Errorf("phòng của tổ chức khác: %d %s, muốn 400 ROOM_NOT_IN_ORG", status, raw)
	}
	if status, raw := e.req(e.accountant, "PUT", classPath, map[string]any{"room_id": r2}); status == fiber.StatusOK {
		t.Errorf("kế toán xếp phòng cho lớp: %d %s, muốn bị chặn", status, raw)
	}
	e.must(e.db.Model(&model.OrgRoom{}).Where("id = ?", r2).Update("is_active", false).Error)
	if status, raw := e.req(e.owner, "PUT", "/api/classes/"+c2.ID.String(), map[string]any{"room_id": r2}); status != fiber.StatusBadRequest {
		t.Errorf("phòng ngừng hoạt động: %d %s, muốn 400", status, raw)
	}
	e.must(e.db.Model(&model.OrgRoom{}).Where("id = ?", r2).Update("is_active", true).Error)
	if status, raw := e.req(e.owner, "PUT", classPath, map[string]any{"room_id": r1, "name": "Lớp 1"}); status != fiber.StatusOK {
		t.Errorf("gửi lại đúng phòng cũ: %d %s", status, raw)
	}

	// Phòng đang dùng không xoá được (409), ngừng hoạt động thì được.
	if status, raw := e.req(e.owner, "DELETE", base+"/rooms/"+r1, nil); status != fiber.StatusConflict || !strings.Contains(raw, "ROOM_IN_USE") {
		t.Errorf("xoá phòng đang dùng: %d %s, muốn 409 ROOM_IN_USE", status, raw)
	}

	// Buổi 1 (lớp 1 dùng phòng mặc định P101), buổi 2 (lớp 2, phòng P101 riêng, chồng giờ: cảnh báo phòng).
	sess := func(class model.Class, body map[string]any) (int, string) {
		return e.req(e.academic, "POST", "/api/classes/"+class.ID.String()+"/sessions", body)
	}
	status, raw := sess(c1, map[string]any{"date": "2027-03-01", "start_time": "09:00", "end_time": "10:00"})
	if status != fiber.StatusCreated || strings.Contains(raw, `"warnings"`) {
		t.Fatalf("buổi 1: %d %s, muốn 201 không cảnh báo", status, raw)
	}
	s1 := idOf(t, raw)
	status, raw = sess(c2, map[string]any{"date": "2027-03-01", "start_time": "09:30", "end_time": "10:30", "room_id": r1})
	if status != fiber.StatusCreated || !strings.Contains(raw, `"type":"room"`) || !strings.Contains(raw, "Lớp 1") {
		t.Fatalf("buổi 2 trùng phòng: %d %s, muốn 201 kèm cảnh báo phòng", status, raw)
	}
	s2 := idOf(t, raw)
	if status, raw := sess(c2, map[string]any{"date": "2027-03-01", "start_time": "09:00", "end_time": "10:00", "room_id": roomB}); status != fiber.StatusBadRequest || !strings.Contains(raw, "ROOM_NOT_IN_ORG") {
		t.Errorf("buổi với phòng tổ chức khác: %d %s, muốn 400", status, raw)
	}
	status, raw = sess(c2, map[string]any{"date": "2027-03-02", "start_time": "09:00", "end_time": "10:00", "room_id": r2})
	if status != fiber.StatusCreated || strings.Contains(raw, `"warnings"`) {
		t.Errorf("buổi phòng khác ngày khác: %d %s, muốn 201 không cảnh báo", status, raw)
	}
	s3 := idOf(t, raw)
	// Sửa buổi: bỏ phòng riêng (về phòng lớp 2 = chưa có) hết cảnh báo; đặt lại phòng thì có.
	if status, raw := e.req(e.academic, "PUT", "/api/classes/"+c2.ID.String()+"/sessions/"+s2, map[string]any{"room_id": ""}); status != fiber.StatusOK || strings.Contains(raw, `"warnings"`) {
		t.Errorf("bỏ phòng riêng của buổi: %d %s", status, raw)
	}
	if status, raw := e.req(e.academic, "PUT", "/api/classes/"+c2.ID.String()+"/sessions/"+s2, map[string]any{"room_id": r1}); status != fiber.StatusOK || !strings.Contains(raw, `"type":"room"`) {
		t.Errorf("đặt lại phòng trùng khi sửa buổi: %d %s, muốn cảnh báo phòng", status, raw)
	}
	// Buổi của lớp tổ chức khác, lớp cá nhân (cùng ngày, cùng giờ) và buổi đã huỷ: không vào lịch tổng.
	for _, c := range []model.Class{cb, cp} {
		e.must(e.db.Create(&model.ClassSession{ClassID: c.ID, SessionNumber: 1, Date: mustDate("2027-03-01"), StartTime: "09:00", EndTime: "10:00", Status: model.SessionScheduled}).Error)
	}
	cancelled := model.ClassSession{ClassID: c1.ID, SessionNumber: 9, Date: mustDate("2027-03-03"), StartTime: "09:00", EndTime: "10:00", Status: model.SessionCancelled}
	e.must(e.db.Create(&cancelled).Error)
	// Giảng viên dạy thay buổi 3... đặt t1 dạy thay buổi của lớp 2 trùng giờ buổi 1 của lớp 1: xung đột giảng viên.
	e.must(e.db.Model(&model.ClassSession{}).Where("id = ?", s2).Update("substitute_teacher_id", t1.ID).Error)

	q := base + "/schedule?from=2027-03-01&to=2027-03-07"
	status, raw = e.req(e.academic, "GET", q, nil)
	if status != fiber.StatusOK {
		t.Fatalf("lịch tổng: %d %s", status, raw)
	}
	all := decodeSchedule(t, raw)
	ids := map[string]bool{}
	for _, en := range all.Entries {
		ids[en.SessionID.String()] = true
	}
	if len(all.Entries) != 3 || !ids[s1] || !ids[s2] || !ids[s3] {
		t.Errorf("lịch tổng phải đúng 3 buổi của lớp tổ chức A, nhận %d: %s", len(all.Entries), raw)
	}
	if !hasConflict(all.Conflicts, dto.OrgConflictRoom) || !hasConflict(all.Conflicts, dto.OrgConflictTeacher) {
		t.Errorf("thiếu xung đột phòng / giảng viên: %+v", all.Conflicts)
	}
	for _, en := range all.Entries {
		if en.SessionID.String() == s1 && (!en.HasConflict || en.Room != "P101 · Cơ sở 1" || en.TeacherName == "") {
			t.Errorf("buổi 1 thiếu nhãn phòng/giảng viên/cờ xung đột: %+v", en)
		}
		if en.SessionID.String() == s3 && en.HasConflict {
			t.Errorf("buổi 3 không xung đột nhưng bị cờ: %+v", en)
		}
	}
	// Lọc: theo phòng P102 chỉ còn buổi 3 và không còn xung đột nào (buổi 3 không xung đột); theo giảng viên t1 còn buổi 1 + buổi 2
	// (dạy thay) kèm cả hai xung đột; theo chi nhánh còn cả ba.
	filtered := func(f string) dto.OrgScheduleResponseDTO {
		status, raw := e.req(e.owner, "GET", q+"&"+f, nil)
		if status != fiber.StatusOK {
			t.Fatalf("lọc %s: %d %s", f, status, raw)
		}
		return decodeSchedule(t, raw)
	}
	if r := filtered("room_id=" + r2); len(r.Entries) != 1 || len(r.Conflicts) != 0 {
		t.Errorf("lọc phòng P102: %+v", r)
	}
	if r := filtered("teacher_id=" + t1.ID.String()); len(r.Entries) != 2 || len(r.Conflicts) < 2 {
		t.Errorf("lọc giảng viên t1: %d buổi, %d xung đột", len(r.Entries), len(r.Conflicts))
	}
	if r := filtered("branch_id=" + branch); len(r.Entries) != 3 {
		t.Errorf("lọc chi nhánh: %d buổi, muốn 3", len(r.Entries))
	}
	if r := filtered("class_id=" + c1.ID.String()); len(r.Entries) != 1 {
		t.Errorf("lọc lớp: %d buổi, muốn 1", len(r.Entries))
	}

	// Khoảng ngày và bộ lọc sai: 400.
	for _, bad := range []string{"", "?from=2027-03-07&to=2027-03-01", "?from=2027-01-01&to=2027-12-31", "?from=x&to=y", "?from=2027-03-01&to=2027-03-07&room_id=abc"} {
		if status, raw := e.req(e.owner, "GET", base+"/schedule"+bad, nil); status != fiber.StatusBadRequest {
			t.Errorf("lịch tổng %q: %d %s, muốn 400", bad, status, raw)
		}
	}
	// Giảng viên của tổ chức: chỉ người có vai hệ thống TEACHER VÀ là thành viên active (t2 không thuộc tổ chức).
	sysTeacher := model.SystemRole{Name: "TEACHER", Status: "active"}
	e.must(e.db.Create(&sysTeacher).Error)
	for _, u := range []model.User{t1, t2} {
		e.must(e.db.Create(&model.UserSystemRole{UserID: u.ID, SystemRoleID: sysTeacher.ID, Status: model.UserSystemRoleStatusActive}).Error)
	}
	e.grant(t1, a, e.role(a, repository.OrgTeacherRoleName))
	status, raw = e.req(e.academic, "GET", base+"/teachers", nil)
	if status != fiber.StatusOK || !strings.Contains(raw, t1.UserName) || strings.Contains(raw, t2.UserName) || strings.Contains(raw, "@") {
		t.Errorf("giảng viên của tổ chức: %d %s, muốn 200 chỉ có t1 và không email", status, raw)
	}
	if status, raw := e.req(e.academic, "GET", base+"/teachers?keyword=khong-ton-tai", nil); status != fiber.StatusOK || strings.Contains(raw, t1.UserName) {
		t.Errorf("tìm giảng viên không có: %d %s", status, raw)
	}
	for name, tok := range map[string]string{"ORG_ACCOUNTANT": e.accountant, "ORG_TEACHER": e.teacher, "chủ tổ chức B": e.ownerB} {
		if status, raw := e.req(tok, "GET", base+"/teachers", nil); status != fiber.StatusForbidden {
			t.Errorf("%s xem giảng viên tổ chức A: %d %s, muốn 403", name, status, raw)
		}
	}
	// Quyền đọc lịch tổng.
	for name, tok := range map[string]string{"ORG_OWNER": e.owner, "ORG_ADMIN": e.admin, "ORG_ACADEMIC": e.academic, "viewer": e.viewer} {
		if status, raw := e.req(tok, "GET", q, nil); status != fiber.StatusOK {
			t.Errorf("%s đọc lịch tổng: %d %s, muốn 200", name, status, raw)
		}
	}
	for name, tok := range map[string]string{"ORG_ACCOUNTANT": e.accountant, "ORG_TEACHER": e.teacher, "người ngoài": e.outsider, "chủ tổ chức B": e.ownerB} {
		if status, raw := e.req(tok, "GET", q, nil); status != fiber.StatusForbidden {
			t.Errorf("%s đọc lịch tổng tổ chức A: %d %s, muốn 403", name, status, raw)
		}
	}
}

func mustDate(s string) time.Time {
	d, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return d
}

package service

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// Học sinh bật/tắt quyền xem (tiến độ, điểm số, chuyên cần) của từng phụ huynh đang liên kết.
// Postgres THẬT (schema tạm), service THẬT, dashboard phụ huynh THẬT.

func boolPtr(v bool) *bool { return &v }

// wantChildPermissionDenied khẳng định err là 403 ERR_CHILD_PERMISSION_DENIED của dashboard phụ huynh.
func wantChildPermissionDenied(t *testing.T, err error, what string) {
	t.Helper()
	var ke *apperr.KnownError
	if !errors.As(err, &ke) || ke.Status != 403 || ke.Code != childPermissionDeniedCode {
		t.Fatalf("%s: muốn 403 %s, nhận %v", what, childPermissionDeniedCode, err)
	}
}

func (f *parentLinkFixture) linkedParent(studentID, parentID uuid.UUID) dto.LinkedParentDto {
	f.t.Helper()
	parents, err := f.svc.ListLinkedParents(f.ctx, studentID)
	if err != nil {
		f.t.Fatalf("ListLinkedParents: %v", err)
	}
	for _, p := range parents {
		if p.ID == parentID.String() {
			return p
		}
	}
	f.t.Fatalf("không thấy phụ huynh %s trong danh sách liên kết", parentID)
	return dto.LinkedParentDto{}
}

func TestParentLink_Postgres_HocSinhTatBatQuyenXemCuaPhuHuynh(t *testing.T) {
	f := newParentLinkFixture(t)
	parent := f.user("parent", "PARENT")
	otherParent := f.user("parent2", "PARENT")
	child := f.user("child", "STUDENT")
	f.link(parent, child)
	f.link(otherParent, child)

	// Mới liên kết: cả ba quyền bật, danh sách của học sinh trả đúng cờ.
	if p := f.linkedParent(child.ID, parent.ID); !p.CanViewProgress || !p.CanViewGrades || !p.CanViewAttendance {
		t.Fatalf("liên kết mới phải bật cả ba quyền, nhận %+v", p)
	}

	// Tắt riêng điểm số: chỉ cột đó đổi, hai quyền còn lại giữ nguyên.
	out, err := f.svc.UpdateParentPermissions(f.ctx, child.ID, parent.ID, dto.UpdateParentPermissionsDto{CanViewGrades: boolPtr(false)})
	if err != nil {
		t.Fatalf("học sinh tắt quyền xem điểm: %v", err)
	}
	if out.ID != parent.ID.String() || out.CanViewGrades || !out.CanViewProgress || !out.CanViewAttendance {
		t.Fatalf("kết quả trả về sai: %+v", out)
	}
	if p := f.linkedParent(child.ID, parent.ID); p.CanViewGrades || !p.CanViewProgress || !p.CanViewAttendance {
		t.Fatalf("danh sách sau khi tắt điểm sai: %+v", p)
	}
	// Phụ huynh KHÁC của cùng học sinh không bị ảnh hưởng.
	if p := f.linkedParent(child.ID, otherParent.ID); !p.CanViewGrades {
		t.Fatalf("tắt quyền của một phụ huynh làm đổi quyền phụ huynh khác: %+v", p)
	}

	// Dashboard phụ huynh tuân thủ ngay: điểm bị từ chối, tiến độ vẫn xem được.
	_, err = f.dash.GetChildGrades(f.ctx, parent.ID, child.ID)
	wantChildPermissionDenied(t, err, "GetChildGrades sau khi con tắt quyền xem điểm")
	if _, err := f.dash.GetChildCourses(f.ctx, parent.ID, child.ID, 1, 20); err != nil {
		t.Fatalf("tiến độ vẫn phải xem được khi chỉ tắt điểm: %v", err)
	}

	// Tắt tiếp tiến độ + chuyên cần trong một lần gọi.
	if _, err := f.svc.UpdateParentPermissions(f.ctx, child.ID, parent.ID,
		dto.UpdateParentPermissionsDto{CanViewProgress: boolPtr(false), CanViewAttendance: boolPtr(false)}); err != nil {
		t.Fatalf("tắt tiến độ + chuyên cần: %v", err)
	}
	_, err = f.dash.GetChildCourses(f.ctx, parent.ID, child.ID, 1, 20)
	wantChildPermissionDenied(t, err, "GetChildCourses sau khi con tắt quyền xem tiến độ")
	_, err = f.dash.GetChildAttendance(f.ctx, parent.ID, child.ID, 1, 20)
	wantChildPermissionDenied(t, err, "GetChildAttendance sau khi con tắt quyền xem chuyên cần")

	// Bật lại điểm: cờ về true, hai quyền vừa tắt vẫn tắt.
	out, err = f.svc.UpdateParentPermissions(f.ctx, child.ID, parent.ID, dto.UpdateParentPermissionsDto{CanViewGrades: boolPtr(true)})
	if err != nil {
		t.Fatalf("bật lại quyền xem điểm: %v", err)
	}
	if !out.CanViewGrades || out.CanViewProgress || out.CanViewAttendance {
		t.Fatalf("bật lại điểm làm đổi quyền khác: %+v", out)
	}
	rows := f.relationRows(parent.ID, child.ID)
	if len(rows) != 1 || !rows[0].CanViewGrades || rows[0].CanViewProgress || rows[0].CanViewAttendance ||
		rows[0].Status != model.ParentStudentStatusActive {
		t.Fatalf("dòng quan hệ trong DB sai: %+v", rows)
	}
}

func TestParentLink_Postgres_ChiHocSinhCuaLienKetMoiDoiDuocQuyenXem(t *testing.T) {
	f := newParentLinkFixture(t)
	parent := f.user("parent", "PARENT")
	child := f.user("child", "STUDENT")
	otherStudent := f.user("other", "STUDENT")
	f.link(parent, child)
	off := dto.UpdateParentPermissionsDto{CanViewGrades: boolPtr(false)}

	// Học sinh khác: không có liên kết với phụ huynh này.
	_, err := f.svc.UpdateParentPermissions(f.ctx, otherStudent.ID, parent.ID, off)
	wantLinkCode(t, err, "LINK_NOT_FOUND")

	// Phụ huynh tự gọi, dù truyền id của mình hay id của con, đều không khớp cặp nào.
	_, err = f.svc.UpdateParentPermissions(f.ctx, parent.ID, parent.ID, off)
	wantLinkCode(t, err, "LINK_NOT_FOUND")
	_, err = f.svc.UpdateParentPermissions(f.ctx, parent.ID, child.ID, off)
	wantLinkCode(t, err, "LINK_NOT_FOUND")

	rows := f.relationRows(parent.ID, child.ID)
	if len(rows) != 1 || !rows[0].CanViewGrades || !rows[0].CanViewProgress || !rows[0].CanViewAttendance {
		t.Fatalf("người không phải học sinh của liên kết đã đổi được quyền: %+v", rows)
	}
	if _, err := f.dash.GetChildOverview(f.ctx, parent.ID, child.ID); err != nil {
		t.Fatalf("phụ huynh vẫn phải xem được tổng quan: %v", err)
	}
}

func TestParentLink_Postgres_DoiQuyenXemBiTuChoiKhiLienKetKhongActiveHoacBodyRong(t *testing.T) {
	f := newParentLinkFixture(t)
	parent := f.user("parent", "PARENT")
	child := f.user("child", "STUDENT")
	f.link(parent, child)

	// Body không có quyền nào.
	_, err := f.svc.UpdateParentPermissions(f.ctx, child.ID, parent.ID, dto.UpdateParentPermissionsDto{})
	wantLinkCode(t, err, "VALIDATION_FAILED")

	// Liên kết đã huỷ.
	if err := f.svc.UnlinkByStudent(f.ctx, child.ID, parent.ID); err != nil {
		t.Fatalf("huỷ liên kết: %v", err)
	}
	_, err = f.svc.UpdateParentPermissions(f.ctx, child.ID, parent.ID, dto.UpdateParentPermissionsDto{CanViewGrades: boolPtr(false)})
	wantLinkCode(t, err, "LINK_NOT_FOUND")

	// Liên kết còn chờ (pending) cũng không đổi được.
	pendingParent := f.user("pending-parent", "PARENT")
	rel := model.ParentStudentRelation{ParentUserID: pendingParent.ID, StudentUserID: child.ID, Relationship: "parent", Status: model.ParentStudentStatusPending}
	if err := f.db.Create(&rel).Error; err != nil {
		t.Fatalf("tạo quan hệ pending: %v", err)
	}
	_, err = f.svc.UpdateParentPermissions(f.ctx, child.ID, pendingParent.ID, dto.UpdateParentPermissionsDto{CanViewGrades: boolPtr(false)})
	wantLinkCode(t, err, "LINK_NOT_FOUND")

	for _, p := range []model.User{parent, pendingParent} {
		rows := f.relationRows(p.ID, child.ID)
		if len(rows) != 1 || !rows[0].CanViewGrades {
			t.Fatalf("liên kết không active mà quyền vẫn bị đổi: %+v", rows)
		}
	}
}

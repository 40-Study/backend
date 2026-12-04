package service

// ORG-2.1 (Postgres thật): danh bạ học viên của tổ chức. Phân quyền theo vai, nguồn học viên (vai ORG_STUDENT, lớp, khoá của
// tổ chức), không lẫn lớp cá nhân / tổ chức khác, lọc, tìm, phân trang.
// Bỏ điều kiện organization_id của org_classes thì ca "lớp cá nhân / tổ chức B" ĐỎ; bỏ kiểm quyền ở requireRead thì ca các vai
// bị từ chối ĐỎ; bỏ nhánh khoá học thì ca "chỉ ghi danh khoá" ĐỎ.

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// withCourseOrgColumn: bảo đảm schema thử có courses.organization_id (cột do ORG-1.1 thêm); chỉ thêm / gỡ khi chưa có.
func (e *orgStudentEnv) withCourseOrgColumn() {
	e.t.Helper()
	var has bool
	e.db.Raw(`SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = 'courses' AND column_name = 'organization_id')`).Scan(&has)
	if has {
		return
	}
	if err := e.db.Exec(`ALTER TABLE courses ADD COLUMN organization_id uuid`).Error; err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { e.db.Exec(`ALTER TABLE courses DROP COLUMN IF EXISTS organization_id`) })
}

func (e *orgStudentEnv) orgCourse(org model.Organization, teacher model.User) model.Course {
	e.t.Helper()
	c := model.Course{InstructorID: teacher.ID, Title: "Khoá " + uuid.NewString()[:6], Slug: "org-stu-" + uuid.NewString()[:12], Status: model.CourseStatusPublished, Level: "beginner"}
	mustCreate(e.t, e.db, &c)
	if err := e.db.Exec(`UPDATE courses SET organization_id = ? WHERE id = ?`, org.ID, c.ID).Error; err != nil {
		e.t.Fatal(err)
	}
	return c
}

func studentIDs(items []dto.OrgStudentRowDTO) map[uuid.UUID]dto.OrgStudentRowDTO {
	m := map[uuid.UUID]dto.OrgStudentRowDTO{}
	for _, it := range items {
		m[it.Student.ID] = it
	}
	return m
}

func TestOrgStudentDirectory_Postgres(t *testing.T) {
	e := newOrgStudentEnv(t)
	e.withCourseOrgColumn()
	ctx := context.Background()
	teacher := e.user("teacher")
	e.grantOrgRole(teacher, e.orgA, e.roleNamed(e.orgA, "ORG_TEACHER"))

	classA, classA2 := e.mkClass(&e.orgA, "active"), e.mkClass(&e.orgA, "archived")
	classB := e.mkClass(&e.orgB, "active")
	personal := e.mkClass(nil, "active")
	courseA := e.orgCourse(e.orgA, teacher)
	courseB := e.orgCourse(e.orgB, teacher)

	inClass := e.student("An Class")           // lớp A + lớp A2 (lưu trữ) + lớp B + có cảnh báo ở A và B
	memberOnly := e.student("Binh Member")     // chỉ vai ORG_STUDENT
	courseOnly := e.student("Chi Course")      // chỉ ghi danh khoá A
	personalOnly := e.student("Dung Personal") // chỉ lớp cá nhân
	otherOrg := e.student("Em OtherOrg")       // chỉ lớp B + khoá B
	memberOfB := e.student("Phuc MemberB")     // vai ORG_STUDENT của B
	e.enroll(inClass, classA, 30)
	e.enroll(inClass, classA2, 10)
	e.enroll(inClass, classB, 5)
	e.member(memberOnly, e.orgA)
	e.member(memberOfB, e.orgB)
	mustCreate(t, e.db, &model.Enrollment{UserID: courseOnly.ID, CourseID: courseA.ID})
	mustCreate(t, e.db, &model.Enrollment{UserID: otherOrg.ID, CourseID: courseB.ID})
	e.enroll(personalOnly, personal, 3)
	e.enroll(otherOrg, classB, 3)
	e.alert(inClass, classA, model.StudentAlertSignalAbsentStreak)
	e.alert(inClass, classA, model.StudentAlertSignalInactive)
	e.alert(inClass, classB, model.StudentAlertSignalAbsentStreak) // cảnh báo của tổ chức B: không tính cho A
	e.alert(courseOnly, classB, model.StudentAlertSignalInactive)

	t.Run("vai được phép thấy đủ nguồn, không lẫn lớp cá nhân / tổ chức khác", func(t *testing.T) {
		for _, who := range orgStudentAllowed {
			out, err := e.svc.ListStudents(ctx, e.actors[who].ID, e.orgA.ID, OrgStudentFilter{PageSize: 50})
			if err != nil {
				t.Fatalf("%s: %v", who, err)
			}
			got := studentIDs(out.Items)
			// 4 người: học viên lớp, thành viên ORG_STUDENT, học viên khoá, và actor "org-student" (cũng giữ vai ORG_STUDENT).
			if len(got) != 4 || out.Total != 4 {
				t.Fatalf("%s: muốn 4 học viên (lớp, vai, khoá, actor org-student), được %d total=%d", who, len(got), out.Total)
			}
			for _, banned := range []model.User{personalOnly, otherOrg, memberOfB} {
				if _, leaked := got[banned.ID]; leaked {
					t.Errorf("%s: rò học viên %s ngoài tổ chức", who, banned.UserName)
				}
			}
			a := got[inClass.ID]
			if a.ClassCount != 2 || a.ActiveClassCount != 1 || a.OpenAlerts != 2 || a.AlertLevel != "high" || a.IsMember {
				t.Errorf("%s: dòng An sai %+v (lớp B và cảnh báo B không được tính)", who, a)
			}
			if b := got[memberOnly.ID]; !b.IsMember || b.ClassCount != 0 || b.OpenAlerts != 0 || b.AlertLevel != "none" {
				t.Errorf("%s: dòng Binh sai %+v", who, b)
			}
			if c := got[courseOnly.ID]; c.CourseCount != 1 || c.ClassCount != 0 || c.OpenAlerts != 0 {
				t.Errorf("%s: dòng Chi sai %+v (cảnh báo lớp B không được tính)", who, c)
			}
		}
	})

	t.Run("vai không có quyền bị từ chối", func(t *testing.T) {
		for _, who := range orgStudentDenied {
			_, err := e.svc.ListStudents(ctx, e.actors[who].ID, e.orgA.ID, OrgStudentFilter{})
			if !errors.Is(err, ErrOrgStudentForbidden) {
				t.Errorf("%s: muốn ErrOrgStudentForbidden, được %v", who, err)
			}
			if _, err := e.svc.ListClasses(ctx, e.actors[who].ID, e.orgA.ID); !errors.Is(err, ErrOrgStudentForbidden) {
				t.Errorf("%s ListClasses: muốn từ chối, được %v", who, err)
			}
		}
		// Chủ tổ chức A không đọc được tổ chức B.
		if _, err := e.svc.ListStudents(ctx, e.actors["owner"].ID, e.orgB.ID, OrgStudentFilter{}); !errors.Is(err, ErrOrgStudentForbidden) {
			t.Errorf("chủ A đọc B: muốn từ chối, được %v", err)
		}
	})

	t.Run("lọc theo lớp, mức cảnh báo, tìm tên", func(t *testing.T) {
		owner := e.actors["owner"].ID
		out, err := e.svc.ListStudents(ctx, owner, e.orgA.ID, OrgStudentFilter{ClassID: &classA.ID})
		if err != nil || len(out.Items) != 1 || out.Items[0].Student.ID != inClass.ID {
			t.Fatalf("lọc lớp A: %v %+v", err, out)
		}
		if _, err := e.svc.ListStudents(ctx, owner, e.orgA.ID, OrgStudentFilter{ClassID: &classB.ID}); !isNotFound(err) {
			t.Errorf("lọc theo lớp của tổ chức B phải 404, được %v", err)
		}
		if _, err := e.svc.ListStudents(ctx, owner, e.orgA.ID, OrgStudentFilter{ClassID: &personal.ID}); !isNotFound(err) {
			t.Errorf("lọc theo lớp cá nhân phải 404, được %v", err)
		}
		for level, want := range map[string]int{"high": 1, "medium": 0, "none": 3, "any": 1} {
			out, err := e.svc.ListStudents(ctx, owner, e.orgA.ID, OrgStudentFilter{AlertLevel: level})
			if err != nil || len(out.Items) != want {
				t.Errorf("alert_level=%s: muốn %d, được %d (%v)", level, want, len(out.Items), err)
			}
		}
		out, err = e.svc.ListStudents(ctx, owner, e.orgA.ID, OrgStudentFilter{Query: "binh"})
		if err != nil || len(out.Items) != 1 || out.Items[0].Student.ID != memberOnly.ID {
			t.Errorf("tìm 'binh' không dấu: %v %+v", err, out)
		}
		if out, _ := e.svc.ListStudents(ctx, owner, e.orgA.ID, OrgStudentFilter{Query: "Dung"}); len(out.Items) != 0 {
			t.Errorf("tìm học viên lớp cá nhân phải rỗng, được %d", len(out.Items))
		}
		if out, _ := e.svc.ListStudents(ctx, owner, e.orgA.ID, OrgStudentFilter{Query: "%"}); len(out.Items) != 0 {
			t.Errorf("ký tự %% phải khớp literal, được %d", len(out.Items))
		}
		for _, bad := range []OrgStudentFilter{{Sort: "email"}, {Order: "sideways"}, {AlertLevel: "x"}} {
			if _, err := e.svc.ListStudents(ctx, owner, e.orgA.ID, bad); err == nil {
				t.Errorf("bộ lọc sai %+v phải bị từ chối", bad)
			}
		}
	})

	t.Run("sắp xếp và phân trang giữ tổng", func(t *testing.T) {
		owner := e.actors["owner"].ID
		p1, err := e.svc.ListStudents(ctx, owner, e.orgA.ID, OrgStudentFilter{Page: 1, PageSize: 2})
		if err != nil || len(p1.Items) != 2 || p1.Total != 4 {
			t.Fatalf("trang 1: %v %+v", err, p1)
		}
		p2, _ := e.svc.ListStudents(ctx, owner, e.orgA.ID, OrgStudentFilter{Page: 2, PageSize: 2})
		if len(p2.Items) != 2 || p2.Total != 4 {
			t.Fatalf("trang 2: %+v", p2)
		}
		p9, _ := e.svc.ListStudents(ctx, owner, e.orgA.ID, OrgStudentFilter{Page: 9, PageSize: 2})
		if len(p9.Items) != 0 || p9.Total != 4 {
			t.Fatalf("trang vượt cuối vẫn phải mang tổng: %+v", p9)
		}
		byAlerts, _ := e.svc.ListStudents(ctx, owner, e.orgA.ID, OrgStudentFilter{Sort: "alerts"})
		if byAlerts.Items[0].Student.ID != inClass.ID {
			t.Errorf("sort alerts desc: người nhiều cảnh báo nhất phải đứng đầu")
		}
	})

	t.Run("danh sách lớp để lọc chỉ gồm lớp của tổ chức", func(t *testing.T) {
		classes, err := e.svc.ListClasses(ctx, e.actors["academic"].ID, e.orgA.ID)
		if err != nil || len(classes) != 2 {
			t.Fatalf("muốn 2 lớp A (active + archived), được %v %v", classes, err)
		}
		for _, c := range classes {
			if c.ID == classB.ID || c.ID == personal.ID {
				t.Errorf("lộ lớp ngoài tổ chức: %v", c)
			}
		}
	})

	t.Run("tổ chức xoá mềm không còn ai đọc được", func(t *testing.T) {
		gone := e.org()
		e.backfill()
		u := e.user("gone-owner")
		e.grantOrgRole(u, gone, e.roleNamed(gone, "ORG_OWNER"))
		if _, err := e.svc.ListStudents(ctx, u.ID, gone.ID, OrgStudentFilter{}); err != nil {
			t.Fatalf("trước khi xoá: %v", err)
		}
		if err := e.db.Delete(&gone).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.ListStudents(ctx, u.ID, gone.ID, OrgStudentFilter{}); !errors.Is(err, ErrOrgStudentForbidden) {
			t.Errorf("tổ chức đã xoá: muốn từ chối, được %v", err)
		}
	})
}

func isNotFound(err error) bool {
	var ae *apperr.KnownError
	return errors.As(err, &ae) && ae.Status == 404
}

// Chưa có cột courses.organization_id (ORG-1.1 chưa vào): danh bạ vẫn chạy theo vai ORG_STUDENT và lớp của tổ chức.
func TestOrgStudentDirectory_KhongCoCotKhoaHocCuaToChuc_Postgres(t *testing.T) {
	e := newOrgStudentEnv(t)
	var has bool
	e.db.Raw(`SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = 'courses' AND column_name = 'organization_id')`).Scan(&has)
	if has {
		t.Skip("schema đã có courses.organization_id (ORG-1.1), nhánh không-cột không còn xảy ra")
	}
	classA := e.mkClass(&e.orgA, "active")
	stu := e.student("Lan Lớp")
	e.enroll(stu, classA, 5)
	out, err := e.svc.ListStudents(context.Background(), e.actors["owner"].ID, e.orgA.ID, OrgStudentFilter{Query: "lan"})
	if err != nil || len(out.Items) != 1 || out.Items[0].Student.ID != stu.ID || out.Items[0].CourseCount != 0 {
		t.Fatalf("muốn đúng Lan Lớp, được %v %+v", err, out)
	}
}

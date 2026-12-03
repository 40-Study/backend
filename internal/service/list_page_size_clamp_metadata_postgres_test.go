package service

// Danh sách lớp, học viên/giảng viên của lớp, bài tập của lớp/phiên và voucher đã lưu: page_size (limit) quá trần bị
// KẸP về trần chứ không rơi về mặc định, và metadata báo đúng giá trị đã kẹp (không echo số client gửi). Trước đây lớp
// trả page_size 20 cho page_size=500, bài tập theo lớp/phiên báo page_size 500 trong khi chỉ lấy 100 dòng.

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type pageMeta struct{ page, pageSize int }

var clampCases = []struct {
	page, pageSize int
	want           pageMeta
}{
	{1, 500, pageMeta{1, 100}}, // quá trần: kẹp về 100 (trước đây 20 ở lớp, 500 ở bài tập)
	{0, 0, pageMeta{1, 20}},    // thiếu: mặc định
	{2, 30, pageMeta{2, 30}},
}

func TestClassLists_PageSizeKepVeTranVaBaoDung_Postgres(t *testing.T) {
	e := newR5ClassEnv(t)
	ctx := context.Background()
	class := e.classInOrgA(t)

	lists := map[string]func(page, size int) (pageMeta, error){
		"GetAllClasses": func(p, s int) (pageMeta, error) {
			r, err := e.classes.GetAllClasses(ctx, e.systemAdmin.ID, true, p, s, "", "")
			if err != nil {
				return pageMeta{}, err
			}
			return pageMeta{r.Page, r.PageSize}, nil
		},
		"GetOrganizationClasses": func(p, s int) (pageMeta, error) {
			r, err := e.classes.GetOrganizationClasses(ctx, e.orgA.ID, p, s, "", "")
			if err != nil {
				return pageMeta{}, err
			}
			return pageMeta{r.Page, r.PageSize}, nil
		},
		"GetTeachersByClass": func(p, s int) (pageMeta, error) {
			r, err := e.classes.GetTeachersByClass(ctx, class.ID, e.systemAdmin.ID, true, p, s)
			if err != nil {
				return pageMeta{}, err
			}
			return pageMeta{r.Page, r.PageSize}, nil
		},
		"GetStudentsByClass": func(p, s int) (pageMeta, error) {
			r, err := e.classes.GetStudentsByClass(ctx, class.ID, e.systemAdmin.ID, true, p, s)
			if err != nil {
				return pageMeta{}, err
			}
			return pageMeta{r.Page, r.PageSize}, nil
		},
	}
	for name, list := range lists {
		for _, c := range clampCases {
			got, err := list(c.page, c.pageSize)
			if err != nil {
				t.Fatalf("%s(page=%d, page_size=%d): %v", name, c.page, c.pageSize, err)
			}
			if got != c.want {
				t.Errorf("%s(page=%d, page_size=%d) báo %+v, muốn %+v", name, c.page, c.pageSize, got, c.want)
			}
		}
	}
}

func TestAssignmentLists_PageSizeKepVeTranVaBaoDung_Postgres(t *testing.T) {
	f := newS2Fixture(t)
	ctx := context.Background()
	teacher := f.user("clamp-teacher")
	class := model.Class{Name: "QA clamp", Status: "active", CreatedBy: &teacher.ID}
	mustCreate(t, f.db, &class)
	mustCreate(t, f.db, &model.TeacherClass{TeacherID: teacher.ID, ClassID: class.ID, Role: "primary"})
	session := model.LivestreamSession{Title: "s", HostID: teacher.ID, ClassID: class.ID, RoomName: "room-" + uuid.NewString()[:8]}
	mustCreate(t, f.db, &session)
	const n = 105 // > trần 100 để thấy số dòng thật bị kẹp
	for i := 0; i < n; i++ {
		mustCreate(t, f.db, &model.Assignment{ClassID: &class.ID, Type: "homework", Title: "QA clamp", Description: "d",
			Language: []string{"python"}, IsPublished: true})
		mustCreate(t, f.db, &model.Assignment{SessionID: &session.ID, Type: "homework", Title: "QA clamp", Description: "d",
			Language: []string{"python"}, IsPublished: true})
	}

	classRepo := repository.NewClassRepository(f.db)
	svc := NewAssignmentService(repository.NewAssignmentRepository(f.db), repository.NewTestCaseRepository(f.db),
		repository.NewSubmissionRepository(f.db), classRepo, nil)
	svc.SetOrgAccess(NewClassOrgAccess(classRepo, repository.NewCourseRepository(f.db), nil))

	for _, c := range clampCases {
		byClass, err := svc.GetByClass(ctx, teacher.ID, false, class.ID, c.page, c.pageSize)
		if err != nil {
			t.Fatalf("GetByClass(%d, %d): %v", c.page, c.pageSize, err)
		}
		bySession, err := svc.GetBySession(ctx, teacher.ID, true, session.ID, c.page, c.pageSize)
		if err != nil {
			t.Fatalf("GetBySession(%d, %d): %v", c.page, c.pageSize, err)
		}
		for name, r := range map[string][2]int{
			"GetByClass":   {byClass.Page, byClass.PageSize},
			"GetBySession": {bySession.Page, bySession.PageSize},
		} {
			if (pageMeta{r[0], r[1]}) != c.want {
				t.Errorf("%s(page=%d, page_size=%d) báo page=%d page_size=%d, muốn %+v", name, c.page, c.pageSize, r[0], r[1], c.want)
			}
		}
		if c.pageSize == 500 && (len(byClass.Data) != 100 || len(bySession.Data) != 100) {
			t.Errorf("page_size=500: lớp %d dòng, phiên %d dòng, muốn 100 (khớp page_size báo về)", len(byClass.Data), len(bySession.Data))
		}
	}
}

func TestGetUserSavedVouchers_LimitQuaTranBiKep_Postgres(t *testing.T) {
	f := newOrderFixture(t)
	vs, _ := newFirstOrderServices(f)
	u := f.user()
	const n = 3
	for i := 0; i < n; i++ {
		f.saveVoucherFor(u, firstOrderVoucher(f, false))
	}
	// offset âm trước đây lọt thẳng xuống OFFSET -5 (lỗi SQL); limit 0 về mặc định thay vì LIMIT 0.
	for _, c := range []struct{ limit, offset int }{{500, -5}, {0, 0}} {
		views, total, err := vs.GetUserSavedVouchers(context.Background(), u, c.limit, c.offset)
		if err != nil || total != n || len(views) != n {
			t.Errorf("GetUserSavedVouchers(limit=%d, offset=%d): %d dòng total=%d err=%v, muốn %d", c.limit, c.offset, len(views), total, err, n)
		}
	}
}

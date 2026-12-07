package service

// Postgres thật: một học viên chỉ học MỘT lớp mỗi khoá (409 ERR_ALREADY_IN_COURSE_CLASS nêu lớp đang học), chặn ở mọi đường vào
// lớp: giáo viên thêm tay, học viên chọn lớp lúc thêm giỏ/mua/ghi danh, phụ huynh mua cho con (cùng đường mua), đổi khoá của lớp.
// Lớp không gắn khoá và lớp của khoá khác không bị ràng buộc.

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func assertAlreadyInCourseClass(t *testing.T, err error, current model.Class, label string) *apperr.KnownError {
	t.Helper()
	known := assertClassErr(t, err, http.StatusConflict, ErrStudentAlreadyInCourseClassCode, label)
	if known.Fields["class_id"] != current.ID || known.Fields["class_name"] != current.Name {
		t.Fatalf("%s: fields = %v, muốn nêu lớp đang học %s (%s)", label, known.Fields, current.Name, current.ID)
	}
	return known
}

func TestOneClassPerCourse_GiaoVienThemTayBiChan_Postgres(t *testing.T) {
	e := newR5ClassEnv(t)
	ctx := context.Background()
	classA := e.classInOrgA(t) // e.student đang học
	course := *classA.CourseID
	classB := model.Class{Name: "lớp B cùng khoá", CourseID: &course, Status: "active", OrganizationID: &e.orgA.ID}
	mustCreate(t, e.db, &classB)
	e.enrollInClassCourse(t, classA, e.student)
	enroll := func(class model.Class, u model.User) error {
		_, err := e.classes.EnrollStudentToClass(ctx, class.ID, e.ownerA.ID, false, dto.EnrollStudentDTO{StudentID: u.ID})
		return err
	}

	// Đã học lớp A: thêm vào lớp B cùng khoá bị chặn, nêu lớp A.
	assertAlreadyInCourseClass(t, enroll(classB, e.student), classA, "thêm vào lớp thứ hai cùng khoá")
	if e.studentInClass(t, classB, e.student) {
		t.Fatal("bị chặn mà học viên vẫn vào lớp B")
	}
	// Thêm lại đúng lớp đang học: vẫn là lỗi "đã trong lớp" cũ, không phải xung đột lớp khác.
	if err := enroll(classA, e.student); err == nil || errors.As(err, new(*apperr.KnownError)) {
		t.Fatalf("thêm lại đúng lớp đang học: err=%v, muốn lỗi 'đã ghi danh' thường", err)
	}

	// Lớp không gắn khoá và lớp của khoá khác không bị ràng buộc.
	free := model.Class{Name: "lớp không khoá", Status: "active", OrganizationID: &e.orgA.ID}
	mustCreate(t, e.db, &free)
	e.grant(e.student, e.orgA, e.orgRole(e.orgA, "THANH_VIEN")) // lớp tổ chức không gắn khoá chỉ nhận thành viên
	if err := enroll(free, e.student); err != nil {
		t.Fatalf("lớp không gắn khoá bị chặn nhầm: %v", err)
	}
	otherCourse := e.course(e.instructor)
	classOther := model.Class{Name: "lớp khoá khác", CourseID: &otherCourse.ID, Status: "active", OrganizationID: &e.orgA.ID}
	mustCreate(t, e.db, &classOther)
	mustCreate(t, e.db, &model.Enrollment{UserID: e.student.ID, CourseID: otherCourse.ID})
	if err := enroll(classOther, e.student); err != nil {
		t.Fatalf("lớp của khoá khác bị chặn nhầm: %v", err)
	}

	// Gỡ khỏi lớp A (chỉ admin hệ thống được gỡ) rồi vào lớp B được (luật chỉ xét lớp đang học).
	if err := e.classes.RemoveStudentFromClass(ctx, classA.ID, e.student.ID, e.ownerA.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := enroll(classB, e.student); err != nil {
		t.Fatalf("sau khi gỡ khỏi lớp A phải vào được lớp B: %v", err)
	}
}

func (e *r5ClassEnv) studentInClass(t *testing.T, class model.Class, u model.User) bool {
	t.Helper()
	ok, err := repository.NewClassRepository(e.db).StudentClassExists(context.Background(), class.ID, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

// Hai lượt thêm đồng thời vào hai lớp cùng khoá: đúng một lượt thắng (khoá tư vấn theo học viên + khoá).
func TestOneClassPerCourse_ThemDongThoiChiMotLop_Postgres(t *testing.T) {
	e := newR5ClassEnv(t)
	ctx := context.Background()
	classA := e.classInOrgA(t)
	course := *classA.CourseID
	classB := model.Class{Name: "lớp B", CourseID: &course, Status: "active", OrganizationID: &e.orgA.ID}
	mustCreate(t, e.db, &classB)
	// Gỡ học viên khỏi lớp A của fixture; thêm đồng thời e.newStudent vào hai lớp.
	e.enrollInClassCourse(t, classA, e.newStudent)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, c := range []model.Class{classA, classB} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = e.classes.EnrollStudentToClass(ctx, c.ID, e.ownerA.ID, false, dto.EnrollStudentDTO{StudentID: e.newStudent.ID})
		}()
	}
	wg.Wait()
	ok, blocked := 0, 0
	for _, err := range errs {
		var known *apperr.KnownError
		switch {
		case err == nil:
			ok++
		case errors.As(err, &known) && known.Code == ErrStudentAlreadyInCourseClassCode:
			blocked++
		default:
			t.Fatalf("lỗi ngoài dự kiến: %v", err)
		}
	}
	if ok != 1 || blocked != 1 {
		t.Fatalf("thắng=%d bị chặn=%d, muốn 1/1", ok, blocked)
	}
	var n int64
	e.db.Model(&model.StudentClass{}).Where("student_id = ? AND class_id IN ?", e.newStudent.ID, []uuid.UUID{classA.ID, classB.ID}).Count(&n)
	if n != 1 {
		t.Fatalf("học viên ở %d lớp của khoá, muốn 1", n)
	}
}

func TestOneClassPerCourse_DoiKhoaCuaLopCoHocVienTrung_Postgres(t *testing.T) {
	e := newR5ClassEnv(t)
	ctx := context.Background()
	inA := e.classInOrgA(t) // e.student đang học, khoá K1
	targetCourse := markCohort(t, e.db, e.course(e.instructor))
	target := model.Class{Name: "lớp khoá đích", CourseID: &targetCourse.ID, Status: "active", OrganizationID: &e.orgA.ID}
	mustCreate(t, e.db, &target)
	mustCreate(t, e.db, &model.StudentClass{StudentID: e.student.ID, ClassID: target.ID, Status: "active"})

	// Đưa lớp inA sang khoá đích: e.student sẽ học hai lớp của khoá đích -> chặn, khoá của lớp giữ nguyên.
	_, err := e.classes.UpdateClass(ctx, inA.ID, e.instructor.ID, false, dto.UpdateClassDTO{CourseID: &targetCourse.ID})
	known := assertAlreadyInCourseClass(t, err, target, "đổi khoá tạo học viên học hai lớp")
	if known.Fields["student_id"] != e.student.ID {
		t.Fatalf("fields = %v, muốn nêu học viên trùng", known.Fields)
	}
	var after model.Class
	if err := e.db.First(&after, "id = ?", inA.ID).Error; err != nil || after.CourseID == nil || *after.CourseID != *inA.CourseID {
		t.Fatalf("khoá của lớp bị đổi dù bị chặn: %+v %v", after.CourseID, err)
	}
	// Không trùng học viên thì đổi được.
	if err := e.db.Where("class_id = ? AND student_id = ?", target.ID, e.student.ID).Delete(&model.StudentClass{}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := e.classes.UpdateClass(ctx, inA.ID, e.instructor.ID, false, dto.UpdateClassDTO{CourseID: &targetCourse.ID}); err != nil {
		t.Fatalf("đổi khoá không trùng bị chặn nhầm: %v", err)
	}
}

func TestOneClassPerCourse_ChonLopLucThemGioMuaGhiDanh_Postgres(t *testing.T) {
	f := newCSFixture(t)
	ctx := context.Background()
	teacher, student, other := f.user("teacher"), f.user("student"), f.user("other")
	course := f.course(teacher, "Khoá một lớp", 499000)
	cur, next := f.class(course, "Lớp đang học"), f.class(course, "Lớp muốn thêm")
	mustCreate(t, f.db, &model.StudentClass{StudentID: student.ID, ClassID: cur.ID, Status: "active"})

	// Chọn lớp thứ hai của cùng khoá: 409 ở bộ kiểm chung, giỏ và đơn (đơn của phụ huynh mua cho con đi cùng đường này).
	_, err := f.sel.ResolveClassPickFor(ctx, student.ID, course.ID, next.ID)
	assertAlreadyInCourseClass(t, err, cur, "chọn lớp thứ hai (bộ kiểm chung)")
	_, err = f.cart.AddToCart(ctx, student.ID, dto.AddToCartDTO{CourseID: course.ID, ClassID: &next.ID})
	assertAlreadyInCourseClass(t, err, cur, "thêm giỏ với lớp thứ hai")
	if in, _ := f.cart.CheckCourseInCart(ctx, student.ID, course.ID); in {
		t.Fatal("bị chặn mà khoá vẫn vào giỏ")
	}
	_, err = f.buyNowWith(student, course.ID, dto.ClassSelectionDTO{CourseID: course.ID, ClassID: next.ID})
	assertAlreadyInCourseClass(t, err, cur, "mua ngay với lớp thứ hai")

	// Chọn đúng lớp đang học thì không phải xung đột; người khác chưa học lớp nào chọn lớp nào cũng được.
	if got, err := f.sel.ResolveClassPickFor(ctx, student.ID, course.ID, cur.ID); err != nil || got.ID != cur.ID {
		t.Fatalf("chọn đúng lớp đang học: %v, %v", got, err)
	}
	if got, err := f.sel.ResolveClassPickFor(ctx, other.ID, course.ID, next.ID); err != nil || got.ID != next.ID {
		t.Fatalf("học viên chưa có lớp: %v, %v", got, err)
	}
}

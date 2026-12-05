package service

// ORG-2.2 (Postgres thật): hồ sơ học viên của tổ chức chỉ chứa dữ liệu phát sinh TRONG tổ chức. Học viên cùng lúc học lớp cá nhân
// của giảng viên, lớp + khoá + đơn của tổ chức khác, khoá cá nhân: không thứ nào lọt vào hồ sơ ở tổ chức A (lớp, chỉ số, cảnh báo,
// khoá, điểm danh, điểm, đánh giá AI, đơn hàng, chuỗi ngày học). Vai ORG_ACCOUNTANT / ORG_TEACHER / ORG_STUDENT / người ngoài /
// chủ tổ chức khác bị từ chối; học viên không thuộc tổ chức 404.
// Bỏ điều kiện tổ chức ở orgFees thì ca "đơn lẫn khoá cá nhân" ĐỎ; bỏ phạm vi tổ chức ở tab (WithInsightOrgScope) thì ca điểm danh /
// điểm / đánh giá của lớp B và lớp cá nhân ĐỎ.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/model"
)

type orgProfileFx struct {
	*orgStudentEnv
	teacher                                             model.User
	stu                                                 model.User
	classA, classB, personal                            model.Class
	courseA, courseB, courseP                           model.Course
	sessA, sessB, sessP                                 model.ClassSession
	orgOrderA, mixedOrder, otherOrgOrder, personalOrder model.Order
}

func (f *orgProfileFx) order(buyer model.User, status string, items ...model.OrderItem) model.Order {
	f.t.Helper()
	total := decimal.Zero
	for _, it := range items {
		total = total.Add(it.FinalPrice)
	}
	o := model.Order{UserID: buyer.ID, BuyerID: buyer.ID, BeneficiaryUserID: buyer.ID, OrderNumber: "ORD-" + uuid.NewString()[:10],
		Subtotal: total, TotalAmount: total, Status: status, Currency: "VND"}
	mustCreate(f.t, f.db, &o)
	for i := range items {
		items[i].OrderID = o.ID
		items[i].Price = items[i].FinalPrice
		mustCreate(f.t, f.db, &items[i])
	}
	return o
}

func (f *orgProfileFx) session(c model.Class, status model.AttendanceStatus) model.ClassSession {
	f.t.Helper()
	d := f.now.AddDate(0, 0, -1)
	s := model.ClassSession{ClassID: c.ID, SessionNumber: 1, Date: time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC),
		StartTime: "08:00", EndTime: "09:30", Status: model.SessionCompleted}
	mustCreate(f.t, f.db, &s)
	mustCreate(f.t, f.db, &model.SessionAttendance{SessionID: s.ID, StudentID: f.stu.ID, Status: status})
	return s
}

func (f *orgProfileFx) grade(c model.Class, title string, score int64) {
	f.t.Helper()
	mustCreate(f.t, f.db, &model.Grade{StudentID: f.stu.ID, ClassID: c.ID, GradeType: model.GradeType("midterm"), Title: title,
		Score: decimal.NewFromInt(score), MaxScore: decimal.NewFromInt(100), Weight: decimal.NewFromInt(1), GradedBy: f.teacher.ID})
}

func (f *orgProfileFx) evaluation(classID *uuid.UUID, courseID *uuid.UUID, title string) {
	f.t.Helper()
	mustCreate(f.t, f.db, &model.SessionEvaluation{StudentID: f.stu.ID, SourceType: "live", SourceSessionID: uuid.New(), ClassID: classID, CourseID: courseID,
		SessionTitle: title, SessionStartedAt: f.now, SessionEndedAt: f.now, OverallScore: 80, PerformanceBand: "good", RiskLevel: "low"})
}

func newOrgProfileFx(t *testing.T) *orgProfileFx {
	t.Helper()
	f := &orgProfileFx{orgStudentEnv: newOrgStudentEnv(t)}
	f.withCourseOrgColumn()
	f.teacher = f.user("teacher")
	f.stu = f.student("Học Viên Chung")
	f.classA, f.classB, f.personal = f.mkClass(&f.orgA, "active"), f.mkClass(&f.orgB, "active"), f.mkClass(nil, "active")
	mustCreate(t, f.db, &model.TeacherClass{TeacherID: f.teacher.ID, ClassID: f.personal.ID, Role: "primary"})
	f.courseA, f.courseB = f.orgCourse(f.orgA, f.teacher), f.orgCourse(f.orgB, f.teacher)
	f.courseP = model.Course{InstructorID: f.teacher.ID, Title: "Khoá cá nhân", Slug: "p-" + uuid.NewString()[:10], Status: model.CourseStatusPublished, Level: "beginner"}
	mustCreate(t, f.db, &f.courseP)
	for _, c := range []model.Class{f.classA, f.classB, f.personal} {
		f.enroll(f.stu, c, 40)
	}
	f.sessA, f.sessB, f.sessP = f.session(f.classA, model.AttendancePresent), f.session(f.classB, model.AttendanceAbsent), f.session(f.personal, model.AttendanceAbsent)
	f.grade(f.classA, "Giữa kỳ A", 90)
	f.grade(f.classB, "Giữa kỳ B", 10)
	f.grade(f.personal, "Giữa kỳ cá nhân", 20)
	f.alert(f.stu, f.classA, model.StudentAlertSignalInactive)
	f.alert(f.stu, f.classB, model.StudentAlertSignalInactive)
	f.alert(f.stu, f.personal, model.StudentAlertSignalInactive)
	mustCreate(t, f.db, &model.Enrollment{UserID: f.stu.ID, CourseID: f.courseA.ID, ProgressPercent: decimal.NewFromInt(40)})
	mustCreate(t, f.db, &model.Enrollment{UserID: f.stu.ID, CourseID: f.courseB.ID, ProgressPercent: decimal.NewFromInt(90)})
	mustCreate(t, f.db, &model.Enrollment{UserID: f.stu.ID, CourseID: f.courseP.ID, ProgressPercent: decimal.NewFromInt(70)})
	f.evaluation(&f.classA.ID, nil, "Buổi lớp A")
	f.evaluation(&f.classB.ID, nil, "Buổi lớp B")
	f.evaluation(nil, &f.courseA.ID, "Video khoá A không gắn lớp")
	parent := f.user("parent")
	mustCreate(t, f.db, &model.ParentStudentRelation{ParentUserID: parent.ID, StudentUserID: f.stu.ID, Status: model.ParentStudentStatusActive, Relationship: "parent"})

	// Đơn hàng: của tổ chức A, đơn LẪN (mục tổ chức A + khoá cá nhân), của tổ chức B, của khoá cá nhân.
	f.orgOrderA = f.order(f.stu, "completed", model.OrderItem{CourseID: f.courseA.ID, ClassID: &f.classA.ID, FinalPrice: decimal.NewFromInt(100000)})
	f.mixedOrder = f.order(f.stu, "pending",
		model.OrderItem{CourseID: f.courseA.ID, FinalPrice: decimal.NewFromInt(50000)},
		model.OrderItem{CourseID: f.courseP.ID, FinalPrice: decimal.NewFromInt(70000)})
	f.otherOrgOrder = f.order(f.stu, "completed", model.OrderItem{CourseID: f.courseB.ID, ClassID: &f.classB.ID, FinalPrice: decimal.NewFromInt(300000)})
	f.personalOrder = f.order(f.stu, "completed", model.OrderItem{CourseID: f.courseP.ID, FinalPrice: decimal.NewFromInt(200000)})
	return f
}

func TestOrgStudentProfile_ChiDuLieuCuaToChuc_Postgres(t *testing.T) {
	f := newOrgProfileFx(t)
	ctx := context.Background()

	for _, who := range orgStudentAllowed {
		p, err := f.svc.GetProfile(ctx, f.actors[who].ID, f.orgA.ID, f.stu.ID)
		if err != nil {
			t.Fatalf("%s: %v", who, err)
		}
		if len(p.Classes) != 1 || p.Classes[0].Class.ID != f.classA.ID {
			t.Fatalf("%s: chỉ được lớp A, được %+v", who, p.Classes)
		}
		if got := p.Classes[0]; len(got.OpenAlerts) != 1 || got.Metrics.Attended != 1 || got.Metrics.Absent != 0 {
			t.Errorf("%s: chỉ số / cảnh báo lớp A sai (không được cộng lớp B, lớp cá nhân): %+v", who, got)
		}
		if len(p.Courses) != 1 || p.Courses[0].CourseID != f.courseA.ID || p.Courses[0].ProgressPercentage != 40 {
			t.Errorf("%s: chỉ khoá của tổ chức A, được %+v", who, p.Courses)
		}
		if !p.HasParent || len(p.Parents) != 1 {
			t.Errorf("%s: phụ huynh phải hiện: %+v", who, p.Parents)
		}
		if !p.FeesVisible || p.Fees == nil {
			t.Fatalf("%s: phải thấy học phí", who)
		}
		ids := map[uuid.UUID]dtoOrder{}
		for _, o := range p.Fees.Orders {
			ids[o.ID] = dtoOrder{amount: o.Amount, items: len(o.Items)}
		}
		if len(ids) != 2 {
			t.Fatalf("%s: chỉ 2 đơn (đơn tổ chức + đơn lẫn), được %+v", who, ids)
		}
		if ids[f.orgOrderA.ID].amount != 100000 || ids[f.mixedOrder.ID].amount != 50000 || ids[f.mixedOrder.ID].items != 1 {
			t.Errorf("%s: đơn lẫn chỉ được hiện phần của tổ chức (50000, 1 mục): %+v", who, ids)
		}
		if _, leaked := ids[f.otherOrgOrder.ID]; leaked {
			t.Errorf("%s: lộ đơn của tổ chức B", who)
		}
		if _, leaked := ids[f.personalOrder.ID]; leaked {
			t.Errorf("%s: lộ đơn khoá cá nhân", who)
		}
		if p.Fees.TotalPaid != 100000 {
			t.Errorf("%s: tổng đã đóng chỉ tính đơn hoàn tất của tổ chức, được %v", who, p.Fees.TotalPaid)
		}
	}

	t.Run("vai không có quyền bị từ chối, học viên ngoài tổ chức 404", func(t *testing.T) {
		for _, who := range orgStudentDenied {
			if who == "accountant" { // ORG_FINANCE_VIEW: hồ sơ chỉ học phí (ca riêng bên dưới)
				continue
			}
			if _, err := f.svc.GetProfile(ctx, f.actors[who].ID, f.orgA.ID, f.stu.ID); !errors.Is(err, ErrOrgStudentForbidden) {
				t.Errorf("%s: muốn từ chối, được %v", who, err)
			}
		}
		onlyPersonal := f.student("Chỉ Lớp Cá Nhân")
		f.enroll(onlyPersonal, f.personal, 3)
		onlyB := f.student("Chỉ Tổ Chức B")
		f.enroll(onlyB, f.classB, 3)
		for _, u := range []model.User{onlyPersonal, onlyB} {
			if _, err := f.svc.GetProfile(ctx, f.actors["owner"].ID, f.orgA.ID, u.ID); !errors.Is(err, errOrgStudentNotFound) {
				t.Errorf("%s ngoài tổ chức A: muốn 404, được %v", u.UserName, err)
			}
		}
		if _, err := f.svc.GetProfile(ctx, f.actors["owner"].ID, f.orgA.ID, uuid.New()); !errors.Is(err, errOrgStudentNotFound) {
			t.Errorf("id không tồn tại: muốn 404, được %v", err)
		}
	})

	t.Run("quyền chỉ xem học viên không thấy học phí", func(t *testing.T) {
		viewer := f.user("viewer")
		f.grantOrgRole(viewer, f.orgA, f.role(f.orgA, "CHI_XEM_HV", "ORG_STUDENTS_VIEW"))
		p, err := f.svc.GetProfile(ctx, viewer.ID, f.orgA.ID, f.stu.ID)
		if err != nil || p.FeesVisible || p.Fees != nil || len(p.Classes) != 1 {
			t.Fatalf("muốn hồ sơ không có học phí: %v %+v", err, p)
		}
	})

	t.Run("chỉ quyền học phí: nhận diện + học phí, không lớp / khoá / phụ huynh", func(t *testing.T) {
		p, err := f.svc.GetProfile(ctx, f.actors["accountant"].ID, f.orgA.ID, f.stu.ID)
		if err != nil || !p.FeesOnly || !p.FeesVisible || p.Fees == nil || len(p.Fees.Orders) != 2 || p.Fees.TotalPaid != 100000 {
			t.Fatalf("kế toán: muốn hồ sơ chỉ học phí (2 đơn, đã đóng 100000): %v %+v", err, p)
		}
		if p.Student.ID != f.stu.ID || len(p.Classes) != 0 || len(p.Courses) != 0 || len(p.Parents) != 0 || p.HasParent {
			t.Errorf("kế toán không được thấy lớp / khoá / phụ huynh: %+v", p)
		}
		// Học viên ngoài tổ chức vẫn 404 với người chỉ có quyền học phí.
		if _, err := f.svc.GetProfile(ctx, f.actors["accountant"].ID, f.orgA.ID, uuid.New()); !errors.Is(err, errOrgStudentNotFound) {
			t.Errorf("kế toán, học viên lạ: muốn 404, được %v", err)
		}
	})

	t.Run("ORG_STUDENTS_MANAGE ngụ ý xem: đọc hồ sơ đầy đủ kèm học phí", func(t *testing.T) {
		mgr := f.user("students-manager")
		f.grantOrgRole(mgr, f.orgA, f.role(f.orgA, "QUAN_LY_HV", "ORG_STUDENTS_MANAGE"))
		p, err := f.svc.GetProfile(ctx, mgr.ID, f.orgA.ID, f.stu.ID)
		if err != nil || p.FeesOnly || !p.FeesVisible || len(p.Classes) != 1 || len(p.Parents) != 1 {
			t.Fatalf("quản lý học viên: muốn hồ sơ đầy đủ: %v %+v", err, p)
		}
		if out, err := f.svc.ListStudents(ctx, mgr.ID, f.orgA.ID, OrgStudentFilter{}); err != nil || out.Total == 0 {
			t.Errorf("quản lý học viên đọc danh bạ: %v %+v", err, out)
		}
	})

	t.Run("thành viên chưa có lớp vẫn có hồ sơ rỗng, không lộ dữ liệu nơi khác", func(t *testing.T) {
		m := f.student("Thành Viên Mới")
		f.member(m, f.orgA)
		f.enroll(m, f.classB, 3) // học ở tổ chức B: không hiện ở A
		p, err := f.svc.GetProfile(ctx, f.actors["academic"].ID, f.orgA.ID, m.ID)
		if err != nil || !p.IsMember || len(p.Classes) != 0 || len(p.Courses) != 0 || len(p.Fees.Orders) != 0 {
			t.Fatalf("muốn hồ sơ rỗng: %v %+v", err, p)
		}
	})

	t.Run("các tab dùng phạm vi tổ chức", func(t *testing.T) {
		owner := f.actors["owner"].ID
		scoped := WithInsightOrgScope(ctx, f.orgA.ID)
		att, err := f.insight.GetStudentAttendance(scoped, owner, f.stu.ID, nil, 1, 50)
		if err != nil || att.Total != 1 || att.Items[0].Class.ID != f.classA.ID || att.Summary.Absent != 0 || att.Summary.Attended != 1 {
			t.Fatalf("điểm danh chỉ lớp A: %v %+v", err, att)
		}
		gr, err := f.insight.GetStudentGrades(scoped, owner, f.stu.ID, nil)
		if err != nil || len(gr.Classes) != 1 || gr.Classes[0].Class.ID != f.classA.ID || len(gr.Classes[0].Grades) != 1 || gr.Classes[0].Grades[0].Score != 90 {
			t.Fatalf("điểm chỉ lớp A: %v %+v", err, gr)
		}
		ev, err := f.insight.GetStudentEvaluations(scoped, owner, f.stu.ID, nil, 1, 50)
		if err != nil || ev.Total != 1 || ev.Items[0].SessionTitle != "Buổi lớp A" {
			t.Fatalf("đánh giá AI chỉ buổi lớp A (không có video theo khoá, lớp B): %v %+v", err, ev)
		}
		// Tiến độ: lớp A gắn KHOÁ CÁ NHÂN của giảng viên (học viên có ghi danh khoá đó) -> không lộ tiến độ khoá cá nhân;
		// gắn khoá của tổ chức A -> có. Bỏ điều kiện courses.organization_id ở GetStudentProgress thì ca đầu ĐỎ.
		setCourse := func(id *uuid.UUID) {
			t.Helper()
			if err := f.db.Model(&model.Class{}).Where("id = ?", f.classA.ID).Update("course_id", id).Error; err != nil {
				t.Fatal(err)
			}
		}
		setCourse(&f.courseP.ID)
		if pr, err := f.insight.GetStudentProgress(scoped, owner, f.stu.ID, nil); err != nil || len(pr.Courses) != 0 {
			t.Fatalf("tiến độ: lớp tổ chức gắn khoá cá nhân không được lộ tiến độ khoá cá nhân: %v %+v", err, pr)
		}
		setCourse(&f.courseA.ID)
		if pr, err := f.insight.GetStudentProgress(scoped, owner, f.stu.ID, nil); err != nil || len(pr.Courses) != 1 || pr.Courses[0].CourseID != f.courseA.ID {
			t.Fatalf("tiến độ: khoá của tổ chức phải hiện: %v %+v", err, pr)
		}
		setCourse(nil)
		// class_id ngoài tổ chức (lớp B, lớp cá nhân): 404, không dò được.
		for _, c := range []model.Class{f.classB, f.personal} {
			if _, err := f.insight.GetStudentAttendance(scoped, owner, f.stu.ID, &c.ID, 1, 10); !errors.Is(err, errInsightStudentNotFound) {
				t.Errorf("class_id %s ngoài tổ chức: muốn 404, được %v", c.Name, err)
			}
		}
		// Người không có quyền tổ chức: tab trả 404 (không có lớp nào trong phạm vi).
		if _, err := f.insight.GetStudentGrades(scoped, f.actors["accountant"].ID, f.stu.ID, nil); !errors.Is(err, errInsightStudentNotFound) {
			t.Errorf("kế toán đọc điểm: muốn 404, được %v", err)
		}
		// Chủ tổ chức B không đọc được tab của tổ chức A.
		if _, err := f.insight.GetStudentGrades(scoped, f.actors["owner-b"].ID, f.stu.ID, nil); !errors.Is(err, errInsightStudentNotFound) {
			t.Errorf("chủ B đọc điểm tổ chức A: muốn 404, được %v", err)
		}
	})

	t.Run("giảng viên cá nhân đồng thời là chủ tổ chức A không kéo lớp cá nhân vào màn tổ chức", func(t *testing.T) {
		// owner dạy lớp cá nhân: màn giảng viên thấy lớp cá nhân, màn tổ chức thì không.
		mustCreate(t, f.db, &model.TeacherClass{TeacherID: f.actors["owner"].ID, ClassID: f.personal.ID, Role: "assistant"})
		own, err := f.insight.GetStudentProfile(ctx, f.actors["owner"].ID, f.stu.ID, nil)
		if err != nil || len(own.Classes) < 2 {
			t.Fatalf("màn giảng viên phải thấy lớp cá nhân + lớp A: %v %+v", err, own)
		}
		p, err := f.svc.GetProfile(ctx, f.actors["owner"].ID, f.orgA.ID, f.stu.ID)
		if err != nil || len(p.Classes) != 1 || p.Classes[0].Class.ID != f.classA.ID {
			t.Fatalf("màn tổ chức chỉ lớp A: %v %+v", err, p.Classes)
		}
	})
}

type dtoOrder struct {
	amount float64
	items  int
}

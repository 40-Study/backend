package service

// Lỗi lộ đáp án trắc nghiệm, tầng service: GetBySession / GetByClass / GetMine (các danh sách dựng
// AssignmentResponseDTO) trả starter_code đã gỡ correctIndex cho người không quản lý bài, còn giảng viên/admin nhận
// bản đầy đủ; chấm điểm vẫn đọc bản đầy đủ trong DB. Bỏ RedactAnswerKey ở toResponseDTOsWithMySubmission thì ĐỎ.

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

const mcStarterPG = `{"type":"multiple_choice","questions":[{"question":"1+1","answers":["1","2"],"correctIndex":1},{"question":"2+2","answers":["4","5"],"correctIndex":0}]}`

type memberGate struct{ members map[uuid.UUID]bool }

func (g memberGate) EnsureSessionMember(_ context.Context, _ uuid.UUID, userID uuid.UUID) error {
	if g.members[userID] {
		return nil
	}
	return ErrNotSessionMember
}

func starterOf(t *testing.T, list *dto.AssignmentListDTO, title string) string {
	t.Helper()
	for _, d := range list.Data {
		if d.Title == title {
			return d.StarterCode
		}
	}
	t.Fatalf("không thấy bài %q trong danh sách (%d bài)", title, len(list.Data))
	return ""
}

func TestAssignmentAnswerKey_ListsHideCorrectIndexFromStudents_Postgres(t *testing.T) {
	f := newS2Fixture(t)
	ctx := context.Background()
	teacher, student := f.user("mc-teacher"), f.user("mc-student")
	class := model.Class{Name: "QA MC", Status: "active", CreatedBy: &teacher.ID}
	mustCreate(t, f.db, &class)
	mustCreate(t, f.db, &model.TeacherClass{TeacherID: teacher.ID, ClassID: class.ID, Role: "primary"})
	mustCreate(t, f.db, &model.StudentClass{StudentID: student.ID, ClassID: class.ID, Status: "active"})
	session := model.LivestreamSession{Title: "s", HostID: teacher.ID, ClassID: class.ID, RoomName: "room-" + uuid.NewString()[:8]}
	mustCreate(t, f.db, &session)

	code := "def solve():\n    pass\n"
	mustCreate(t, f.db, &model.Assignment{ClassID: &class.ID, Type: "homework", Title: "mc-class", Description: "d", Language: []string{"json"}, StarterCode: mcStarterPG, IsPublished: true})
	mustCreate(t, f.db, &model.Assignment{SessionID: &session.ID, Type: "live_coding", Title: "mc-session", Description: "d", Language: []string{"json"}, StarterCode: mcStarterPG, IsPublished: true})
	mustCreate(t, f.db, &model.Assignment{ClassID: &class.ID, Type: "homework", Title: "code-class", Description: "d", Language: []string{"python"}, StarterCode: code, IsPublished: true})

	classRepo := repository.NewClassRepository(f.db)
	svc := NewAssignmentService(repository.NewAssignmentRepository(f.db), repository.NewTestCaseRepository(f.db),
		repository.NewSubmissionRepository(f.db), classRepo, memberGate{members: map[uuid.UUID]bool{student.ID: true}})
	svc.SetOrgAccess(NewClassOrgAccess(classRepo, repository.NewCourseRepository(f.db), nil))

	hidden := func(name, starter string) {
		t.Helper()
		if strings.Contains(starter, "correctIndex") {
			t.Fatalf("%s: học viên vẫn nhận correctIndex: %s", name, starter)
		}
		if !strings.Contains(starter, `"answers"`) || !strings.Contains(starter, "1+1") {
			t.Fatalf("%s: đề/phương án bị mất: %s", name, starter)
		}
	}
	full := func(name, starter string) {
		t.Helper()
		if starter != mcStarterPG {
			t.Fatalf("%s: người quản lý phải nhận bản đầy đủ, nhận %s", name, starter)
		}
	}

	// Học viên.
	bySession, err := svc.GetBySession(ctx, student.ID, false, session.ID, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	hidden("GetBySession/học viên", starterOf(t, bySession, "mc-session"))
	byClass, err := svc.GetByClass(ctx, student.ID, false, class.ID, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	hidden("GetByClass/học viên", starterOf(t, byClass, "mc-class"))
	if got := starterOf(t, byClass, "code-class"); got != code {
		t.Fatalf("starter_code mã nguồn phải giữ nguyên, nhận %q", got)
	}
	mine, err := svc.GetMine(ctx, student.ID, 1, 100)
	if err != nil {
		t.Fatal(err)
	}
	hidden("GetMine/học viên", starterOf(t, mine, "mc-class"))

	// Giảng viên lớp / chủ phiên và admin.
	if bySession, err = svc.GetBySession(ctx, teacher.ID, false, session.ID, 1, 20); err != nil {
		t.Fatal(err)
	}
	full("GetBySession/giảng viên", starterOf(t, bySession, "mc-session"))
	if byClass, err = svc.GetByClass(ctx, teacher.ID, false, class.ID, 1, 20); err != nil {
		t.Fatal(err)
	}
	full("GetByClass/giảng viên", starterOf(t, byClass, "mc-class"))
	if bySession, err = svc.GetBySession(ctx, uuid.New(), true, session.ID, 1, 20); err != nil {
		t.Fatal(err)
	}
	full("GetBySession/admin", starterOf(t, bySession, "mc-session"))
}

// Chấm điểm đọc bản đầy đủ: gỡ đáp án ở bản trả về không được làm bài nộp đúng bị chấm sai.
func TestAssignmentAnswerKey_GradingStillUsesFullKey_Postgres(t *testing.T) {
	e := newLiveJudgeEnv(t, &stallingJudge{status: 3})
	e.setAssignment(t, map[string]interface{}{"language": pq.StringArray{"json"}, "starter_code": mcStarterPG})
	// Học viên đã xem đề qua danh sách (bản đã gỡ) trước khi nộp.
	mine, err := e.assignmentService().GetMine(context.Background(), e.student.ID, 1, 100)
	if err != nil {
		t.Fatal(err)
	}
	if s := starterOf(t, mine, e.assignment.Title); strings.Contains(s, "correctIndex") {
		t.Fatalf("GetMine lộ đáp án: %s", s)
	}
	sub, err := e.svc.Submit(context.Background(), false, dto.CreateSubmissionDTO{AssignmentID: e.assignment.ID.String(), UserID: e.student.ID.String(), Language: "json", Code: `{"answers":[1,0]}`})
	if err != nil {
		t.Fatal(err)
	}
	row := waitForGradedSubmission(t, e.f.db, sub.ID)
	if row.Verdict != model.VerdictAccepted || row.TestCasesPassed != 2 || row.TotalTestCases != 2 {
		t.Fatalf("chấm trắc nghiệm sai: verdict=%s đúng=%d/%d", row.Verdict, row.TestCasesPassed, row.TotalTestCases)
	}
	var stored model.Assignment
	if err := e.f.db.First(&stored, "id = ?", e.assignment.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.StarterCode != mcStarterPG {
		t.Fatalf("bản trong DB bị thay đổi: %s", stored.StarterCode)
	}
}

// Chủ/quản trị tổ chức của lớp thuộc tổ chức thấy đáp án (họ chấm bài lớp tổ chức mình) ở mọi đường đã gỡ: danh sách
// theo lớp, theo phiên và CanSeeAnswerKey (handler GetByID/sandbox dùng). Học viên lớp tổ chức, chủ tổ chức khác và chủ
// đã bị gỡ vai vẫn bị gỡ. Quyền sửa bài không mở thêm: CanManage của chủ tổ chức vẫn false.
func TestAssignmentAnswerKey_OrgOwnerSeesKey_Postgres(t *testing.T) {
	e := newGradeOrgEnv(t)
	ctx := context.Background()
	class := e.classInOrgA(t)
	session := model.LivestreamSession{Title: "s", HostID: e.coTeacher.ID, ClassID: class.ID, RoomName: "room-" + uuid.NewString()[:8]}
	mustCreate(t, e.db, &session)
	byClass := model.Assignment{ClassID: &class.ID, Type: "homework", Title: "mc-org-class", Description: "d", Language: []string{"json"}, StarterCode: mcStarterPG, IsPublished: true}
	bySession := model.Assignment{SessionID: &session.ID, Type: "live_coding", Title: "mc-org-session", Description: "d", Language: []string{"json"}, StarterCode: mcStarterPG, IsPublished: true}
	mustCreate(t, e.db, &byClass)
	mustCreate(t, e.db, &bySession)

	classRepo := repository.NewClassRepository(e.db)
	svc := NewAssignmentService(repository.NewAssignmentRepository(e.db), repository.NewTestCaseRepository(e.db),
		repository.NewSubmissionRepository(e.db), classRepo, memberGate{members: map[uuid.UUID]bool{e.student.ID: true, e.ownerA.ID: true}})
	svc.SetOrgAccess(NewClassOrgAccess(classRepo, repository.NewCourseRepository(e.db), e.checker))

	for _, c := range []struct {
		name  string
		actor model.User
		see   bool
	}{
		{"chủ tổ chức A", e.ownerA, true},
		{"chủ tổ chức B", e.ownerB, false},
		{"chủ A đã bị gỡ vai", e.revokedOwnerA, false},
		{"học viên lớp tổ chức", e.student, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, a := range []model.Assignment{byClass, bySession} {
				got, err := svc.CanSeeAnswerKey(ctx, a.ID, c.actor.ID, false)
				if err != nil || got != c.see {
					t.Fatalf("CanSeeAnswerKey(%s)=%v err=%v, muốn %v", a.Title, got, err, c.see)
				}
			}
		})
	}
	if manage, err := svc.CanManage(ctx, byClass.ID, e.ownerA.ID, false); err != nil || manage {
		t.Fatalf("chủ tổ chức không được nâng quyền sửa bài: CanManage=%v err=%v", manage, err)
	}

	list, err := svc.GetByClass(ctx, e.ownerA.ID, false, class.ID, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if got := starterOf(t, list, "mc-org-class"); got != mcStarterPG {
		t.Fatalf("GetByClass/chủ tổ chức phải thấy đáp án, nhận %s", got)
	}
	if list, err = svc.GetByClass(ctx, e.student.ID, false, class.ID, 1, 20); err != nil {
		t.Fatal(err)
	}
	if got := starterOf(t, list, "mc-org-class"); strings.Contains(got, "correctIndex") {
		t.Fatalf("GetByClass/học viên lộ đáp án: %s", got)
	}
	// GetBySession: chủ tổ chức (ở đây cũng là thành viên phiên, để vào được danh sách) thấy đáp án; học viên thì không.
	sess, err := svc.GetBySession(ctx, e.ownerA.ID, false, session.ID, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if got := starterOf(t, sess, "mc-org-session"); got != mcStarterPG {
		t.Fatalf("GetBySession/chủ tổ chức phải thấy đáp án, nhận %s", got)
	}
	sess, err = svc.GetBySession(ctx, e.student.ID, false, session.ID, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if got := starterOf(t, sess, "mc-org-session"); strings.Contains(got, "correctIndex") {
		t.Fatalf("GetBySession/học viên lộ đáp án: %s", got)
	}
}

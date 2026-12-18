package service

// Postgres thật: lớp cá nhân chỉ tự duyệt đơn xin nghỉ khi người xin nghỉ chịu trách nhiệm về buổi (giảng viên chính duy nhất của lớp
// hoặc người dạy thay hiện tại). Trợ giảng: đơn giữ pending, buổi và người dạy thay
// không đổi, chủ lớp duyệt sau bằng API duyệt. Cờ cancels_session_without_substitute của màn duyệt theo cùng luật.
// Huỷ buổi đã lưu thì lỗi đọc lại buổi bù không làm đơn quay về chờ duyệt.

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// leavePersonalCreate: actor gửi đơn của lớp cá nhân qua service có tự duyệt.
func (e *leaveReviewEnv) leavePersonalCreate(t *testing.T, actor model.User, sess model.ClassSession, sub *model.User) *dto.TeacherLeaveRequestDTO {
	t.Helper()
	in := dto.CreateTeacherLeaveRequestDTO{SessionID: sess.ID.String(), Reason: "Bận việc"}
	if sub != nil {
		in.SubstituteTeacherID = strPtr(sub.ID.String())
	}
	out, err := e.autoApproveLeave().Create(context.Background(), actor.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Trợ giảng đề xuất người dạy thay: đơn chờ duyệt, buổi không đổi, không ai được giao; chủ lớp duyệt sau thì mới giao.
func TestTeacherLeaveSessionPersonal_TroGiangDeXuatNguoiDayThayChoChuLopDuyet(t *testing.T) {
	e := newLeaveReviewEnv(t, nil)
	ctx := context.Background()
	sess := e.session(t, ictDateOffset(5), "08:00", "09:00", nil)

	out := e.leavePersonalCreate(t, e.assistant, sess, &e.substitute)
	if out.Status != model.TeacherLeavePending || out.ReviewedBy != nil || out.SessionOutcome != "" {
		t.Fatalf("trợ giảng đề xuất người dạy thay: %+v", out)
	}
	if sub := e.sessionSubstitute(t, sess.ID); sub != nil {
		t.Fatalf("trợ giảng tự giao buổi cho %v", *sub)
	}
	if st := e.sessionStatus(t, sess.ID); st != model.SessionScheduled {
		t.Fatalf("buổi status %q", st)
	}
	if got := e.notifier.cancelledNoticeUsers(); len(got) != 0 {
		t.Fatalf("đơn chờ duyệt mà đã báo huỷ buổi: %v", got)
	}

	// Không đề xuất gì cũng không tự duyệt.
	noSub := e.session(t, ictDateOffset(6), "08:00", "09:00", nil)
	if out := e.leavePersonalCreate(t, e.assistant, noSub, nil); out.Status != model.TeacherLeavePending {
		t.Fatalf("trợ giảng không đề xuất: %+v", out)
	}

	// Chủ lớp (người tạo lớp) duyệt qua API duyệt có sẵn: lúc này mới giao người dạy thay.
	done, err := e.review.Approve(ctx, e.creator.ID, false, out.ID, dto.ReviewTeacherLeaveRequestDTO{})
	if err != nil || done.Status != model.TeacherLeaveApproved || done.SessionOutcome != dto.LeaveOutcomeSubstituteAssigned {
		t.Fatalf("chủ lớp duyệt: %+v err=%v", done, err)
	}
	if sub := e.sessionSubstitute(t, sess.ID); sub == nil || *sub != e.substitute.ID {
		t.Fatalf("sau khi chủ lớp duyệt, người dạy thay = %v", sub)
	}
}

// Người dạy thay hiện tại của buổi là người chịu trách nhiệm: tự duyệt được, không ai thay thì buổi huỷ.
func TestTeacherLeaveSessionPersonal_NguoiDayThayHienTaiTuDuyet(t *testing.T) {
	e := newLeaveReviewEnv(t, nil)
	sess := e.session(t, ictDateOffset(5), "08:00", "09:00", &e.substitute)
	out := e.leavePersonalCreate(t, e.substitute, sess, nil)
	if out.Status != model.TeacherLeaveApproved || out.SessionOutcome != dto.LeaveOutcomeSessionCancelled {
		t.Fatalf("người dạy thay hiện tại: %+v", out)
	}
	if st := e.sessionStatus(t, sess.ID); st != model.SessionCancelled {
		t.Fatalf("buổi status %q, muốn cancelled", st)
	}
}

// Cờ cancels_session_without_substitute: true khi duyệt không người dạy thay sẽ thật sự huỷ buổi (giảng viên chính duy nhất, hoặc người
// dạy thay hiện tại), false với trợ giảng, buổi đã có người khác dạy thay; chỉ đơn pending. (DB chỉ cho một giảng viên chính mỗi lớp, nên
// nhánh nhiều giảng viên chính của dữ liệu cũ không dựng lại được.)
func TestTeacherLeaveReview_CancelsSessionWithoutSubstituteFlag(t *testing.T) {
	e := newLeaveReviewEnv(t, nil)
	ctx := context.Background()
	flag := func(id uuid.UUID) bool {
		t.Helper()
		got, err := e.review.Get(ctx, e.creator.ID, false, id)
		if err != nil {
			t.Fatal(err)
		}
		list, err := e.review.List(ctx, e.creator.ID, false, dto.TeacherLeaveReviewQuery{ClassID: &e.class.ID, Status: model.TeacherLeavePending})
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range list.Items {
			if it.ID == id && it.CancelsSessionWithoutSubstitute != got.CancelsSessionWithoutSubstitute {
				t.Fatalf("danh sách và chi tiết lệch cờ ở đơn %s", id)
			}
		}
		return got.CancelsSessionWithoutSubstitute
	}
	lead := e.request(t, e.coTeacher, e.session(t, ictDateOffset(5), "08:00", "09:00", nil), nil)
	if !flag(lead.ID) {
		t.Fatal("giảng viên chính duy nhất xin nghỉ: buổi sẽ huỷ nhưng cờ false")
	}
	asst := e.request(t, e.assistant, e.session(t, ictDateOffset(6), "08:00", "09:00", nil), nil)
	if flag(asst.ID) {
		t.Fatal("trợ giảng xin nghỉ: buổi giữ nguyên nhưng cờ true")
	}
	other := e.request(t, e.coTeacher, e.session(t, ictDateOffset(7), "08:00", "09:00", &e.substitute), nil)
	if flag(other.ID) {
		t.Fatal("buổi đã có người khác dạy thay: buổi giữ nguyên nhưng cờ true")
	}
	cur := e.request(t, e.substitute, e.session(t, ictDateOffset(8), "08:00", "09:00", &e.substitute), nil)
	if !flag(cur.ID) {
		t.Fatal("người dạy thay hiện tại xin nghỉ: buổi sẽ huỷ nhưng cờ false")
	}
	if _, err := e.review.Approve(ctx, e.creator.ID, false, lead.ID, dto.ReviewTeacherLeaveRequestDTO{SubstituteTeacherID: strPtr(e.newTeacher.ID.String())}); err != nil {
		t.Fatal(err)
	}
	if flag(lead.ID) {
		t.Fatal("đơn đã duyệt không còn cờ")
	}
}

// progressFailingScheduleRepo: đọc tiến độ điểm danh (bước đọc lại buổi bù sau khi huỷ đã commit) luôn lỗi.
type progressFailingScheduleRepo struct {
	repository.ScheduleRepositoryInterface
}

func (progressFailingScheduleRepo) GetSessionAttendanceProgress(context.Context, []uuid.UUID) (map[uuid.UUID]repository.SessionAttendanceProgress, error) {
	return nil, errors.New("đọc tiến độ điểm danh lỗi")
}

// Huỷ buổi đã commit (có bài nên có buổi bù) mà bước đọc lại buổi bù lỗi: đơn vẫn đã duyệt, buổi vẫn huỷ, học viên vẫn được báo.
func TestTeacherLeaveSessionOrg_DocLaiBuoiBuLoiSauKhiHuyKhongHoanTacDon(t *testing.T) {
	e := newLeaveOrgEnv(t)
	ctx := context.Background()
	student, _ := e.classAudience(t)
	section := model.Section{CourseID: e.course.ID, Title: "Chương 1", DisplayOrder: 1}
	mustCreate(t, e.f.db, &section)
	lesson := model.Lesson{SectionID: section.ID, Title: "Bài 1", DisplayOrder: 1}
	mustCreate(t, e.f.db, &lesson)
	sess := e.session(t, ictDateOffset(5), "08:00", "09:00", nil)
	if err := e.f.db.Model(&model.ClassSession{}).Where("id = ?", sess.ID).Updates(map[string]interface{}{"lesson_id": lesson.ID, "section_id": section.ID}).Error; err != nil {
		t.Fatal(err)
	}
	req := e.request(t, e.coTeacher, sess, nil)

	e.review.canceller = NewScheduleService(progressFailingScheduleRepo{repository.NewScheduleRepository(e.f.db)},
		repository.NewClassRepository(e.f.db), repository.NewCourseRepository(e.f.db), nil, nil).WithSessionNotifier(e.notifier)
	out, err := e.review.Approve(ctx, e.orgAdmin.ID, false, req.ID, dto.ReviewTeacherLeaveRequestDTO{})
	if err != nil || out.Status != model.TeacherLeaveApproved || out.SessionOutcome != dto.LeaveOutcomeSessionCancelled || out.SessionCancel == nil {
		t.Fatalf("duyệt: %+v err=%v", out, err)
	}
	if r := e.leaveRow(t, req.ID); r.Status != model.TeacherLeaveApproved {
		t.Fatalf("đơn bị hoàn tác về %q dù buổi đã huỷ", r.Status)
	}
	if st := e.sessionStatus(t, sess.ID); st != model.SessionCancelled {
		t.Fatalf("buổi status %q, muốn cancelled", st)
	}
	var makeups int64
	e.f.db.Model(&model.ClassSession{}).Where("makeup_for_session_id = ?", sess.ID).Count(&makeups)
	if makeups != 1 || out.SessionCancel.MakeupSession != nil || out.SessionCancel.ClassEndDate == nil {
		t.Fatalf("buổi bù trong DB=%d, phản hồi: %+v", makeups, out.SessionCancel)
	}
	if !e.notifier.cancelledNoticeUsers()[student.ID] {
		t.Fatal("học viên chưa được báo huỷ buổi")
	}
}

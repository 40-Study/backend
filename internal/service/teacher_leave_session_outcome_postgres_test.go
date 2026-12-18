package service

// Postgres thật: danh sách/chi tiết đơn của chính giảng viên cho biết điều đã xảy ra với buổi (suy ra từ buổi, không lưu cột riêng),
// để thẻ đơn không còn nói "tổ chức sẽ sắp xếp người dạy" khi buổi đã huỷ.

import (
	"context"
	"testing"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func TestTeacherLeaveSessionOutcome_DanhSachDonCuaToiNoiDungDieuDaXayRa(t *testing.T) {
	e := newLeaveReviewEnv(t, nil)
	ctx := context.Background()
	svc := e.autoApproveLeave()
	create := func(sess model.ClassSession, sub *string) *dto.TeacherLeaveRequestDTO {
		t.Helper()
		out, err := svc.Create(ctx, e.coTeacher.ID, dto.CreateTeacherLeaveRequestDTO{SessionID: sess.ID.String(), Reason: "Bận việc", SubstituteTeacherID: sub})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	cancelled := e.session(t, ictDateOffset(3), "08:00", "09:00", nil)
	assigned := e.session(t, ictDateOffset(4), "08:00", "09:00", nil)
	cancelledReq := create(cancelled, nil)
	assignedReq := create(assigned, strPtr(e.substitute.ID.String()))
	// Buổi bù do huỷ-dồn-bài thêm vào: gắn tay vì buổi dựng sẵn không có bài để dồn.
	makeupDay := ictDateOffset(20)
	makeup := e.session(t, makeupDay, "08:00", "09:00", nil)
	if err := e.f.db.Model(&model.ClassSession{}).Where("id = ?", makeup.ID).Update("makeup_for_session_id", cancelled.ID).Error; err != nil {
		t.Fatal(err)
	}

	list, err := svc.List(ctx, e.coTeacher.ID, model.TeacherLeaveApproved, 1, 20)
	if err != nil || list.Total != 2 {
		t.Fatalf("list: %+v err=%v", list, err)
	}
	byID := map[string]dto.TeacherLeaveRequestDTO{}
	for _, it := range list.Items {
		byID[it.ID.String()] = it
	}
	if got := byID[cancelledReq.ID.String()]; got.SessionOutcome != dto.LeaveOutcomeSessionCancelled || got.MakeupSessionDate == nil ||
		*got.MakeupSessionDate != makeupDay.Format("2006-01-02") {
		t.Fatalf("đơn buổi huỷ: outcome=%q makeup=%v", got.SessionOutcome, got.MakeupSessionDate)
	}
	if got := byID[assignedReq.ID.String()]; got.SessionOutcome != dto.LeaveOutcomeSubstituteAssigned || got.MakeupSessionDate != nil ||
		got.SubstituteTeacherName == nil {
		t.Fatalf("đơn có người dạy thay: outcome=%q makeup=%v sub=%v", got.SessionOutcome, got.MakeupSessionDate, got.SubstituteTeacherName)
	}

	one, err := svc.Get(ctx, e.coTeacher.ID, cancelledReq.ID)
	if err != nil || one.SessionOutcome != dto.LeaveOutcomeSessionCancelled || one.MakeupSessionDate == nil {
		t.Fatalf("chi tiết đơn buổi huỷ: %+v err=%v", one, err)
	}
}

// Đơn đã duyệt nhưng buổi không đổi (đơn cũ trước luật huỷ buổi, hoặc trợ giảng nghỉ) -> session_unchanged; đơn chờ duyệt / bị từ chối: rỗng.
func TestTeacherLeaveSessionOutcome_KhongDoiVaChuaDuyet(t *testing.T) {
	e := newLeaveOrgEnv(t)
	ctx := context.Background()
	if _, err := e.review.Approve(ctx, e.orgAdmin.ID, false, e.reqA.ID, dto.ReviewTeacherLeaveRequestDTO{}); err != nil {
		t.Fatal(err)
	}
	svc := newLeaveService(e.teacherScheduleEnv)
	got, err := svc.Get(ctx, e.assistant.ID, e.reqA.ID)
	if err != nil || got.Status != model.TeacherLeaveApproved || got.SessionOutcome != dto.LeaveOutcomeSessionUnchanged || got.MakeupSessionDate != nil {
		t.Fatalf("trợ giảng nghỉ đã duyệt: %+v err=%v", got, err)
	}

	sess := e.session(t, ictDateOffset(5), "08:00", "09:00", nil)
	pending := e.request(t, e.coTeacher, sess, nil)
	if got, err := svc.Get(ctx, e.coTeacher.ID, pending.ID); err != nil || got.SessionOutcome != "" {
		t.Fatalf("đơn chờ duyệt không có kết quả: %+v err=%v", got, err)
	}
}

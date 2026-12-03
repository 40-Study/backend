package service

// Không cần Postgres: thông báo kết quả duyệt đơn xin nghỉ (teacher_leave_review_notify.go) gửi đúng người, đúng loại, có data
// để client mở thẳng buổi/lớp/đơn.

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func leaveNoticeFixture() *dto.TeacherLeaveRequestDTO {
	sub, subName, note := uuid.New(), "Cô Lan", "Đã sắp xếp"
	return &dto.TeacherLeaveRequestDTO{
		ID: uuid.New(), TeacherID: uuid.New(), TeacherName: "Thầy Minh", SessionID: uuid.New(), ClassID: uuid.New(),
		ClassName: "Toán 10A", SessionNumber: 3, SessionDate: "2026-12-10", StartTime: "08:00", EndTime: "09:30",
		SubstituteTeacherID: &sub, SubstituteTeacherName: &subName, ReviewNote: &note,
	}
}

func TestTeacherLeaveNotify_DuyetGuiNguoiXinNghiVaNguoiDayThay(t *testing.T) {
	spy := &leaveNotifierSpy{}
	r := leaveNoticeFixture()
	(&TeacherLeaveReviewService{notifier: spy}).notifyDecision(r, true)
	if len(spy.sent) != 2 {
		t.Fatalf("gửi %d thông báo, muốn 2", len(spy.sent))
	}
	result, assigned := spy.sent[0], spy.sent[1]
	if result.NotificationType != model.NotificationTypeTeacherLeaveApproved || len(result.UserIDs) != 1 || result.UserIDs[0] != r.TeacherID {
		t.Fatalf("thông báo kết quả = %+v", result)
	}
	if assigned.NotificationType != model.NotificationTypeSubstituteAssigned || len(assigned.UserIDs) != 1 || assigned.UserIDs[0] != *r.SubstituteTeacherID {
		t.Fatalf("thông báo dạy thay = %+v", assigned)
	}
	for _, n := range spy.sent {
		if n.ReferenceType == nil || *n.ReferenceType != "teacher_leave_request" || n.ReferenceID == nil || *n.ReferenceID != r.ID {
			t.Fatalf("reference = %v/%v", n.ReferenceType, n.ReferenceID)
		}
		var data struct {
			RequestID uuid.UUID `json:"request_id"`
			SessionID uuid.UUID `json:"session_id"`
			ClassID   uuid.UUID `json:"class_id"`
		}
		if err := json.Unmarshal(n.Data, &data); err != nil || data.RequestID != r.ID || data.SessionID != r.SessionID || data.ClassID != r.ClassID {
			t.Fatalf("data = %s err=%v", n.Data, err)
		}
		if !containsString(model.NotificationTypes, n.NotificationType) {
			t.Fatalf("loại %s không có trong CHECK của notifications", n.NotificationType)
		}
	}
}

func TestTeacherLeaveNotify_TuChoiChiGuiNguoiXinNghi(t *testing.T) {
	spy := &leaveNotifierSpy{}
	r := leaveNoticeFixture()
	(&TeacherLeaveReviewService{notifier: spy}).notifyDecision(r, false)
	if len(spy.sent) != 1 || spy.sent[0].NotificationType != model.NotificationTypeTeacherLeaveRejected || spy.sent[0].UserIDs[0] != r.TeacherID {
		t.Fatalf("thông báo từ chối = %+v", spy.sent)
	}
}

func TestTeacherLeaveNotify_KhongCoNotifierThiBoQua(t *testing.T) {
	(&TeacherLeaveReviewService{}).notifyDecision(leaveNoticeFixture(), true) // không panic
}

func TestTeacherLeaveTxErr_GiuLoiNghiepVuBocLoiHaTang(t *testing.T) {
	known := apperr.ConflictCode(ErrTeacherLeaveNotPendingCode, "x")
	if got := leaveTxErr("approve", known); got != error(known) {
		t.Fatalf("lỗi nghiệp vụ bị bọc: %v", got)
	}
	infra := errors.New("db down")
	got := leaveTxErr("approve", infra)
	var k *apperr.KnownError
	if !errors.Is(got, infra) || errors.As(got, &k) {
		t.Fatalf("lỗi hạ tầng = %v", got)
	}
}

func TestAbsencePaging_KepTrangQuaTranDeOffsetKhongTran(t *testing.T) {
	if page, size := absencePaging(1<<62, 50); page != maxListPage || size != 50 {
		t.Fatalf("page=%d size=%d, muốn kẹp về %d", page, size, maxListPage)
	}
	if page, _ := absencePaging(-3, 20); page != 1 {
		t.Fatalf("page âm = %d, muốn 1", page)
	}
	if page, _ := absencePaging(7, 20); page != 7 {
		t.Fatalf("page hợp lệ bị đổi thành %d", page)
	}
}

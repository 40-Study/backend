package service

// GD0 B0e (chốt 04/12/2026): tổ chức hết hạn phí sàn chỉ đọc. Đường ĐỌC phiên live (ensureMemberOfSession: chi tiết
// phiên, người tham gia, bản ghi) của lớp tổ chức vẫn mở cho người dạy (host, giảng viên lớp); vào phòng / chat / bảng
// trắng (partnerSessionGate) vẫn bị chặn; học viên vẫn PARTNER_FEE_EXPIRED. Lớp cá nhân của giảng viên hết hạn giữ khoá
// toàn bộ (luật 02/12), kể cả đường đọc.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestPlatformFee_LivestreamOrgLockedReadOnlyForStaff(t *testing.T) {
	f := newPFFixture(t)
	ctx := context.Background()
	o := f.orgClass()
	live := &LivestreamService{
		participantRepo: repository.NewParticipantRepository(f.db),
		classRepo:       repository.NewClassRepository(f.db),
		courseRepo:      repository.NewCourseRepository(f.db),
	}
	live.SetPartnerGate(f.lock)
	hostSession := liveSession(o.teacher.ID, o.class.ID)
	// Phiên do người khác host: giảng viên lớp đi nhánh "giảng viên của lớp" (không phải host).
	otherHostSession := liveSession(uuid.New(), o.class.ID)

	f.expire(o.sub, time.Hour)
	if err := live.ensureMemberOfSession(ctx, o.teacher.ID, hostSession); err != nil {
		t.Fatalf("tổ chức hết hạn: host đọc phiên của lớp tổ chức phải được (chỉ đọc): %v", err)
	}
	if err := live.ensureMemberOfSession(ctx, o.teacher.ID, otherHostSession); err != nil {
		t.Fatalf("tổ chức hết hạn: giảng viên lớp đọc phiên phải được (chỉ đọc): %v", err)
	}
	if err := live.ensureMemberOfSession(ctx, o.student.ID, hostSession); !errors.Is(err, ErrPartnerLocked) {
		t.Fatalf("tổ chức hết hạn: học viên vẫn bị khoá nội dung: err=%v", err)
	}
	if err := live.ensureMemberOfSession(ctx, f.user("pf-live-outsider").ID, hostSession); !errors.Is(err, ErrNotSessionMember) {
		t.Fatalf("người ngoài không phải thành viên phiên: err=%v", err)
	}
	// Ghi (vào phòng, chat, bảng trắng) vẫn bị chặn.
	if err := live.partnerSessionGate(ctx, o.teacher.ID, hostSession); !errors.Is(err, ErrPartnerFeeExpiredManage) {
		t.Fatalf("tổ chức hết hạn: host ghi / vào phòng phải bị chặn: err=%v", err)
	}

	// Lớp cá nhân của giảng viên hết hạn: khoá toàn bộ, kể cả đọc.
	teacher := f.user("pf-live-personal")
	class := model.Class{Name: "QA PF personal live", Status: "active", CreatedBy: &teacher.ID}
	if err := f.db.Create(&class).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Create(&model.TeacherClass{TeacherID: teacher.ID, ClassID: class.ID, Role: "primary"}).Error; err != nil {
		t.Fatal(err)
	}
	sub := f.assign(model.PlatformFeeTargetTeacher, teacher.ID, f.tier(model.PlatformFeeTargetTeacher).ID, nil)
	f.expire(sub.ID, time.Hour)
	personal := liveSession(teacher.ID, class.ID)
	if err := live.ensureMemberOfSession(ctx, teacher.ID, personal); !errors.Is(err, ErrPartnerFeeExpiredManage) {
		t.Fatalf("giảng viên cá nhân hết hạn: đọc phiên vẫn bị khoá toàn bộ: err=%v", err)
	}
}

func liveSession(host, classID uuid.UUID) *model.LivestreamSession {
	s := &model.LivestreamSession{HostID: host, ClassID: classID}
	s.ID = uuid.New()
	return s
}

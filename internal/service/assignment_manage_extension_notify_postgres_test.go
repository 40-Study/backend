package service

// Học viên xin gia hạn bài thì giảng viên của lớp nhận thông báo "Yêu cầu gia hạn mới" trỏ tới yêu cầu (màn duyệt).
// Postgres thật, schema tạm riêng.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func TestExtensionRequest_NotifiesClassTeachers(t *testing.T) {
	e := newManageEnv(t)
	ctx := context.Background()
	mustCreate(t, e.f.db, &model.TeacherClass{TeacherID: e.owner.ID, ClassID: e.class.ID, Role: "primary"})
	mustCreate(t, e.f.db, &model.TeacherClass{TeacherID: e.coOwner.ID, ClassID: e.class.ID, Role: "assistant"})
	now := time.Now()
	a := e.assignment(t, model.Assignment{IsPublished: true, EndTime: tptr(now.Add(time.Hour))}, twoTests()...)

	until := now.Add(72 * time.Hour)
	er, err := e.svc.CreateExtensionRequest(ctx, a.ID, e.s1.ID, dto.CreateExtensionRequestDTO{Reason: "ốm", RequestedUntil: until.Format(time.RFC3339)})
	if err != nil {
		t.Fatal(err)
	}
	sent := e.notifier.ofType(model.NotificationTypeAssignmentExtensionRequested)
	if len(sent) != 1 {
		t.Fatalf("muốn đúng 1 thông báo yêu cầu gia hạn mới, có %d", len(sent))
	}
	n := sent[0]
	got := map[uuid.UUID]bool{}
	for _, id := range n.UserIDs {
		got[id] = true
	}
	if len(got) != 2 || !got[e.owner.ID] || !got[e.coOwner.ID] {
		t.Fatalf("người nhận phải là giảng viên chính + trợ giảng của lớp, có %v", n.UserIDs)
	}
	if got[e.s1.ID] {
		t.Fatal("học viên xin gia hạn không được nhận thông báo này")
	}
	if n.ReferenceType == nil || *n.ReferenceType != "extension_request" || n.ReferenceID == nil || *n.ReferenceID != er.ID {
		t.Fatalf("thông báo phải trỏ tới yêu cầu gia hạn: %+v", n)
	}
	if n.Title != "Yêu cầu gia hạn mới" || n.Content == "" {
		t.Fatalf("tiêu đề/nội dung: %q / %q", n.Title, n.Content)
	}

	// Xin trùng (409) không tạo thêm thông báo.
	if _, err := e.svc.CreateExtensionRequest(ctx, a.ID, e.s1.ID, dto.CreateExtensionRequestDTO{Reason: "ốm", RequestedUntil: until.Format(time.RFC3339)}); !errors.Is(err, errExtensionExists) {
		t.Fatalf("xin trùng: err=%v", err)
	}
	if n := len(e.notifier.ofType(model.NotificationTypeAssignmentExtensionRequested)); n != 1 {
		t.Fatalf("xin trùng sinh thêm thông báo: %d", n)
	}
}

func TestExtensionRequest_NotifyFailureDoesNotBreakRequest(t *testing.T) {
	e := newManageEnv(t)
	mustCreate(t, e.f.db, &model.TeacherClass{TeacherID: e.owner.ID, ClassID: e.class.ID, Role: "primary"})
	e.notifier.setFail(errors.New("hạ tầng thông báo lỗi"))
	now := time.Now()
	a := e.assignment(t, model.Assignment{IsPublished: true, EndTime: tptr(now.Add(time.Hour))}, twoTests()...)
	er, err := e.svc.CreateExtensionRequest(context.Background(), a.ID, e.s1.ID,
		dto.CreateExtensionRequestDTO{Reason: "ốm", RequestedUntil: now.Add(72 * time.Hour).Format(time.RFC3339)})
	if err != nil || er == nil {
		t.Fatalf("thông báo lỗi không được làm hỏng yêu cầu: %v", err)
	}
}

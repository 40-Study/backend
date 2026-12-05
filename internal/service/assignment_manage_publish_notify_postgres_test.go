package service

// Công bố bài tập của lớp báo "Bài tập mới" (kèm hạn nộp) cho học viên đang học lớp, đúng một lần cho mỗi lần công bố.
// Postgres thật, schema tạm riêng.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

func TestPublish_NotifiesActiveClassStudents(t *testing.T) {
	e := newManageEnv(t)
	e.assignments.SetPublishedHook(e.svc.OnAssignmentPublished)
	ctx := context.Background()
	end := time.Now().Add(48 * time.Hour).Truncate(time.Second)
	a := e.assignment(t, model.Assignment{IsPublished: false, EndTime: tptr(end), Title: "Bài về nhà tuần 3"}, twoTests()...)
	if err := e.f.db.Model(&model.Assignment{}).Where("id = ?", a.ID).Update("is_published", false).Error; err != nil {
		t.Fatal(err)
	}

	if _, err := e.assignments.Publish(ctx, a.ID, nil); err != nil {
		t.Fatal(err)
	}
	sent := e.notifier.ofType(model.NotificationTypeAssignmentPublished)
	if len(sent) != 1 {
		t.Fatalf("muốn đúng 1 thông báo Bài tập mới, có %d", len(sent))
	}
	n := sent[0]
	got := map[uuid.UUID]bool{}
	for _, id := range n.UserIDs {
		got[id] = true
	}
	if len(got) != 3 || !got[e.s1.ID] || !got[e.s2.ID] || !got[e.s3.ID] || got[e.departed.ID] {
		t.Fatalf("người nhận phải là 3 học viên đang học (không có người đã rời lớp): %v", n.UserIDs)
	}
	if n.Title != "Bài tập mới" || !strings.Contains(n.Content, "Bài về nhà tuần 3") || !strings.Contains(n.Content, vnTime(end)) {
		t.Fatalf("nội dung phải có tên bài và hạn nộp: %q", n.Content)
	}
	if n.ReferenceType == nil || *n.ReferenceType != "assignment" || n.ReferenceID == nil || *n.ReferenceID != a.ID {
		t.Fatalf("thông báo phải trỏ tới bài tập: %+v", n)
	}

	// Công bố lại bài đang công bố: không báo lần hai.
	if _, err := e.assignments.Publish(ctx, a.ID, nil); err != nil {
		t.Fatal(err)
	}
	if n := len(e.notifier.ofType(model.NotificationTypeAssignmentPublished)); n != 1 {
		t.Fatalf("công bố lại bài đã công bố sinh thêm thông báo: %d", n)
	}

	// Gỡ công bố rồi công bố lại: học viên được báo lại vì bài xuất hiện trở lại.
	if _, err := e.assignments.Unpublish(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.assignments.Publish(ctx, a.ID, nil); err != nil {
		t.Fatal(err)
	}
	if n := len(e.notifier.ofType(model.NotificationTypeAssignmentPublished)); n != 2 {
		t.Fatalf("công bố lại sau khi gỡ: %d thông báo, muốn 2", n)
	}
}

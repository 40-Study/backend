package asynq_queue

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

// GD2 2.1–2.3: tính lại cảnh báo toàn tổ chức xếp task duy nhất theo tổ chức; lần xếp thứ hai khi task còn chờ trả lỗi "đã xếp"
// do caller truyền, tổ chức khác vẫn xếp được. Handler đọc đúng id tổ chức; payload hỏng không retry.
func TestStudentAlertRecomputeOrg_DuyNhatTheoToChuc(t *testing.T) {
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	q := &Queue{client: asynq.NewClient(opt), mux: asynq.NewServeMux()}
	t.Cleanup(func() { _ = q.client.Close() })
	already := errors.New("already")
	var ran []uuid.UUID
	enqueue := RegisterStudentAlertRecomputeOrg(q, 15*time.Minute, 20*time.Minute, already, func(_ context.Context, id uuid.UUID) error {
		ran = append(ran, id)
		return nil
	})
	orgA, orgB := uuid.New(), uuid.New()
	ctx := context.Background()
	if err := enqueue(ctx, orgA); err != nil {
		t.Fatalf("lần đầu: %v", err)
	}
	if err := enqueue(ctx, orgA); !errors.Is(err, already) {
		t.Fatalf("lần hai cùng tổ chức: muốn already, được %v", err)
	}
	if err := enqueue(ctx, orgB); err != nil {
		t.Fatalf("tổ chức khác: %v", err)
	}
	insp := asynq.NewInspector(opt)
	t.Cleanup(func() { _ = insp.Close() })
	tasks, err := insp.ListPendingTasks(studentAlertRecomputeOrgQueue)
	if err != nil || len(tasks) != 2 {
		t.Fatalf("muốn 2 task chờ, được %d %v", len(tasks), err)
	}
	if tasks[0].Timeout != 15*time.Minute || tasks[0].MaxRetry != 0 {
		t.Errorf("task phải có timeout 15m, không retry: %+v", tasks[0])
	}

	payload, _ := json.Marshal(StudentAlertRecomputeOrgPayload{OrganizationID: orgA})
	if err := HandleStudentAlertRecomputeOrg(func(_ context.Context, id uuid.UUID) error { ran = append(ran, id); return nil })(ctx, payload); err != nil || len(ran) != 1 || ran[0] != orgA {
		t.Fatalf("handler: %v %v", err, ran)
	}
	if err := HandleStudentAlertRecomputeOrg(func(context.Context, uuid.UUID) error { return nil })(ctx, []byte(`{}`)); !errors.Is(err, asynq.SkipRetry) {
		t.Errorf("payload hỏng: muốn SkipRetry, được %v", err)
	}
}

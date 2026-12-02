package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/aiharness"
)

// Một đoạn quá dài bị từ chối; đoạn đúng trần 2000 ký tự vẫn được nhận.
func TestStudyAssist_SaveContextRejectsOverlongSegment(t *testing.T) {
	svc, _ := newLimitsTestService(t)
	key, err := StudyScopeKey(StudyScope{SessionID: uuid.NewString()}, uuid.New())
	if err != nil {
		t.Fatalf("scope key: %v", err)
	}
	long := strings.Repeat("a", studyContextMaxSegmentRunes+1)
	if _, err := svc.SaveContext(context.Background(), key, StudyContextUpdate{
		Segments: []StudySegment{{Start: 0, End: 5, Text: long}}, Append: true,
	}); err == nil {
		t.Fatal("want rejection for segment over the per-segment cap")
	}
	exact := strings.Repeat("a", studyContextMaxSegmentRunes)
	if _, err := svc.SaveContext(context.Background(), key, StudyContextUpdate{
		Segments: []StudySegment{{Start: 0, End: 5, Text: exact}}, Append: true,
	}); err != nil {
		t.Fatalf("segment at the cap must be accepted: %v", err)
	}
}

// Báo cáo giáo viên dừng ở studyReportMaxLearners học sinh thay vì tải toàn bộ hash.
func TestStudyAssist_TeacherReportCapsLearners(t *testing.T) {
	svc, rdb := newLimitsTestService(t)
	sessionID := uuid.NewString()
	key, err := StudyScopeKey(StudyScope{SessionID: sessionID}, uuid.New())
	if err != nil {
		t.Fatalf("scope key: %v", err)
	}
	ctx := context.Background()
	total := studyReportMaxLearners + 5
	for i := 0; i < total; i++ {
		raw, _ := json.Marshal(studyLearner{})
		if err := rdb.HSet(ctx, studyReportKey(key), fmt.Sprintf("learner-%05d", i), raw).Err(); err != nil {
			t.Fatalf("seed learner: %v", err)
		}
	}
	rows, err := svc.Report(ctx, key, uuid.NewString(), true)
	if err != nil {
		t.Fatalf("teacher report: %v", err)
	}
	if len(rows) != studyReportMaxLearners {
		t.Fatalf("want %d rows (cap), got %d (of %d seeded)", studyReportMaxLearners, len(rows), total)
	}
	seen := map[string]bool{}
	for _, r := range rows {
		if seen[r.UserID] {
			t.Fatalf("duplicate learner in report: %s", r.UserID)
		}
		seen[r.UserID] = true
	}
}

// Báo cáo giáo viên báo cắt chỉ khi có học sinh thứ N+1; đúng N học sinh thì không báo cắt.
func TestStudyAssist_TeacherReportTruncationFlag(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		seeded int
		want   bool
	}{
		{studyReportMaxLearners, false},
		{studyReportMaxLearners + 1, true},
	} {
		svc, rdb := newLimitsTestService(t)
		key, err := StudyScopeKey(StudyScope{SessionID: uuid.NewString()}, uuid.New())
		if err != nil {
			t.Fatalf("scope key: %v", err)
		}
		for i := 0; i < tc.seeded; i++ {
			raw, _ := json.Marshal(studyLearner{})
			if err := rdb.HSet(ctx, studyReportKey(key), fmt.Sprintf("learner-%05d", i), raw).Err(); err != nil {
				t.Fatalf("seed: %v", err)
			}
		}
		rows, truncated, err := svc.ReportWithTruncation(ctx, key, uuid.NewString(), true)
		if err != nil || truncated != tc.want || len(rows) != studyReportMaxLearners {
			t.Fatalf("seeded=%d: rows=%d truncated=%v err=%v", tc.seeded, len(rows), truncated, err)
		}
	}
}

// Generate từ chối đoạn quá dài bằng 400 rõ ràng (kiểm tra trước khi ghi ngữ cảnh).
func TestStudyAssist_GenerateRejectsOverlongSegment(t *testing.T) {
	restore := aiharness.SetDefault(aiharness.Config{
		Enabled: true, URL: "http://127.0.0.1:1", Secret: "qa-test-secret",
		Flows: map[string]bool{"study-pool": true}, Timeout: time.Second,
	})
	defer restore()
	svc, _ := newLimitsTestService(t)
	key, err := StudyScopeKey(StudyScope{SessionID: uuid.NewString()}, uuid.New())
	if err != nil {
		t.Fatalf("scope key: %v", err)
	}
	_, err = svc.Generate(context.Background(), key, StudyGenerate{
		StudyScope: StudyScope{SessionID: uuid.NewString()},
		Segments:   []StudySegment{{Start: 0, End: 5, Text: strings.Repeat("a", studyContextMaxSegmentRunes+1)}},
		Count:      1,
	})
	if err == nil || !strings.Contains(err.Error(), "2.000") {
		t.Fatalf("want per-segment 400, got %v", err)
	}
}

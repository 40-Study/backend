package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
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

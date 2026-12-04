package model

import (
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// checkValues đọc danh sách giá trị trong tag `check:<col> IN (...)` của field.
func checkValues(t *testing.T, v interface{}, field, col string) []string {
	t.Helper()
	f, ok := reflect.TypeOf(v).FieldByName(field)
	if !ok {
		t.Fatalf("thiếu field %s", field)
	}
	m := regexp.MustCompile(`check:` + col + ` IN \(([^)]*)\)`).FindStringSubmatch(f.Tag.Get("gorm"))
	if m == nil {
		t.Fatalf("không thấy check:%s IN (...) ở %s", col, field)
	}
	var out []string
	for _, p := range strings.Split(m[1], ",") {
		out = append(out, strings.Trim(strings.TrimSpace(p), "'"))
	}
	sort.Strings(out)
	return out
}

func sameSet(t *testing.T, got, want []string) {
	t.Helper()
	w := append([]string(nil), want...)
	sort.Strings(w)
	if !reflect.DeepEqual(got, w) {
		t.Fatalf("tag check = %v, SSOT = %v", got, w)
	}
}

func TestStudentAlertSignalTagMatchesSSOT(t *testing.T) {
	sameSet(t, checkValues(t, StudentAlert{}, "Signal", "signal"), StudentAlertSignals)
}

func TestStudentAlertStatusTagMatchesSSOT(t *testing.T) {
	sameSet(t, checkValues(t, StudentAlert{}, "Status", "status"), StudentAlertStatuses)
}

func TestAlertThresholdScopeTagMatchesSSOT(t *testing.T) {
	sameSet(t, checkValues(t, StudentAlertThreshold{}, "Scope", "scope"), AlertThresholdScopes)
}

func TestInactivityNoticeKindTagMatchesSSOT(t *testing.T) {
	sameSet(t, checkValues(t, LearningInactivityNotice{}, "Kind", "kind"), InactivityNoticeKinds)
}

func TestChildInactiveNotificationTypeRegistered(t *testing.T) {
	for _, v := range NotificationTypes {
		if v == NotificationTypeChildInactive {
			return
		}
	}
	t.Fatal("child_inactive phải có trong NotificationTypes")
}

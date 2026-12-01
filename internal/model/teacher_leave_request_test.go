package model

import (
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// TestTeacherLeaveRequestStatusTagMatchesSSOT: tag check của teacher_leave_requests.status phải khớp TeacherLeaveStatuses
// cả hai chiều (cùng mẫu TestNotificationTypeTagMatchesSSOT).
func TestTeacherLeaveRequestStatusTagMatchesSSOT(t *testing.T) {
	field, ok := reflect.TypeOf(TeacherLeaveRequest{}).FieldByName("Status")
	if !ok {
		t.Fatal("TeacherLeaveRequest không còn field Status")
	}
	m := regexp.MustCompile(`check:status IN \(([^)]*)\)`).FindStringSubmatch(field.Tag.Get("gorm"))
	if m == nil {
		t.Fatalf("không tìm thấy check:status IN (...) trong tag %q", field.Tag.Get("gorm"))
	}
	var fromTag []string
	for _, part := range strings.Split(m[1], ",") {
		fromTag = append(fromTag, strings.Trim(strings.TrimSpace(part), "'"))
	}
	want := append([]string(nil), TeacherLeaveStatuses...)
	sort.Strings(fromTag)
	sort.Strings(want)
	if !reflect.DeepEqual(fromTag, want) {
		t.Fatalf("tag check = %v, TeacherLeaveStatuses = %v", fromTag, want)
	}
}

package model

import (
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// TestAbsenceRequestStatusTagMatchesSSOT: tag check của absence_requests.status phải khớp AbsenceRequestStatuses
// cả hai chiều (cùng mẫu TestNotificationTypeTagMatchesSSOT).
func TestAbsenceRequestStatusTagMatchesSSOT(t *testing.T) {
	field, ok := reflect.TypeOf(AbsenceRequest{}).FieldByName("Status")
	if !ok {
		t.Fatal("AbsenceRequest không còn field Status")
	}
	m := regexp.MustCompile(`check:status IN \(([^)]*)\)`).FindStringSubmatch(field.Tag.Get("gorm"))
	if m == nil {
		t.Fatalf("không tìm thấy check:status IN (...) trong tag %q", field.Tag.Get("gorm"))
	}
	var fromTag []string
	for _, part := range strings.Split(m[1], ",") {
		fromTag = append(fromTag, strings.Trim(strings.TrimSpace(part), "'"))
	}
	want := append([]string(nil), AbsenceRequestStatuses...)
	sort.Strings(fromTag)
	sort.Strings(want)
	if !reflect.DeepEqual(fromTag, want) {
		t.Fatalf("tag check = %v, AbsenceRequestStatuses = %v", fromTag, want)
	}
}

// TestAbsenceRequestRequesterRoleTagMatchesSSOT: tag check của absence_requests.requester_role khớp AbsenceRequesterRoles.
func TestAbsenceRequestRequesterRoleTagMatchesSSOT(t *testing.T) {
	field, ok := reflect.TypeOf(AbsenceRequest{}).FieldByName("RequesterRole")
	if !ok {
		t.Fatal("AbsenceRequest không còn field RequesterRole")
	}
	m := regexp.MustCompile(`check:requester_role IN \(([^)]*)\)`).FindStringSubmatch(field.Tag.Get("gorm"))
	if m == nil {
		t.Fatalf("không tìm thấy check:requester_role IN (...) trong tag %q", field.Tag.Get("gorm"))
	}
	var fromTag []string
	for _, part := range strings.Split(m[1], ",") {
		fromTag = append(fromTag, strings.Trim(strings.TrimSpace(part), "'"))
	}
	want := append([]string(nil), AbsenceRequesterRoles...)
	sort.Strings(fromTag)
	sort.Strings(want)
	if !reflect.DeepEqual(fromTag, want) {
		t.Fatalf("tag check = %v, AbsenceRequesterRoles = %v", fromTag, want)
	}
}

// RequesterID: requester_user_id, thiếu (dòng backend bản cũ ghi) thì lùi về parent_user_id.
func TestAbsenceRequestRequesterIDFallsBackToParent(t *testing.T) {
	p, s := uuid.New(), uuid.New()
	if got := (&AbsenceRequest{ParentUserID: &p}).RequesterID(); got != p {
		t.Fatalf("đơn cũ: %s, muốn phụ huynh %s", got, p)
	}
	if got := (&AbsenceRequest{RequesterUserID: &s}).RequesterID(); got != s {
		t.Fatalf("học sinh tự gửi: %s, muốn %s", got, s)
	}
	if got := (&AbsenceRequest{}).RequesterID(); got != uuid.Nil {
		t.Fatalf("không có người gửi: %s", got)
	}
}

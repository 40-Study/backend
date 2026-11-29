package service

import (
	"encoding/json"
	"testing"

	"study.com/v1/internal/dto"
)

// wantAbsenceData (lane BE-TRACK): thông báo đơn xin phép vắng phải kèm data {child_id, child_name, session_id, request_id}.
func wantAbsenceData(t *testing.T, sent dto.CreateNotificationDTO, req *dto.AbsenceRequestDTO) {
	t.Helper()
	var data map[string]string
	if err := json.Unmarshal(sent.Data, &data); err != nil {
		t.Fatalf("data của %s không phải JSON: %v (%s)", sent.NotificationType, err, sent.Data)
	}
	if data["child_id"] != req.StudentID.String() || data["child_name"] != req.StudentName || data["child_name"] == "" ||
		data["session_id"] != req.SessionID.String() || data["request_id"] != req.ID.String() {
		t.Fatalf("data của %s: %v, muốn khớp đơn %+v", sent.NotificationType, data, req)
	}
	if sent.ReferenceType == nil || *sent.ReferenceType != "absence_request" || sent.ReferenceID == nil || *sent.ReferenceID != req.ID {
		t.Fatalf("reference phải giữ như cũ (absence_request, id đơn): %v %v", sent.ReferenceType, sent.ReferenceID)
	}
}

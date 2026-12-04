package dto

import (
	"encoding/json"
	"testing"
)

// confirm_warnings phân biệt THIẾU (client phụ huynh bản cũ -> nil) với false rõ ràng.
func TestCreateAbsenceRequestDTO_ConfirmWarningsDistinguishesMissing(t *testing.T) {
	var missing, explicitFalse, explicitTrue CreateAbsenceRequestDTO
	_ = json.Unmarshal([]byte(`{"session_id":"x","reason":"y"}`), &missing)
	_ = json.Unmarshal([]byte(`{"session_id":"x","reason":"y","confirm_warnings":false}`), &explicitFalse)
	_ = json.Unmarshal([]byte(`{"session_id":"x","reason":"y","confirm_warnings":true}`), &explicitTrue)
	if missing.ConfirmWarnings != nil {
		t.Fatalf("thiếu trường phải là nil, nhận %v", *missing.ConfirmWarnings)
	}
	if explicitFalse.ConfirmWarnings == nil || *explicitFalse.ConfirmWarnings {
		t.Fatal("false rõ ràng phải giữ là &false")
	}
	if explicitTrue.ConfirmWarnings == nil || !*explicitTrue.ConfirmWarnings {
		t.Fatal("true phải giữ là &true")
	}
}

package utils

import "testing"

// B-21: tên trường lỗi của danh sách UUID viết tắt phải là permission_ids, không phải permission_i_ds.
func TestToSnakeCase_AcronymPlural(t *testing.T) {
	cases := map[string]string{
		"PermissionIDs":    "permission_ids",
		"PermissionIDs[1]": "permission_ids[1]",
		"InstructorID":     "instructor_id",
		"HTTPServer":       "http_server",
		"UserName":         "user_name",
		"Email":            "email",
	}
	for in, want := range cases {
		if got := toSnakeCase(in); got != want {
			t.Errorf("toSnakeCase(%q) = %q, muốn %q", in, got, want)
		}
	}
}

type minMaxProbe struct {
	Name  string   `validate:"min=3"`
	Items []string `validate:"min=1"`
	Count int      `validate:"min=2"`
	Cap   float64  `validate:"max=10"`
}

func TestGetErrorMessage_UnitFollowsKind(t *testing.T) {
	errs := ValidateStruct(minMaxProbe{Name: "a", Items: nil, Count: 1, Cap: 11})
	got := map[string]string{}
	for _, e := range errs {
		got[e.Field] = e.Message
	}
	want := map[string]string{
		"name":  "Tên tối thiểu 3 ký tự.",
		"items": "Trường \"items\" tối thiểu 1 mục.",
		"count": "Trường \"count\" phải lớn hơn hoặc bằng 2.",
		"cap":   "Trường \"cap\" phải nhỏ hơn hoặc bằng 10.",
	}
	for field, msg := range want {
		if got[field] != msg {
			t.Errorf("%s: %q, muốn %q", field, got[field], msg)
		}
	}
}

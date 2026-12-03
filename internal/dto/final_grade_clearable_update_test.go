package dto

import (
	"encoding/json"
	"testing"
)

// PUT /classes/:id/final-grades/:id: letter_grade/gpa gửi null (hoặc "") là BỎ sửa tay, vắng mặt là giữ nguyên. Bỏ
// UnmarshalJSON của UpdateFinalGradeDTO thì null bị nuốt như vắng mặt và ca "bỏ sửa tay" ĐỎ.
func TestUpdateFinalGradeDTO_NullBoSuaTayVangMatGiuNguyen(t *testing.T) {
	parse := func(body string) UpdateFinalGradeDTO {
		t.Helper()
		var r UpdateFinalGradeDTO
		if err := json.Unmarshal([]byte(body), &r); err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		return r
	}

	r := parse(`{"notes":"ghi chú"}`)
	if r.LetterGrade != nil || r.GPA != nil || r.LetterGradeCleared || r.GPACleared {
		t.Fatalf("vắng mặt mà có giá trị/cờ bỏ sửa tay: %+v", r)
	}
	if r.Notes == nil || *r.Notes != "ghi chú" {
		t.Fatalf("notes bị mất: %+v", r)
	}

	for _, body := range []string{`{"letter_grade":null,"gpa":null}`, `{"letter_grade":"","gpa":""}`} {
		r = parse(body)
		if !r.LetterGradeCleared || !r.GPACleared || r.LetterGrade != nil || r.GPA != nil {
			t.Fatalf("%s: %+v, muốn bật cả hai cờ bỏ sửa tay và không có giá trị", body, r)
		}
	}

	r = parse(`{"letter_grade":"A","gpa":3.5}`)
	if r.LetterGrade == nil || *r.LetterGrade != "A" || r.GPA == nil || *r.GPA != 3.5 || r.LetterGradeCleared || r.GPACleared {
		t.Fatalf("có giá trị: %+v, muốn A / 3.5, không cờ bỏ", r)
	}

	var bad UpdateFinalGradeDTO
	if err := json.Unmarshal([]byte(`{"gpa":"ba"}`), &bad); err == nil {
		t.Fatal("gpa sai kiểu phải bị từ chối, không lặng lẽ bỏ qua")
	}
}

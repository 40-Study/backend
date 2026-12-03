package service

// Sửa tay điểm tổng kết (không cần DB): validate điểm chữ/GPA và quy tắc đặt/bỏ cờ *_overridden.

import (
	"errors"
	"testing"

	"github.com/shopspring/decimal"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func TestFinalGradeOverride_KiemTraDiemChuVaGPA(t *testing.T) {
	str := func(s string) *string { return &s }
	f64 := func(v float64) *float64 { return &v }
	cases := []struct {
		name string
		req  dto.UpdateFinalGradeDTO
		ok   bool
	}{
		{"điểm chữ hợp lệ", dto.UpdateFinalGradeDTO{LetterGrade: str(" B+ ")}, true},
		{"điểm chữ quá 5 ký tự", dto.UpdateFinalGradeDTO{LetterGrade: str("ABCDEF")}, false},
		{"GPA biên 0 và 4", dto.UpdateFinalGradeDTO{GPA: f64(4)}, true},
		{"GPA âm", dto.UpdateFinalGradeDTO{GPA: f64(-0.1)}, false},
		{"GPA quá 4", dto.UpdateFinalGradeDTO{GPA: f64(4.01)}, false},
		{"chỉ bỏ sửa tay", dto.UpdateFinalGradeDTO{LetterGradeCleared: true, GPACleared: true}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := c.req
			err := validateFinalGradeOverride(&req)
			if c.ok && err != nil {
				t.Fatalf("muốn hợp lệ, lỗi %v", err)
			}
			if !c.ok && !errors.Is(err, ErrFinalGradeOverrideInvalid) {
				t.Fatalf("err=%v, muốn ErrFinalGradeOverrideInvalid", err)
			}
			if c.ok && req.LetterGrade != nil && *req.LetterGrade != "B+" {
				t.Fatalf("điểm chữ phải được bỏ khoảng trắng: %q", *req.LetterGrade)
			}
		})
	}
	t.Run("điểm chữ chỉ khoảng trắng là bỏ sửa tay", func(t *testing.T) {
		req := dto.UpdateFinalGradeDTO{LetterGrade: str("   ")}
		if err := validateFinalGradeOverride(&req); err != nil || req.LetterGrade != nil || !req.LetterGradeCleared {
			t.Fatalf("err=%v req=%+v, muốn như gửi \"\": không lỗi, LetterGradeCleared", err, req)
		}
	})
}

func TestFinalGradeOverride_DatCoKhiSuaVaTinhLaiKhiBoSuaTay(t *testing.T) {
	s := &GradeService{}
	letter, gpa := "A", decimal.RequireFromString("3.5")

	fg := &model.FinalGrade{WeightedAverage: decimal.RequireFromString("7"), Status: "passed"}
	s.applyFinalGradeOverride(fg, dto.UpdateFinalGradeDTO{LetterGrade: &letter, GPA: gradeF64(3.5)})
	if !fg.LetterGradeOverridden || !fg.GPAOverridden || *fg.LetterGrade != "A" || !fg.GPA.Equal(gpa) {
		t.Fatalf("sửa tay: %+v, muốn A/3.5 và bật hai cờ", fg)
	}

	// Không gửi gpa: giữ nguyên giá trị và cờ sửa tay của gpa.
	s.applyFinalGradeOverride(fg, dto.UpdateFinalGradeDTO{LetterGradeCleared: true})
	if fg.LetterGradeOverridden || fg.LetterGrade == nil || *fg.LetterGrade != "B" {
		t.Fatalf("bỏ sửa tay điểm chữ: %v overridden=%v, muốn B (tính từ 7) và tắt cờ", fg.LetterGrade, fg.LetterGradeOverridden)
	}
	if !fg.GPAOverridden || !fg.GPA.Equal(gpa) {
		t.Fatalf("gpa không gửi mà bị đổi: %v overridden=%v", fg.GPA, fg.GPAOverridden)
	}

	s.applyFinalGradeOverride(fg, dto.UpdateFinalGradeDTO{GPACleared: true})
	if fg.GPAOverridden || fg.GPA == nil || fg.GPA.String() != "2.8" {
		t.Fatalf("bỏ sửa tay GPA: %v, muốn 2.8 (tính từ 7)", fg.GPA)
	}

	// Học viên chưa có điểm tính được: bỏ sửa tay thì để trống như khi tính.
	inc := &model.FinalGrade{Status: "incomplete", LetterGrade: &letter, LetterGradeOverridden: true}
	s.applyFinalGradeOverride(inc, dto.UpdateFinalGradeDTO{LetterGradeCleared: true})
	if inc.LetterGrade != nil || inc.LetterGradeOverridden {
		t.Fatalf("incomplete bỏ sửa tay: %v, muốn trống", inc.LetterGrade)
	}
}

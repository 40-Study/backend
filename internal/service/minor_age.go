package service

import "time"

// AdultAge — tuổi từ đó học viên tự quản lý liên kết với phụ huynh (chốt 2026-12-04). Dưới tuổi này,
// khi ĐÃ liên kết, học viên không tắt được quyền xem của phụ huynh và không tự huỷ liên kết; chỉ phụ huynh
// huỷ được. Học viên không liên kết phụ huynh thì không bị ảnh hưởng gì.
const AdultAge = 18

// isMinor: học viên dưới AdultAge tuổi tính tới ngày now. Chưa có ngày sinh thì coi như dưới tuổi, để
// không thể lách luật bằng cách xoá ngày sinh. So theo (tháng, ngày) chứ không theo YearDay: YearDay lệch
// một ngày sau tháng 2 của năm nhuận. Người sinh 29/02 đủ tuổi vào 01/03 của năm không nhuận.
func isMinor(dob *time.Time, now time.Time) bool {
	if dob == nil {
		return true
	}
	return ageYears(*dob, now) < AdultAge
}

// ageYears — số tuổi tròn. Ngày sinh là ngày lịch (cột DATE), nên lấy nguyên năm/tháng/ngày của nó,
// KHÔNG đổi múi giờ: nửa đêm giờ Việt Nam đổi sang UTC sẽ lùi về hôm trước.
func ageYears(dob, now time.Time) int {
	age := now.Year() - dob.Year()
	if now.Month() < dob.Month() || (now.Month() == dob.Month() && now.Day() < dob.Day()) {
		age--
	}
	return age
}

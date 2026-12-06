package repository

// Quy ước thành viên lớp (student_classes) cho chỗ ngồi, danh sách lớp và thu hồi khi mất ghi danh khoá.

import (
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// StudentClassSeatCondition: dòng student_classes ĐANG GIỮ CHỖ trong lớp. Học viên đã rời lớp (status 'dropped') nhả chỗ để lớp
// nhận người khác; 'completed' vẫn giữ chỗ (lớp đã học xong, không mở lại chỗ). Dùng chung cho phép đếm chỗ (StudentCounts,
// EnrollStudentWithLock, GetStudentCount) và danh sách học viên lớp, nên số chỗ hiển thị luôn khớp số chỗ thật.
const StudentClassSeatCondition = "(status IS NULL OR status <> 'dropped')"

// DropCourseClassMemberships đặt status='dropped' cho các dòng student_classes ĐANG HỌC của học viên ở mọi lớp thuộc khoá (kể cả
// lớp đã xoá mềm). Không xoá cứng: điểm danh, điểm số gắn với dòng/học viên vẫn giữ nguyên lịch sử. Chạy được trong transaction
// của caller (db = tx). Gọi lại không đổi gì thêm.
func DropCourseClassMemberships(db *gorm.DB, userID, courseID uuid.UUID) error {
	return db.Exec(`UPDATE student_classes SET status = 'dropped'
		WHERE student_id = ? AND `+StudentClassActiveCondition+`
		  AND class_id IN (SELECT id FROM classes WHERE course_id = ?)`, userID, courseID).Error
}

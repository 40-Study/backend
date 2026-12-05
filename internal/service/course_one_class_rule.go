package service

import (
	"errors"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/repository"
)

// Luật "một học viên một lớp mỗi khoá": học viên đang học một lớp của khoá thì không vào thêm lớp thứ hai của cùng khoá (lịch và
// bài tập hai lớp sẽ lẫn nhau, và GET /courses/:id/my-class chỉ trả được một lớp). Lớp không gắn khoá không bị ràng buộc.
// Chặn ở mọi đường đưa học viên vào lớp: giáo viên thêm tay, học viên chọn lớp lúc ghi danh/mua, phụ huynh mua cho con, và đổi khoá
// của lớp đang có học viên. Dữ liệu cũ đã trùng thì giữ nguyên, chỉ không cho thêm lần nữa.

// ErrStudentAlreadyInCourseClassCode: 409, kèm class_id/class_name của lớp hiện tại và course_id.
const ErrStudentAlreadyInCourseClassCode = "ERR_ALREADY_IN_COURSE_CLASS"

func alreadyInCourseClassErr(courseID, classID uuid.UUID, className string, extra map[string]any) *apperr.KnownError {
	fields := map[string]any{"course_id": courseID, "class_id": classID, "class_name": className}
	for k, v := range extra {
		fields[k] = v
	}
	return apperr.ConflictCode(ErrStudentAlreadyInCourseClassCode,
		"Học viên đã học lớp "+className+" của khoá này, mỗi khoá chỉ học một lớp. Hãy chuyển học viên ra khỏi lớp đó trước.").WithFields(fields)
}

// mapCourseClassConflict đổi lỗi của repository (*ErrStudentInOtherCourseClass) thành lỗi 409 có mã; lỗi khác giữ nguyên.
func mapCourseClassConflict(err error) error {
	var conflict *repository.ErrStudentInOtherCourseClass
	if errors.As(err, &conflict) {
		return alreadyInCourseClassErr(conflict.CourseID, conflict.ClassID, conflict.ClassName, nil)
	}
	return err
}

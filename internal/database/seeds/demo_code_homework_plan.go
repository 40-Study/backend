package seeds

import (
	"hash/fnv"

	"github.com/google/uuid"
)

// demoCodeHomeworkPerClass: số bài code về nhà mỗi lớp demo nhận.
const demoCodeHomeworkPerClass = 8

// demoCodeHomeworkSlot: một bài code về nhà của một lớp: đề trong ngân hàng, hạn nộp (ngày so với hôm nay) và có phải bài
// hẹn giờ công bố không (is_published + start_time tương lai: cách app biểu diễn trạng thái "scheduled").
type demoCodeHomeworkSlot struct {
	Problem   demoCodeProblem
	DueDays   int
	Scheduled bool
}

// demoCodeHomeworkDue: các mốc hạn xoay vòng giữa các bài: còn hạn xa, sắp hết hạn, hết hạn ngày mai.
var demoCodeHomeworkDue = []int{7, 3, 10, 1, 14, 5, 21, 12}

// demoCodeHomeworkFor chọn bộ bài cho một lớp, cố định theo id lớp (seed lại ra đúng bộ cũ, không nhân đôi). Mỗi lớp lấy 8
// đề KHÁC nhau, xen dễ / trung bình / khó, và lệch nhau giữa các lớp, nên học viên học nhiều lớp không thấy cùng một bài lặp
// lại ở mọi lớp. Khoảng 1/3 số lớp có một bài đã quá hạn (cho nộp muộn) và khoảng 1/2 có một bài hẹn giờ công bố: đủ để
// thử các trạng thái mà danh sách bài của học viên không ngập bài "Quá hạn" giống nhau.
func demoCodeHomeworkFor(classID uuid.UUID) []demoCodeHomeworkSlot {
	h := fnv.New32a()
	_, _ = h.Write(classID[:])
	k := int(h.Sum32() % 1000003)
	n := len(demoCodeBank)
	// Bước 7 nguyên tố cùng nhau với 29 đề nên 8 chỉ số liên tiếp không trùng; ngân hàng xếp dễ -> khó nên bước 7 xen các mức.
	start := k % n
	slots := make([]demoCodeHomeworkSlot, 0, demoCodeHomeworkPerClass)
	for i := 0; i < demoCodeHomeworkPerClass; i++ {
		slot := demoCodeHomeworkSlot{Problem: demoCodeBank[(start+i*7)%n], DueDays: demoCodeHomeworkDue[(i+k)%len(demoCodeHomeworkDue)]}
		switch {
		case i == 0 && k%3 == 0:
			slot.DueDays = -2 // quá hạn 2 ngày, còn trong hạn nộp muộn
		case i == demoCodeHomeworkPerClass-1 && k%2 == 0:
			slot.DueDays, slot.Scheduled = 30, true
		}
		slots = append(slots, slot)
	}
	return slots
}

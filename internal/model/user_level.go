package model

// PointsPerLevel: số điểm thưởng (user_points.total_points) cho mỗi cấp. Đây là quy ước duy nhất của hệ thống (trước chỉ
// nằm trong seed demo); hồ sơ công khai và seed cùng tính cấp qua LevelFromPoints nên hai nơi không lệch nhau.
const PointsPerLevel = 500

// LevelFromPoints suy ra cấp (bắt đầu từ 1) và % tiến độ trong cấp hiện tại (0-99) từ tổng điểm. Điểm âm (điều chỉnh tay)
// tính như 0. Suy ra lúc đọc thay vì lưu: tổng điểm đổi ở đâu thì cấp cũng đúng theo, không cần mọi nơi ghi điểm nhớ cập nhật.
func LevelFromPoints(totalPoints int) (level, progress int) {
	if totalPoints < 0 {
		totalPoints = 0
	}
	return totalPoints/PointsPerLevel + 1, totalPoints % PointsPerLevel * 100 / PointsPerLevel
}

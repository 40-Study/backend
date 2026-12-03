package seeds

import "study.com/v1/internal/model"

// demo_class_data_extra.go — hai lớp demo còn lại (Flutter của teacher1, Python của teacher2).
// Tách khỏi demo_class_data.go để mỗi file dưới ~250 dòng.

func flutterClassSpec() classSpec {
	return classSpec{
		Name:          "Lớp Flutter Mobile K5 - Sáng thứ 7",
		Description:   "Lớp cuối tuần học online, làm app đặt lịch học từ đầu đến khi build được file APK.",
		CourseSlug:    "flutter-mobile-development",
		TeacherEmail:  "teacher1@demo.com",
		StudentEmails: []string{"student1@demo.com"},
		Days:          []int{6},
		StartTime:     "08:30",
		EndTime:       "11:30",
		Room:          "Online qua Google Meet",
		Location:      "online",
		MaxStudents:   20,
		StartDaysAgo:  35,
		DurationWeeks: 10,
		RoomKey:       "flutter-k5",
		Language:      "dart",
		Topics: []string{
			"Dart cơ bản: biến, hàm, null safety",
			"Widget tree, StatelessWidget và StatefulWidget",
			"Layout với Row, Column, Stack",
			"Điều hướng giữa các màn hình",
			"Quản lý state với Provider",
			"Gọi REST API bằng package http",
		},
		Lives: []liveSpec{
			{Title: "Live chữa bài: Layout màn hình đăng nhập", Description: "Chữa lỗi tràn màn hình (overflow) và cách dùng Expanded.", OffsetDays: -8, Hour: 10, Min: 0},
			{Title: "Live code cùng giảng viên: Provider", Description: "Cùng viết giỏ hàng bằng Provider, giải thích notifyListeners.", OffsetDays: 5, Hour: 9, Min: 0},
		},
		Assignments: []assignmentSpec{
			{
				Title:       "Định dạng giá tiền VNĐ",
				Description: demoFormatVndDescription,
				Type:        "homework", Difficulty: model.DifficultyEasy, LiveIndex: 0, DueOffsetDays: -5, Published: true,
				StarterCode: demoFormatVndStarter,
				Solution:    demoFormatVndSolution,
				TestCases:   [][2]string{{"1500000", "1.500.000 ₫"}, {"0", "0 ₫"}, {"999", "999 ₫"}},
				Results: []submissionSpec{
					{StudentEmail: "student1@demo.com", Verdict: model.VerdictAccepted, Passed: 3, DaysBeforeDue: 1, Score: 9.5, Feedback: "Regex gọn, xử lý đúng số 0. Rất tốt."},
				},
			},
			{
				Title:       "Màn hình danh sách khoá học",
				Description: demoCourseListScreenDescription,
				// Hạn ngày mai 23:59: luôn trong 48 giờ tới, để mục "sắp hạn" của học viên và phụ huynh có bài (QA4 N-13).
				Type: "homework", Difficulty: model.DifficultyMedium, LiveIndex: 0, DueOffsetDays: 1, Published: true,
				StarterCode: "class CourseListScreen extends StatelessWidget {\n  // TODO\n}\n",
				Solution:    "class CourseListScreen extends StatelessWidget {\n  const CourseListScreen({super.key});\n  @override\n  Widget build(BuildContext context) => const Placeholder();\n}\n",
				// Bài giao diện chấm thủ công: không có test case (mô tả hành vi không chạy được trên máy chấm stdin/stdout).
			},
			{
				Title:       "Giỏ hàng với Provider",
				Description: demoCartProviderDescription,
				Type:        "homework", Difficulty: model.DifficultyMedium, LiveIndex: 1, DueOffsetDays: 12, Published: false,
				StarterCode: "class CartModel extends ChangeNotifier {\n  // TODO\n}\n",
				Solution:    "class CartModel extends ChangeNotifier {}\n",
				// Bài giao diện chấm thủ công: không có test case.
			},
		},
	}
}

func pythonClassSpec() classSpec {
	return classSpec{
		Name:          "Lớp Python Data K3 - Tối 3-5",
		Description:   "Lớp thực hành phân tích dữ liệu với Pandas trên bộ dữ liệu điểm thi và doanh thu bán hàng thật.",
		CourseSlug:    "python-cho-khoa-hoc-du-lieu",
		TeacherEmail:  "teacher2@demo.com",
		StudentEmails: []string{"student1@demo.com", "student2@demo.com"},
		Days:          []int{2, 4},
		StartTime:     "19:30",
		EndTime:       "21:30",
		Room:          "Phòng 205 - 40Study Thủ Đức",
		Location:      "offline",
		MaxStudents:   30,
		StartDaysAgo:  21,
		DurationWeeks: 10,
		RoomKey:       "python-k3",
		Language:      "python",
		Topics: []string{
			"Ôn Python: list, dict, comprehension",
			"NumPy: mảng và phép toán vector",
			"Pandas: đọc CSV, lọc và sắp xếp",
			"Xử lý dữ liệu thiếu và trùng lặp",
			"groupby và bảng tổng hợp",
			"Trực quan hoá với Matplotlib",
		},
		Lives: []liveSpec{
			{Title: "Live chữa bài: Làm sạch dữ liệu điểm thi", Description: "Chữa bài tập xử lý NaN, so sánh dropna và fillna.", OffsetDays: -6, Hour: 20, Min: 0},
			{Title: "Live hỏi đáp: groupby nâng cao", Description: "Giải đáp các câu hỏi về agg, pivot_table trước buổi kiểm tra.", OffsetDays: 8, Hour: 20, Min: 0},
		},
		Assignments: []assignmentSpec{
			{
				Title:       "Điểm trung bình theo lớp",
				Description: demoClassAvgDescription,
				Type:        "homework", Difficulty: model.DifficultyEasy, LiveIndex: 0, DueOffsetDays: -3, Published: true,
				StarterCode: demoClassAvgStarter,
				Solution:    demoClassAvgSolution,
				// Giữ 3 test để số test đã chấm của bài nộp demo (3/3 và 1/3) vẫn khớp.
				TestCases: [][2]string{
					{"10A1: 8, 9", "10A1 8.50"},
					{"10A2: 7, NaN\n10A1: 8, 9", "10A1 8.50\n10A2 7.00"},
					{"10A3: NaN, NaN\n10A2: 6.5, 7, 9\n10A1: 10", "10A1 10.00\n10A2 7.50"},
				},
				Results: []submissionSpec{
					{StudentEmail: "student1@demo.com", Verdict: model.VerdictAccepted, Passed: 3, DaysBeforeDue: 1, Score: 10, Feedback: "Chính xác, nhớ dropna trước groupby. Có thể dùng .agg để tính nhiều chỉ số cùng lúc."},
					{StudentEmail: "student2@demo.com", Verdict: model.VerdictWrongAnswer, Passed: 1, DaysBeforeDue: -1, Score: 5, Feedback: "Nộp muộn 1 ngày và chưa xử lý NaN nên trung bình bị sai. Xem lại bài 4 nhé."},
				},
			},
			{
				Title:       "Top 5 sản phẩm bán chạy",
				Description: demoTop5Description,
				Type:        "homework", Difficulty: model.DifficultyMedium, LiveIndex: 0, DueOffsetDays: 4, Published: true,
				StarterCode: demoTop5Starter,
				Solution:    demoTop5Solution,
				TestCases: [][2]string{
					{"thang,san_pham,doanh_thu\n7,Bút bi,120000\n7,Vở kẻ ngang,300000\n8,Balo,900000\n8,Bút bi,200000\n9,Máy tính Casio,650000\n9,Thước kẻ,50000\n9,Hộp bút,180000\n6,Balo,5000000",
						"Balo,900000\nMáy tính Casio,650000\nBút bi,320000\nVở kẻ ngang,300000\nHộp bút,180000"},
					{"thang,san_pham,doanh_thu\n7,Sổ tay,150000\n8,Bút chì,150000\n9,Sổ tay,50000\n9,Bút bi,150000\n10,Bút chì,999000",
						"Sổ tay,200000\nBút bi,150000\nBút chì,150000"},
					{"thang,san_pham,doanh_thu\n1,Balo,100000\n12,Bút bi,20000", "EMPTY"},
					{"thang,san_pham,doanh_thu\n7,Tai nghe,400000\n8,Chuột không dây,260000\n8,Bàn phím,400000\n9,Tai nghe,100000\n9,Lót chuột,90000\n7,Cáp sạc,250000\n8,Sạc dự phòng,250000\n9,Giá đỡ laptop,300000\n3,Bàn phím,1000000",
						"Tai nghe,500000\nBàn phím,400000\nGiá đỡ laptop,300000\nChuột không dây,260000\nCáp sạc,250000"},
				},
				Results: []submissionSpec{
					{StudentEmail: "student2@demo.com", Verdict: model.VerdictPending, Passed: 0, DaysBeforeDue: 3},
				},
			},
			{
				Title:       "Dự án nhỏ: Báo cáo doanh thu theo tháng",
				Description: demoMonthlyReportDescription,
				Type:        "project", Difficulty: model.DifficultyHard, LiveIndex: 1, DueOffsetDays: 15, Published: false,
				StarterCode: demoMonthlyReportStarter,
				Solution:    demoMonthlyReportSolution,
				TestCases: [][2]string{
					{"thang,khu_vuc,doanh_thu\n1,Mien Bac,100\n1,Mien Bac,100\n2,Mien Nam,250\n3,Mien Trung,\n12,Mien Nam,400",
						"1,100\n2,250\n3,0\n4,0\n5,0\n6,0\n7,0\n8,0\n9,0\n10,0\n11,0\n12,400\nMien Bac,100\nMien Nam,650\ncao_nhat,12"},
					{"thang,khu_vuc,doanh_thu\n3,Mien Trung,500\n7,Mien Bac,300\n7,Mien Nam,200",
						"1,0\n2,0\n3,500\n4,0\n5,0\n6,0\n7,500\n8,0\n9,0\n10,0\n11,0\n12,0\nMien Bac,300\nMien Nam,200\nMien Trung,500\ncao_nhat,3"},
					{"thang,khu_vuc,doanh_thu\n5, Mien Bac ,1000\n5,Mien Bac,1000\n5,Mien Bac,\n6,Mien Nam,700\n6,Mien Nam,300\n6,Mien Nam,700\n\n11,Mien Trung,999",
						"1,0\n2,0\n3,0\n4,0\n5,1000\n6,1000\n7,0\n8,0\n9,0\n10,0\n11,999\n12,0\nMien Bac,1000\nMien Nam,1000\nMien Trung,999\ncao_nhat,5"},
				},
			},
		},
		ExtraGrades: []extraGradeSpec{
			{StudentEmail: "student1@demo.com", Type: model.GradeAttendance, Title: "Chuyên cần 3 tuần đầu", Score: 9, Weight: 0.1, DaysAgo: 2, Feedback: "Đi học đầy đủ, tích cực phát biểu."},
			{StudentEmail: "student2@demo.com", Type: model.GradeAttendance, Title: "Chuyên cần 3 tuần đầu", Score: 7, Weight: 0.1, DaysAgo: 2, Feedback: "Vắng 1 buổi không phép, đi muộn 2 buổi."},
		},
	}
}

package seeds

import (
	"fmt"
	"math/rand"
	"time"

	"study.com/v1/internal/model"
)

// demo_scale_people.go — dựng học viên, giáo viên, phụ huynh (chỉ tạo dữ liệu trong bộ nhớ).

const (
	scaleStudentCount = 300
	scaleTeacherCount = 25
	scaleParentCount  = 60
)

var scaleCategorySlugs = []string{"lap-trinh-web", "lap-trinh-mobile", "khoa-hoc-du-lieu", "devops-cloud", "thiet-ke-ui-ux", "lap-trinh-game"}

// Mức quan tâm của học viên theo danh mục; số giáo viên theo danh mục (tổng 25).
var scaleStudentInterest = []float64{34, 14, 24, 12, 10, 6}
var scaleTeacherPerCategory = []int{8, 4, 5, 3, 3, 2}

var scaleStudentBios = map[int][]string{
	0: {"Sinh viên năm %d %s, đang học lập trình web và muốn đi làm frontend.", "Đang tự học React và Node.js để xin thực tập hè này."},
	1: {"Sinh viên năm %d %s, thích làm ứng dụng di động.", "Đang làm đồ án app Flutter, cần học thêm về quản lý state."},
	2: {"Sinh viên năm %d %s, quan tâm phân tích dữ liệu và Machine Learning.", "Chuyển ngành từ kế toán sang Data, học Python buổi tối."},
	3: {"Sinh viên năm %d %s, đang tập triển khai ứng dụng bằng Docker.", "Làm helpdesk, muốn chuyển sang DevOps."},
	4: {"Sinh viên năm %d %s, theo đuổi thiết kế giao diện.", "Làm graphic design, học thêm UI/UX để chuyển nghề."},
	5: {"Sinh viên năm %d %s, mê làm game 2D bằng Unity.", "Đang làm game mini cùng nhóm bạn trong CLB."},
}

var scaleTeacherProfiles = [][]struct{ Spec, Edu, Dept, Cert string }{
	{{"Lập trình Web (React, Next.js)", "Thạc sĩ Khoa học Máy tính - ĐH Bách Khoa Hà Nội", "Khoa Công nghệ Thông tin", "AWS Certified Developer, Meta Front-End Developer"},
		{"Node.js và kiến trúc backend", "Kỹ sư CNTT - ĐH Công nghệ, ĐHQGHN", "Trung tâm Đào tạo Phần mềm", "MongoDB Certified Developer"}},
	{{"Phát triển ứng dụng di động (Flutter)", "Thạc sĩ Kỹ thuật Phần mềm - ĐH FPT", "Khoa Công nghệ Thông tin", "Google Associate Android Developer"},
		{"iOS (Swift, SwiftUI)", "Kỹ sư CNTT - ĐH Bách Khoa TP.HCM", "Bộ môn Công nghệ Phần mềm", "Apple Developer Academy"}},
	{{"Khoa học dữ liệu và Machine Learning", "Tiến sĩ Khoa học Máy tính - ĐH Khoa học Tự nhiên", "Khoa Toán - Tin", "TensorFlow Developer Certificate"},
		{"Phân tích dữ liệu (SQL, Power BI)", "Thạc sĩ Thống kê ứng dụng - ĐH Kinh tế Quốc dân", "Khoa Thống kê", "Microsoft Certified: Data Analyst Associate"}},
	{{"DevOps, CI/CD và điện toán đám mây", "Kỹ sư Mạng máy tính - Học viện Công nghệ Bưu chính Viễn thông", "Trung tâm Điện toán đám mây", "CKA, AWS Solutions Architect Associate"}},
	{{"Thiết kế UI/UX với Figma", "Cử nhân Thiết kế đồ hoạ - ĐH Mỹ thuật Công nghiệp", "Khoa Thiết kế Tương tác", "Google UX Design Professional Certificate"}},
	{{"Lập trình game với Unity", "Kỹ sư CNTT - ĐH Công nghệ Thông tin TP.HCM", "Bộ môn Công nghệ Game", "Unity Certified Programmer"}},
}

// buildScalePeople sinh toàn bộ tài khoản. Mỗi loại dùng bộ sinh riêng nên đổi số lượng loại này không làm đổi loại kia.
func (w *scaleWorld) buildScalePeople() {
	w.buildScaleTeachers()
	w.buildScaleStudents()
	w.buildScaleParents()
}

func (w *scaleWorld) newScaleUser(r *rand.Rand, prefix string, idx int, role string, createdAt time.Time, person *scalePerson) *scaleUser {
	p := scaleNewPerson(r)
	if person != nil {
		p = *person
	}
	local := scaleEmailLocal(prefix, p, idx)
	// Lần đăng nhập cuối: 90% quay lại gần đây (phân phối mũ, trung bình ~6 ngày trước), còn lại dừng sau lần đầu.
	login := createdAt.Add(time.Duration(r.Intn(40)+2) * time.Minute)
	if scaleChance(r, 0.9) {
		back := time.Duration(r.ExpFloat64()*float64(6*24*time.Hour)) + time.Duration(r.Intn(3600))*time.Second
		if cand := w.live.Add(-back); cand.After(createdAt) {
			login = cand
		} else {
			login = scaleUniformTime(r, createdAt, w.now)
		}
	}
	u := model.User{
		Email: local + "@demo.com", PasswordHash: w.base.passwordHash, UserName: local,
		FullName: ptr(p.Full), Phone: ptr(scalePhone(r)), IsVerified: true, IsActive: true,
		LastLoginAt: &login, Timezone: ptr("Asia/Ho_Chi_Minh"),
	}
	u.ID = scaleID("user", u.Email)
	u.CreatedAt, u.UpdatedAt = createdAt, login
	if role != "STUDENT" || scaleChance(r, 0.5) {
		u.AvatarURL = ptr(fmt.Sprintf("https://i.pravatar.cc/200?u=%s", u.Email))
	}
	return &scaleUser{User: u, Person: p, Role: role, Org: -1, Diligence: 0.15 + 0.85*r.Float64()*r.Float64()}
}

func (w *scaleWorld) buildScaleTeachers() {
	r := scaleRand("teachers")
	for cat, n := range scaleTeacherPerCategory {
		for k := 0; k < n; k++ {
			idx := len(w.teachers) + 1
			created := scaleUniformTime(r, w.now.AddDate(0, 0, -250), w.now.AddDate(0, 0, -170))
			t := w.newScaleUser(r, "gv.", idx, "TEACHER", created, nil)
			t.Interest = cat
			t.Prof, t.Years = k%len(scaleTeacherProfiles[cat]), scaleBetween(r, 3, 15)
			prof := scaleTeacherProfiles[cat][t.Prof]
			t.User.Bio = ptr(fmt.Sprintf("Giảng viên %s với %d năm kinh nghiệm thực tế. %s.", prof.Spec, t.Years, prof.Cert))
			w.teachers = append(w.teachers, t)
		}
	}
}

func (w *scaleWorld) buildScaleStudents() {
	r := scaleRand("students")
	for i := 1; i <= scaleStudentCount; i++ {
		created := scaleGrowthTime(r, w.start.AddDate(0, 0, -10), w.now.Add(-6*time.Hour))
		s := w.newScaleUser(r, "", i, "STUDENT", created, nil)
		s.Interest = scaleWeighted(r, scaleStudentInterest)
		child := scaleChance(r, 0.22) // học sinh nhỏ tuổi, sẽ được liên kết phụ huynh
		age := scaleBetween(r, 19, 30)
		if child {
			age = scaleBetween(r, 13, 18)
		}
		dob := time.Date(w.now.Year()-age, time.Month(r.Intn(12)+1), r.Intn(28)+1, 0, 0, 0, 0, seedZone)
		s.User.DateOfBirth = &dob
		if !child && scaleChance(r, 0.6) {
			bios := scaleStudentBios[s.Interest]
			s.User.Bio = ptr(fmt.Sprintf(bios[0], scaleBetween(r, 1, 4), scalePick(r, scaleSchools)))
			if scaleChance(r, 0.4) {
				s.User.Bio = ptr(bios[1])
			}
		}
		if scaleChance(r, 0.04) { // vừa đăng ký, chưa xác thực email, chưa đăng nhập
			s.User.IsVerified = false
			s.User.LastLoginAt = nil
			s.User.UpdatedAt = created
		}
		s.Interest = s.Interest % len(scaleCategorySlugs)
		w.students = append(w.students, s)
		if child {
			w.kids = append(w.kids, s)
		}
	}
}

func (w *scaleWorld) buildScaleParents() {
	r := scaleRand("parents")
	middles := append(append([]string{}, scaleMaleMiddle...), scaleFemaleMiddle...)
	for i := 1; i <= scaleParentCount; i++ {
		first := w.kids[(i-1)%len(w.kids)]
		created := scaleUniformTime(r, first.User.CreatedAt, w.now.Add(-time.Hour))
		// Phụ huynh thường cùng họ với con.
		female := scaleChance(r, 0.55)
		given := scalePick(r, scaleMaleGiven)
		if female {
			given = scalePick(r, scaleFemaleGiven)
		}
		person := scalePerson{Family: first.Person.Family, Given: given, Female: female,
			Full: first.Person.Family + " " + scalePick(r, middles) + " " + given}
		p := w.newScaleUser(r, "ph.", i, "PARENT", created, &person)
		p.User.Bio = ptr("Phụ huynh, theo dõi việc học của con trên nền tảng.")
		w.parents = append(w.parents, p)
	}
}

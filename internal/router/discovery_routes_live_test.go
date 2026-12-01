package router

// Test HTTP qua route thật (Postgres): tìm bài học/quiz chỉ trong khoá published, không lộ câu hỏi/đáp án, phân trang;
// danh sách đánh giá theo giảng viên gộp các khoá published, mới nhất trước, kèm điểm trung bình và tổng số.

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"study.com/v1/internal/config"
	"study.com/v1/internal/constants"
	"study.com/v1/internal/database"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
	"study.com/v1/internal/testutil/pgtest"
	"study.com/v1/internal/utils"
)

type discoveryEnv struct {
	t   *testing.T
	db  *gorm.DB
	app *fiber.App
	cfg *config.Config
	rdb *redis.Client
}

func newDiscoveryEnv(t *testing.T) *discoveryEnv {
	t.Helper()
	db := pgtest.IsolatedSchema(t, database.Migrate)
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	cfg := &config.Config{JWTSecret: "discovery-live-secret", JWTAccessExpiration: 15 * time.Minute, JWTRefreshExpiration: 7 * 24 * time.Hour}
	reviewSvc := service.NewReviewService(repository.NewReviewRepository(db), repository.NewCourseRepository(db), repository.NewEnrollmentRepository(db), nil)
	reviewSvc.SetAuthorDisplayReader(repository.NewUserPreferenceRepository(db))
	app := fiber.New()
	SetupDiscoveryRoutes(app.Group("/api"), cfg, rdb,
		handler.NewContentSearchHandler(service.NewContentSearchService(repository.NewContentSearchRepository(db))),
		handler.NewTeacherReviewHandler(service.NewTeacherReviewService(
			repository.NewPublicTeacherProfileRepository(db), repository.NewTeacherReviewRepository(db), reviewSvc), nil))
	return &discoveryEnv{t: t, db: db, app: app, cfg: cfg, rdb: rdb}
}

func (e *discoveryEnv) must(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *discoveryEnv) get(path string) (int, string) {
	e.t.Helper()
	return e.getAs(nil, path)
}

// getAs gọi GET với token của `who` (nil = khách).
func (e *discoveryEnv) getAs(who *model.User, path string) (int, string) {
	e.t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	if who != nil {
		e.must(e.rdb.Set(context.Background(), constants.KeyUserVersion(who.ID.String()), 1, 0).Err())
		tok, _, err := utils.GenerateTokens(e.cfg, who.ID, uuid.New(), "STUDENT", nil, 1)
		e.must(err)
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	res, err := e.app.Test(req, -1)
	e.must(err)
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(raw)
}

func (e *discoveryEnv) user(name string, fullName *string) model.User {
	e.t.Helper()
	u := model.User{Email: name + "-" + uuid.NewString()[:6] + "@40study.test", PasswordHash: "x", UserName: name + uuid.NewString()[:6], FullName: fullName, IsActive: true}
	e.must(e.db.Create(&u).Error)
	return u
}

func (e *discoveryEnv) teacher(name string) model.User {
	e.t.Helper()
	u := e.user(name, nil)
	role := model.SystemRole{Name: "TEACHER", Status: "active"}
	e.must(e.db.Where("name = ?", "TEACHER").FirstOrCreate(&role).Error)
	e.must(e.db.Create(&model.UserSystemRole{UserID: u.ID, SystemRoleID: role.ID, Status: model.UserSystemRoleStatusActive}).Error)
	return u
}

func (e *discoveryEnv) course(instructor model.User, title, status string) model.Course {
	e.t.Helper()
	c := model.Course{InstructorID: instructor.ID, Title: title, Slug: "qa-disc-" + uuid.NewString()[:8], Price: decimal.Zero, Status: status}
	e.must(e.db.Create(&c).Error)
	return c
}

func (e *discoveryEnv) lesson(c model.Course, title string, desc *string, order int) model.Lesson {
	e.t.Helper()
	sec := model.Section{CourseID: c.ID, Title: "Chuong " + title, DisplayOrder: order}
	e.must(e.db.Create(&sec).Error)
	l := model.Lesson{SectionID: sec.ID, Title: title, Description: desc, DisplayOrder: order}
	e.must(e.db.Create(&l).Error)
	return l
}

func (e *discoveryEnv) quiz(q model.Quiz, questionText, answerText string) model.Quiz {
	e.t.Helper()
	e.must(e.db.Create(&q).Error)
	question := model.Question{QuizID: q.ID, QuestionText: questionText, QuestionType: "single_choice", DisplayOrder: 1}
	e.must(e.db.Create(&question).Error)
	e.must(e.db.Create(&model.QuestionAnswer{QuestionID: question.ID, AnswerText: answerText, IsCorrect: true, DisplayOrder: 1}).Error)
	return q
}

type searchPage struct {
	Data struct {
		Data []struct {
			LessonID     string  `json:"lesson_id"`
			QuizID       string  `json:"quiz_id"`
			Title        string  `json:"title"`
			Snippet      *string `json:"snippet"`
			SectionTitle string  `json:"section_title"`
			Course       struct {
				ID   string `json:"id"`
				Slug string `json:"slug"`
			} `json:"course"`
		} `json:"data"`
		Total    int64 `json:"total"`
		Page     int   `json:"page"`
		PageSize int   `json:"page_size"`
	} `json:"data"`
}

func decode[T any](t *testing.T, raw string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatalf("JSON hỏng: %v — %s", err, raw)
	}
	return v
}

func TestDiscoveryRoutes_TimBaiHoc_ChiKhoaPublished(t *testing.T) {
	e := newDiscoveryEnv(t)
	tc := e.teacher("gv")
	pub := e.course(tc, "Lap trinh Flutter", model.CourseStatusPublished)
	long := strings.Repeat("Giới thiệu về widget trong Flutter. ", 10)
	l1 := e.lesson(pub, "Đạo hàm cơ bản", nil, 1)
	l2 := e.lesson(pub, "Bai 2", &long, 2) // khớp theo mô tả ("widget")
	e.lesson(pub, "Khong lien quan", nil, 3)
	for _, status := range []string{model.CourseStatusDraft, model.CourseStatusPendingReview, model.CourseStatusRejected, model.CourseStatusArchived} {
		c := e.course(tc, "Khoa "+status, status)
		e.lesson(c, "Đạo hàm bí mật "+status, nil, 1)
	}
	gone := e.course(tc, "Khoa da xoa", model.CourseStatusPublished)
	e.lesson(gone, "Đạo hàm đã xoá", nil, 1)
	e.must(e.db.Delete(&gone).Error)

	// Không dấu, khác hoa/thường vẫn khớp; chỉ bài của khoá published.
	status, raw := e.get("/api/search/lessons?keyword=DAO%20HAM")
	if status != 200 {
		t.Fatalf("muốn 200, nhận %d %s", status, raw)
	}
	p := decode[searchPage](t, raw)
	if p.Data.Total != 1 || len(p.Data.Data) != 1 || p.Data.Data[0].LessonID != l1.ID.String() {
		t.Fatalf("chỉ được ra bài của khoá published: %s", raw)
	}
	if got := p.Data.Data[0]; got.Course.ID != pub.ID.String() || got.Course.Slug != pub.Slug || got.SectionTitle == "" {
		t.Errorf("thiếu thông tin deep link: %s", raw)
	}
	for _, leak := range []string{"bí mật", "đã xoá"} {
		if strings.Contains(raw, leak) {
			t.Errorf("lộ bài của khoá không published (%s): %s", leak, raw)
		}
	}

	// Khớp theo mô tả, snippet bị cắt còn 160 ký tự + "…".
	_, raw = e.get("/api/search/lessons?keyword=widget")
	p = decode[searchPage](t, raw)
	if p.Data.Total != 1 || p.Data.Data[0].LessonID != l2.ID.String() || p.Data.Data[0].Snippet == nil {
		t.Fatalf("khớp theo mô tả sai: %s", raw)
	}
	if s := []rune(*p.Data.Data[0].Snippet); len(s) > 161 || s[len(s)-1] != '…' {
		t.Errorf("snippet phải cắt còn 160 ký tự: %q", string(s))
	}

	// Ký tự đại diện của LIKE được hiểu theo nghĩa đen.
	if _, raw = e.get("/api/search/lessons?keyword=%25"); decode[searchPage](t, raw).Data.Total != 0 {
		t.Errorf("'%%' không được khớp mọi bài: %s", raw)
	}

	// Từ khoá rỗng / quá dài -> 400 ERR_VALIDATION.
	for _, q := range []string{"", "%20%20", strings.Repeat("a", 101)} {
		status, raw := e.get("/api/search/lessons?keyword=" + q)
		if status != 400 || !strings.Contains(raw, `"ERR_VALIDATION"`) {
			t.Errorf("keyword %q: muốn 400 ERR_VALIDATION, nhận %d %s", q, status, raw)
		}
	}
}

func TestDiscoveryRoutes_TimQuiz_KhongLoDapAn_PhanTrang(t *testing.T) {
	e := newDiscoveryEnv(t)
	tc := e.teacher("gv")
	pub := e.course(tc, "Toan 12", model.CourseStatusPublished)
	draft := e.course(tc, "Toan nhap", model.CourseStatusDraft)
	lesson := e.lesson(pub, "Bai hoc co quiz", nil, 1)
	draftLesson := e.lesson(draft, "Bai nhap", nil, 1)
	desc := "Ôn tập tích phân"

	byLesson := e.quiz(model.Quiz{LessonID: &lesson.ID, Title: "Kiểm tra tích phân 1", Description: &desc}, "CAU_HOI_BI_MAT", "DAP_AN_BI_MAT")
	byCourse := e.quiz(model.Quiz{CourseID: &pub.ID, Title: "Kiểm tra tích phân 2"}, "CAU_HOI_BI_MAT", "DAP_AN_BI_MAT")
	e.quiz(model.Quiz{CourseID: &draft.ID, Title: "Tích phân khoá nháp"}, "q", "a")
	e.quiz(model.Quiz{LessonID: &draftLesson.ID, Title: "Tích phân bài nháp"}, "q", "a")
	e.quiz(model.Quiz{Title: "Tích phân không gắn khoá"}, "q", "a")
	deleted := e.quiz(model.Quiz{CourseID: &pub.ID, Title: "Tích phân đã xoá"}, "q", "a")
	e.must(e.db.Delete(&deleted).Error)

	status, raw := e.get("/api/search/quizzes?keyword=tich%20phan")
	if status != 200 {
		t.Fatalf("muốn 200, nhận %d %s", status, raw)
	}
	p := decode[searchPage](t, raw)
	got := map[string]bool{}
	for _, it := range p.Data.Data {
		got[it.QuizID] = true
		if it.Course.ID != pub.ID.String() || it.Course.Slug != pub.Slug {
			t.Errorf("quiz phải trỏ về khoá published: %s", raw)
		}
	}
	if p.Data.Total != 2 || !got[byLesson.ID.String()] || !got[byCourse.ID.String()] {
		t.Fatalf("chỉ hai quiz của khoá published: %s", raw)
	}
	for _, leak := range []string{"CAU_HOI_BI_MAT", "DAP_AN_BI_MAT", "is_correct", "nháp", "không gắn", "đã xoá"} {
		if strings.Contains(raw, leak) {
			t.Errorf("không được lộ %q: %s", leak, raw)
		}
	}
	if !strings.Contains(raw, `"lesson_id":"`+lesson.ID.String()+`"`) {
		t.Errorf("quiz gắn bài học phải có lesson_id: %s", raw)
	}

	// Phân trang: page_size=1 trả 1 dòng, total vẫn 2; trang 3 rỗng.
	_, raw = e.get("/api/search/quizzes?keyword=tich%20phan&page=2&page_size=1")
	p = decode[searchPage](t, raw)
	if p.Data.Total != 2 || len(p.Data.Data) != 1 || p.Data.Page != 2 || p.Data.PageSize != 1 {
		t.Errorf("phân trang sai: %s", raw)
	}
	_, raw = e.get("/api/search/quizzes?keyword=tich%20phan&page=3&page_size=1")
	if p = decode[searchPage](t, raw); len(p.Data.Data) != 0 || p.Data.Total != 2 {
		t.Errorf("trang ngoài phạm vi phải rỗng: %s", raw)
	}
}

type teacherReviewPage struct {
	Data struct {
		Data []struct {
			ID           string `json:"id"`
			UserID       string `json:"user_id"`
			UserName     string `json:"user_name"`
			Rating       int    `json:"rating"`
			HelpfulCount int    `json:"helpful_count"`
			Course       struct {
				ID    string `json:"id"`
				Slug  string `json:"slug"`
				Title string `json:"title"`
			} `json:"course"`
		} `json:"data"`
		Total         int64   `json:"total"`
		Page          int     `json:"page"`
		PageSize      int     `json:"page_size"`
		AverageRating float64 `json:"average_rating"`
	} `json:"data"`
}

func TestDiscoveryRoutes_DanhGiaTheoGiangVien(t *testing.T) {
	e := newDiscoveryEnv(t)
	tc := e.teacher("gv")
	a := e.course(tc, "Khoa A", model.CourseStatusPublished)
	b := e.course(tc, "Khoa B", model.CourseStatusPublished)
	draft := e.course(tc, "Khoa nhap", model.CourseStatusDraft)
	other := e.course(e.teacher("gv-khac"), "Khoa nguoi khac", model.CourseStatusPublished)

	full := "Nguyen Van Hoc"
	base := time.Now().Add(-time.Hour)
	review := func(c model.Course, rating int, minutes int, fullName *string) model.Review {
		u := e.user("hv", fullName)
		r := model.Review{UserID: u.ID, CourseID: c.ID, Rating: rating}
		e.must(e.db.Create(&r).Error)
		e.must(e.db.Model(&r).Update("created_at", base.Add(time.Duration(minutes)*time.Minute)).Error)
		return r
	}
	oldest := review(a, 5, 1, nil)
	mid := review(b, 4, 2, &full)
	newest := review(a, 2, 3, nil)
	review(draft, 1, 4, nil)
	review(other, 1, 5, nil)
	helper := e.user("helper", nil)
	e.must(e.db.Create(&model.ReviewReaction{ReviewID: mid.ID, UserID: helper.ID, ReactionType: "helpful"}).Error)

	status, raw := e.get("/api/teachers/" + tc.ID.String() + "/reviews")
	if status != 200 {
		t.Fatalf("muốn 200, nhận %d %s", status, raw)
	}
	p := decode[teacherReviewPage](t, raw)
	if p.Data.Total != 3 || p.Data.AverageRating != 3.67 || len(p.Data.Data) != 3 {
		t.Fatalf("muốn 3 đánh giá, trung bình 3.67 (chỉ khoá published của chính giảng viên): %s", raw)
	}
	order := []string{p.Data.Data[0].ID, p.Data.Data[1].ID, p.Data.Data[2].ID}
	if order[0] != newest.ID.String() || order[1] != mid.ID.String() || order[2] != oldest.ID.String() {
		t.Errorf("phải mới nhất trước: %v", order)
	}
	m := p.Data.Data[1]
	if m.UserName != full || m.HelpfulCount != 1 || m.Course.ID != b.ID.String() || m.Course.Slug != b.Slug || m.Course.Title != "Khoa B" {
		t.Errorf("tác giả/khoá/lượt hữu ích sai: %+v", m)
	}

	_, raw = e.get("/api/teachers/" + tc.ID.String() + "/reviews?page=2&page_size=2")
	p = decode[teacherReviewPage](t, raw)
	if p.Data.Total != 3 || len(p.Data.Data) != 1 || p.Data.Data[0].ID != oldest.ID.String() || p.Data.Page != 2 || p.Data.PageSize != 2 {
		t.Errorf("phân trang sai: %s", raw)
	}

	// Giảng viên chưa có đánh giá: 200, danh sách rỗng (không null), trung bình 0.
	fresh := e.teacher("gv-moi")
	_, raw = e.get("/api/teachers/" + fresh.ID.String() + "/reviews")
	if !strings.Contains(raw, `"data":[]`) || !strings.Contains(raw, `"total":0`) || !strings.Contains(raw, `"average_rating":0`) {
		t.Errorf("giảng viên chưa có đánh giá: %s", raw)
	}

	// Riêng tư tên tác giả (cùng luật đánh giá theo khoá): người chọn "anonymous" hiện nhãn ẩn danh, không lộ id;
	// chính người đó (có token) vẫn thấy tên thật của mình.
	shy := "Tran Thi Kin"
	shyUser := e.user("kin", &shy)
	e.must(e.db.Create(&model.UserPreference{UserID: shyUser.ID, LeaderboardDisplay: "anonymous"}).Error)
	shyReview := model.Review{UserID: shyUser.ID, CourseID: b.ID, Rating: 3}
	e.must(e.db.Create(&shyReview).Error)
	path := "/api/teachers/" + tc.ID.String() + "/reviews"
	for _, tcase := range []struct {
		who      *model.User
		wantName string
		wantID   string
	}{{nil, service.AnonymousLearnerLabel, uuid.Nil.String()}, {&shyUser, shy, shyUser.ID.String()}} {
		_, raw := e.getAs(tcase.who, path)
		top := decode[teacherReviewPage](t, raw).Data.Data[0]
		if top.ID != shyReview.ID.String() || top.UserName != tcase.wantName || top.UserID != tcase.wantID {
			t.Errorf("tác giả ẩn danh (người xem %v): muốn %q/%s, nhận %+v", tcase.who != nil, tcase.wantName, tcase.wantID, top)
		}
		if tcase.who == nil && strings.Contains(raw, shy) {
			t.Errorf("khách không được thấy tên thật: %s", raw)
		}
	}

	// Không phải giảng viên / không tồn tại -> 404; id sai dạng -> 400.
	for _, id := range []string{e.user("hoc-vien", nil).ID.String(), uuid.NewString()} {
		if status, raw := e.get("/api/teachers/" + id + "/reviews"); status != 404 || !strings.Contains(raw, `"ERR_NOT_FOUND"`) {
			t.Errorf("muốn 404 ERR_NOT_FOUND, nhận %d %s", status, raw)
		}
	}
	if status, _ := e.get("/api/teachers/khong-phai-uuid/reviews"); status != 400 {
		t.Errorf("id sai dạng muốn 400, nhận %d", status)
	}
}

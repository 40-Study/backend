package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"study.com/v1/internal/model"
)

func aiSearchTitles(data map[string]interface{}) []string {
	rows, _ := data["results"].([]map[string]interface{})
	titles := make([]string, 0, len(rows))
	for _, r := range rows {
		titles = append(titles, r["title"].(string))
	}
	return titles
}

// search_courses chỉ thấy khoá đã xuất bản, chưa xoá, không thuộc đối tác đang bị khoá — với mọi vai trò, mọi bộ lọc.
func TestAITools_SearchCourses_NeverReturnsPrivateCourses(t *testing.T) {
	w := newAIToolWorld(t)
	python := w.course(w.teacher, "Lập trình Python cơ bản", model.CourseStatusPublished, 500000)
	english := w.course(w.teacher, "Tiếng Anh giao tiếp", model.CourseStatusPublished, 0)
	for status, title := range map[string]string{
		model.CourseStatusDraft: "Python bản nháp", model.CourseStatusPendingReview: "Python chờ duyệt",
		model.CourseStatusRejected: "Python bị từ chối", model.CourseStatusArchived: "Python đã ngừng bán",
	} {
		w.course(w.teacher, title, status, 100000)
	}
	deleted := w.course(w.teacher, "Python đã xoá", model.CourseStatusPublished, 100000)
	w.must(w.db.Delete(&deleted).Error)
	lockedPartner := w.user("t-locked", "TEACHER")
	w.course(lockedPartner, "Python của đối tác hết hạn", model.CourseStatusPublished, 100000)
	tier := model.PlatformFeeTier{Target: "TEACHER", Name: "Gói thử", Scale: "nhỏ"}
	w.must(w.db.Create(&tier).Error)
	w.must(w.db.Create(&model.PlatformSubscription{OwnerType: "TEACHER", OwnerID: lockedPartner.ID, TierID: tier.ID,
		PaidUntil: time.Now().Add(-24 * time.Hour)}).Error)
	private := []string{"nháp", "chờ duyệt", "từ chối", "ngừng bán", "đã xoá", "hết hạn"}

	searches := []map[string]interface{}{
		{"query": "python"}, {"query": "lap trinh"}, {}, {"query": "python", "limit": 10, "max_price": 1000000},
		{"query": "xyzzyq wqkzj"}, {"level": "beginner", "format": "self_paced"},
	}
	for _, role := range []struct {
		name string
		user model.User
	}{{"STUDENT", w.other}, {"PARENT", w.parent}, {"TEACHER", lockedPartner}, {"ADMIN", w.other}} {
		for _, args := range searches {
			data := w.wantOK(w.call(role.name, role.user, "search_courses", args))
			w.wantNoLeak(data, private...)
			w.wantNoLeak(data, w.teacher.Email, "40study.test")
		}
	}

	byKeyword := w.wantOK(w.call("STUDENT", w.other, "search_courses", map[string]interface{}{"query": "lap trinh python"}))
	if got := aiSearchTitles(byKeyword); len(got) != 1 || got[0] != python.Title || byKeyword["ranking"] != "lexical" {
		t.Fatalf("tìm không dấu phải ra đúng khoá Python công khai, nhận %v (%v)", got, byKeyword["ranking"])
	}
	if got := aiSearchTitles(w.wantOK(w.call("STUDENT", w.other, "search_courses", map[string]interface{}{"is_free": true}))); len(got) != 1 || got[0] != english.Title {
		t.Fatalf("lọc miễn phí phải chỉ ra khoá Tiếng Anh, nhận %v", got)
	}
	if got := aiSearchTitles(w.wantOK(w.call("STUDENT", w.other, "search_courses", map[string]interface{}{"min_price": 100000, "max_price": 600000}))); len(got) != 1 || got[0] != python.Title {
		t.Fatalf("lọc khoảng giá phải chỉ ra khoá Python, nhận %v", got)
	}
	if got := aiSearchTitles(w.wantOK(w.call("STUDENT", w.other, "search_courses", map[string]interface{}{"format": "class"}))); len(got) != 0 {
		t.Fatalf("chưa có khoá học theo lớp nào đang mở, nhận %v", got)
	}
	none := w.wantOK(w.call("STUDENT", w.other, "search_courses", map[string]interface{}{"query": "xyzzyq wqkzj"}))
	if none["no_keyword_match"] != true {
		t.Fatalf("không khớp từ khoá phải báo no_keyword_match, nhận %s", aiToolJSON(none))
	}
	w.wantCode(w.call("STUDENT", w.other, "search_courses", map[string]interface{}{"format": "online"}), AIToolInvalidArgs)

	// Khoá học theo lớp chỉ vào kết quả format=class khi còn lớp đang mở.
	cohort := w.course(w.teacher, "Toán tư duy theo lớp", model.CourseStatusPublished, 800000)
	w.must(w.db.Model(&cohort).Update("delivery_mode", model.CourseDeliveryModeCohort).Error)
	if got := aiSearchTitles(w.wantOK(w.call("STUDENT", w.other, "search_courses", map[string]interface{}{"format": "class"}))); len(got) != 0 {
		t.Fatalf("khoá theo lớp chưa có lớp mở không được vào kết quả, nhận %v", got)
	}
	w.must(w.db.Create(&model.Class{Name: "Lớp mở", Status: "active", CourseID: &cohort.ID}).Error)
	if got := aiSearchTitles(w.wantOK(w.call("STUDENT", w.other, "search_courses", map[string]interface{}{"format": "class"}))); len(got) != 1 || got[0] != cohort.Title {
		t.Fatalf("khoá theo lớp có lớp mở phải vào kết quả format=class, nhận %v", got)
	}

	// for_child_id: chỉ con đang liên kết; kết quả đánh dấu khoá con đã học.
	args := map[string]interface{}{"query": "python", "for_child_id": w.child.ID.String()}
	w.wantCode(w.call("PARENT", w.parent, "search_courses", args), AIToolNotLinked)
	w.wantCode(w.call("STUDENT", w.other, "search_courses", args), AIToolNotLinked)
	w.link(true, true)
	w.enroll(w.child, python)
	forChild := w.wantOK(w.call("PARENT", w.parent, "search_courses", args))
	rows := forChild["results"].([]map[string]interface{})
	if forChild["for_child"] == nil || len(rows) != 1 || rows[0]["already_enrolled"] != true {
		t.Fatalf("tìm cho con đã liên kết phải đánh dấu khoá con đang học, nhận %s", aiToolJSON(forChild))
	}
	// Liên kết không có can_view_progress: vẫn tìm được cho con nhưng không lộ khoá con đã ghi danh.
	w.must(w.db.Model(&model.ParentStudentRelation{}).Where("parent_user_id = ?", w.parent.ID).Update("can_view_progress", false).Error)
	noProgress := w.wantOK(w.call("PARENT", w.parent, "search_courses", args))
	rows = noProgress["results"].([]map[string]interface{})
	if len(rows) != 1 || rows[0]["already_enrolled"] != nil {
		t.Fatalf("thiếu can_view_progress thì không được đánh dấu khoá con đã ghi danh, nhận %s", aiToolJSON(noProgress))
	}
}

// aiTestEmbedder đóng vai harness /v1/embed: vector [1,0] cho câu hỏi và văn bản chứa `near`, [0,1] cho phần còn lại.
type aiTestEmbedder struct {
	near  string
	err   error
	calls [][]string
}

func (e *aiTestEmbedder) Embed(_ context.Context, texts []string) ([][]float64, error) {
	e.calls = append(e.calls, texts)
	if e.err != nil {
		return nil, e.err
	}
	out := make([][]float64, len(texts))
	for i, text := range texts {
		out[i] = []float64{0, 1}
		if i == 0 || strings.Contains(text, e.near) {
			out[i] = []float64{1, 0}
		}
	}
	return out, nil
}

// Có embedding thì xếp hạng ngữ nghĩa (vector khoá được cache); harness lỗi/không có embedding thì lặng lẽ dùng từ khoá.
func TestAITools_SearchCourses_SemanticRerankAndFallback(t *testing.T) {
	w := newAIToolWorld(t)
	w.course(w.teacher, "Lập trình Python cơ bản", model.CourseStatusPublished, 500000)
	w.course(w.teacher, "Tiếng Anh giao tiếp", model.CourseStatusPublished, 0)
	w.course(w.teacher, "Python bản nháp", model.CourseStatusDraft, 0)
	args := map[string]interface{}{"query": "python cho người đi làm cần nói chuyện với khách nước ngoài"}

	embedder := &aiTestEmbedder{near: "Tiếng Anh"}
	w.tools.d.Embedder = func() aiCourseEmbedder { return embedder }
	first := w.wantOK(w.call("STUDENT", w.other, "search_courses", args))
	if got := aiSearchTitles(first); first["ranking"] != "semantic" || len(got) != 2 || got[0] != "Tiếng Anh giao tiếp" {
		t.Fatalf("xếp hạng ngữ nghĩa phải đưa khoá gần nghĩa lên đầu, nhận %v (%v)", got, first["ranking"])
	}
	w.wantNoLeak(first, "bản nháp")
	for _, text := range embedder.calls[0] {
		if strings.Contains(text, "bản nháp") {
			t.Fatalf("khoá chưa xuất bản không được gửi đi nhúng: %q", text)
		}
	}
	w.wantOK(w.call("STUDENT", w.other, "search_courses", args))
	if len(embedder.calls) != 2 || len(embedder.calls[0]) != 3 || len(embedder.calls[1]) != 1 {
		t.Fatalf("lần hai chỉ nhúng câu hỏi (vector khoá đã cache), nhận số đoạn mỗi lần: %d, %d", len(embedder.calls[0]), len(embedder.calls[1]))
	}

	embedder.err = errors.New("embedding_unavailable")
	fallback := w.wantOK(w.call("STUDENT", w.other, "search_courses", args))
	if got := aiSearchTitles(fallback); fallback["ranking"] != "lexical" || len(got) != 1 || got[0] != "Lập trình Python cơ bản" {
		t.Fatalf("embedding lỗi phải quay về từ khoá, nhận %v (%v)", got, fallback["ranking"])
	}
	w.tools.d.Embedder = func() aiCourseEmbedder { return nil }
	if off := w.wantOK(w.call("STUDENT", w.other, "search_courses", args)); off["ranking"] != "lexical" {
		t.Fatalf("harness tắt phải dùng từ khoá, nhận %v", off["ranking"])
	}
}

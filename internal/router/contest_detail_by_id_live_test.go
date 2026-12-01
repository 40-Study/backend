package router

import (
	"testing"

	"github.com/google/uuid"
)

// GET /contests/:slug nhận cả id (UUID) lẫn slug: deep link/thông báo chỉ mang contest_id vẫn mở được chi tiết. Tra theo id
// đi qua CÙNG luật hiển thị với slug: bản nháp của giáo viên khác vẫn 404, id không tồn tại 404.
func TestContestLive_ChiTietTheoIDHoacSlug(t *testing.T) {
	e := newCtEnv(t)
	id, slug, _ := e.publishedContest("")

	for _, who := range []string{"student1", ""} {
		byID := e.must("xem theo id "+who, e.do("GET", "/api/contests/"+id.String(), who, ""), 200)
		bySlug := e.must("xem theo slug "+who, e.do("GET", "/api/contests/"+slug, who, ""), 200)
		if byID.data()["id"] != id.String() || byID.data()["slug"] != slug || bySlug.data()["id"] != id.String() {
			t.Fatalf("%q: theo id=%v/%v, theo slug=%v; muốn cùng cuộc thi %s (%s)", who, byID.data()["id"], byID.data()["slug"], bySlug.data()["id"], id, slug)
		}
	}

	e.must("id không tồn tại", e.do("GET", "/api/contests/"+uuid.NewString(), "student1", ""), 404)

	quizID, _ := e.newQuiz("teacherA")
	draft := e.must("A tao ban nhap", e.do("POST", "/api/contests", "teacherA", contestBody(quizID, "")), 201)
	draftID := draft.data()["id"].(string)
	e.must("B xem ban nhap qua id", e.do("GET", "/api/contests/"+draftID, "teacherB", ""), 404)
	e.must("hoc vien xem ban nhap qua id", e.do("GET", "/api/contests/"+draftID, "student1", ""), 404)
	e.must("A xem ban nhap cua minh qua id", e.do("GET", "/api/contests/"+draftID, "teacherA", ""), 200)
}

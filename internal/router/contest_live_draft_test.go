package router

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/repository"
)

// Discord bug-report: bài thi cuộc thi QUIZ không khôi phục được đáp án đang làm khi đóng app/đổi thiết bị. PUT /contests/:id/draft
// lưu nháp (body như /submit); /start mở lại cùng attempt trả saved_answers; nháp không chấm, nộp xong thì xoá và không lưu
// thêm; attempt của người khác bị từ chối.
func TestContestLive_DraftAnswersSurviveRestart(t *testing.T) {
	e := newCtEnv(t)
	quizID, key := e.newQuiz("teacherA")
	r := e.must("tao", e.do("POST", "/api/contests", "teacherA", contestBody(quizID, "")), 201)
	cid := r.data()["id"].(string)
	e.must("gui duyet", e.do("POST", "/api/contests/"+cid+"/submit-review", "teacherA", ""), 200)
	e.must("duyet", e.do("POST", "/api/admin/contests/"+cid+"/approve", "admin", `{"prizes":[{"rank_from":1,"rank_to":1,"grant_certificate":true}]}`), 200)
	e.setWindow(uuid.MustParse(cid), time.Minute, time.Hour)

	for _, who := range []string{"student1", "student2"} {
		e.must("join "+who, e.do("POST", "/api/contests/"+cid+"/join", who, ""), 201)
	}
	st := e.must("start", e.do("POST", "/api/contests/"+cid+"/start", "student1", ""), 200)
	attempt := st.data()["attempt_id"].(string)
	if saved, ok := st.data()["saved_answers"].([]interface{}); !ok || len(saved) != 0 {
		t.Fatalf("lan dau start: saved_answers phai la [] : %s", st.raw)
	}

	big := `{"attempt_id":"` + attempt + `","answers":[{"question_id":"` + key.order[0].String() + `","text_answer":"` + strings.Repeat("a", 10001) + `"}]}`
	e.must("nhap qua lon", e.do("PUT", "/api/contests/"+cid+"/draft", "student1", big), 413, "CONTEST_DRAFT_TOO_LARGE")

	d := e.must("luu nhap", e.do("PUT", "/api/contests/"+cid+"/draft", "student1", answersBody(attempt, key, 0)), 200)
	if n, _ := d.data()["answer_count"].(float64); n != 3 {
		t.Fatalf("answer_count: %s", d.raw)
	}
	// Mở lại bài (đóng app / máy khác): cùng attempt, còn nguyên nháp.
	again := e.must("start lai", e.do("POST", "/api/contests/"+cid+"/start", "student1", ""), 200)
	saved, _ := again.data()["saved_answers"].([]interface{})
	if again.data()["attempt_id"] != attempt || len(saved) != 3 {
		t.Fatalf("start lai phai tra dung attempt va 3 dap an nhap: %s", again.raw)
	}
	assertNoAnswerLeak(t, "start lai", again.raw)

	// Thí sinh khác dùng attempt của student1.
	e.must("start student2", e.do("POST", "/api/contests/"+cid+"/start", "student2", ""), 200)
	e.must("nhap attempt nguoi khac", e.do("PUT", "/api/contests/"+cid+"/draft", "student2", answersBody(attempt, key, 0)), 409, "CONTEST_ATTEMPT_MISMATCH")

	// Nháp không phải bài nộp: chấm theo body /submit. Nộp xong nháp bị xoá và không lưu thêm được.
	sub := e.must("nop", e.do("POST", "/api/contests/"+cid+"/submit", "student1", answersBody(attempt, key, 3)), 200)
	if s, _ := sub.data()["score"].(float64); s != 3 {
		t.Fatalf("diem phai theo bai nop, khong theo nhap: %s", sub.raw)
	}
	var left int64
	e.db.Raw("SELECT COUNT(*) FROM contest_participants WHERE attempt_id = ? AND draft_answers IS NOT NULL", attempt).Scan(&left)
	if left != 0 {
		t.Fatalf("nop xong van con nhap")
	}
	// Race lưu nháp song song với nộp: lần ghi đã qua kiểm tra ở service nhưng tới DB sau khi nộp thì không ghi được.
	var pid uuid.UUID
	e.db.Raw("SELECT id FROM contest_participants WHERE attempt_id = ?", attempt).Scan(&pid)
	if n, err := repository.NewContestRepository(e.db).SaveDraftAnswers(context.Background(), pid, uuid.MustParse(attempt), []byte(`[]`), time.Now()); err != nil || n != 0 {
		t.Fatalf("ghi nhap len bai da nop: n=%d err=%v, muon 0", n, err)
	}
	e.must("nhap sau khi nop", e.do("PUT", "/api/contests/"+cid+"/draft", "student1", answersBody(attempt, key, 0)), 409, "CONTEST_ALREADY_SUBMITTED")
}

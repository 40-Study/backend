package seeds

import (
	"math/rand"
	"time"

	"study.com/v1/internal/model"
)

// demo_scale_reviews.go — đánh giá khoá học (chỉ học viên đã ghi danh và đã học đáng kể) và lượt "hữu ích" cho đánh giá.
// Phân phối sao lệch về 4-5 như dữ liệu thật; mỗi khoá lệch nhẹ theo "chất lượng" riêng nên điểm trung bình khác nhau.

type scaleReviewRows struct {
	reviews   []model.Review
	reactions []model.ReviewReaction
	byUser    map[*scaleUser]int // số đánh giá đã viết, dùng cho huy hiệu
}

func (w *scaleWorld) buildScaleReviews() *scaleReviewRows {
	r := scaleRand("reviews")
	out := &scaleReviewRows{byUser: map[*scaleUser]int{}}
	for _, e := range w.plan.enrolls {
		res := w.learn.done[e]
		if e.Refunded || res == nil || res.Percent < 15 {
			continue
		}
		p := 0.40
		switch {
		case res.Finished:
			p = 0.95
		case res.Percent >= 60:
			p = 0.70
		}
		if !scaleChance(r, p) {
			continue
		}
		bias := float64(scaleID("quality", e.Course.Slug)[0])/127.5 - 1 // -1..1, cố định theo khoá
		stars := scaleStars(r, bias, res.Finished)
		var comment *string
		if scaleChance(r, 0.86) {
			topic := e.Course.Topics[r.Intn(len(e.Course.Topics))]
			comment = ptr(scaleReviewComment(r, stars, topic, e.Course.teacherFemale()))
		}
		at := scaleLater(res.Last, time.Duration(scaleBetween(r, 2, 72))*time.Hour, w.now)
		if res.Finished {
			at = scaleLater(res.CompletedAt, time.Duration(scaleBetween(r, 1, 96))*time.Hour, w.now)
		}
		rv := model.Review{BaseModel: model.BaseModel{ID: scaleID("review", e.Student.User.Email, e.Course.Slug)}, UserID: e.Student.User.ID, CourseID: e.Course.ID, Rating: stars, Comment: comment}
		rv.CreatedAt, rv.UpdatedAt = at, at
		out.reviews = append(out.reviews, rv)
		out.byUser[e.Student]++
		out.reactions = append(out.reactions, w.scaleReactions(r, rv, e)...)
	}
	return out
}

func (c *scaleCourse) teacherFemale() bool { return c.Teacher != nil && c.Teacher.Person.Female }

// scaleStars: 5 sao ~52%, 4 sao ~30%, 3 sao ~11%, 2 sao ~4%, 1 sao ~3%; người học xong hài lòng hơn, khoá tốt hơn thì nhiều sao hơn.
func scaleStars(r *rand.Rand, bias float64, finished bool) int {
	w := []float64{3 - bias, 4 - bias, 11 - bias*2, 30 - bias*2, 52 + bias*10}
	if finished {
		w[0], w[1], w[4] = w[0]*0.6, w[1]*0.7, w[4]*1.15
	}
	return scaleWeighted(r, w) + 1
}

// scaleReactions: vài lượt "hữu ích" (hiếm khi "không hữu ích") từ học viên khác của cùng khoá, sau khi đánh giá được đăng.
func (w *scaleWorld) scaleReactions(r *rand.Rand, rv model.Review, e *scaleEnroll) []model.ReviewReaction {
	if rv.Comment == nil || !scaleChance(r, 0.4) {
		return nil
	}
	peers := w.plan.byCourse[e.Course]
	var out []model.ReviewReaction
	seen := map[*scaleUser]bool{e.Student: true}
	for n := scaleBetween(r, 1, 4); n > 0; n-- {
		p := peers[r.Intn(len(peers))]
		if seen[p.Student] || p.Refunded || p.At.After(rv.CreatedAt) {
			continue
		}
		seen[p.Student] = true
		kind := "helpful"
		if scaleChance(r, 0.08) {
			kind = "not_helpful"
		}
		at := scaleLater(rv.CreatedAt, time.Duration(scaleBetween(r, 1, 200))*time.Hour, w.now)
		out = append(out, model.ReviewReaction{ID: scaleID("review_reaction", rv.ID.String(), p.Student.User.Email), CreatedAt: at,
			ReviewID: rv.ID, UserID: p.Student.User.ID, ReactionType: kind})
	}
	return out
}

func (w *scaleWorld) insertScaleReviews(t *scaleTx, rows *scaleReviewRows) error {
	if err := scaleInsert(t, "reviews", rows.reviews); err != nil {
		return err
	}
	return scaleInsert(t, "review_reactions", rows.reactions)
}

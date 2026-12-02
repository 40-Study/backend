package seeds

import (
	"fmt"
	"math/rand"
	"time"

	"study.com/v1/internal/model"
)

// demo_scale_discussions.go — bài viết diễn đàn, câu hỏi theo bài học, trả lời (kể cả của giảng viên khoá) và lượt bình chọn.
// reply_count / upvote_count được ghi đúng bằng số bản ghi thật (upvote trừ downvote), như DiscussionService.

const (
	scaleForumPostCount      = 60
	scaleLessonQuestionCount = 80
)

type scaleDiscussionRows struct {
	posts []model.Discussion
	votes []model.DiscussionVote
}

func (w *scaleWorld) buildScaleDiscussions() *scaleDiscussionRows {
	r := scaleRand("discussions")
	out := &scaleDiscussionRows{}
	for i := 0; i < scaleForumPostCount; i++ {
		c, e := w.pickScaleLearner(r, false)
		if e == nil {
			continue
		}
		tpl := scaleForumTemplates[r.Intn(len(scaleForumTemplates))]
		if tpl.Cat == "design" && c.CategorySlug != "thiet-ke-ui-ux" {
			tpl = scaleForumTemplates[0]
		}
		topic := scalePick(r, c.Topics)
		gv := scaleGV(c)
		title := scaleFill(tpl.Title, topic, c.Title, c.Project, gv)
		content := scaleFill(tpl.Content, topic, c.Title, c.Project, gv)
		d := model.Discussion{UserID: e.Student.User.ID, Content: content, Title: &title, Category: ptr(tpl.Cat), IsPinned: i < 2}
		d.ID = scaleID("discussion", fmt.Sprint(i))
		d.Slug = ptr(slugify(scaleASCII(title)) + "-" + d.ID.String()[:6])
		w.finishScaleThread(r, out, d, e, c, topic, gv, scaleBetween(r, 0, 4))
	}
	for i := 0; i < scaleLessonQuestionCount; i++ {
		c, e := w.pickScaleLearner(r, true)
		if e == nil {
			continue
		}
		done := w.learn.done[e].Completed
		ls := c.Lessons[r.Intn(done)]
		gv := scaleGV(c)
		title := "Hỏi về bài: " + ls.Title
		d := model.Discussion{UserID: e.Student.User.ID, LessonID: &ls.ID, Title: &title, Category: ptr("qna"),
			Content: scaleFill(scalePick(r, scaleLessonQuestionTemplates), ls.Title, c.Title, c.Project, gv)}
		d.ID = scaleID("discussion", "q", fmt.Sprint(i))
		d.Slug = ptr("hoi-dap-" + slugify(scaleASCII(ls.Title)) + "-" + d.ID.String()[:6])
		if ls.Type == "video" {
			d.VideoTimestampSecs = ptr(scaleBetween(r, 1, 4))
		}
		w.finishScaleThread(r, out, d, e, c, ls.Title, gv, scaleBetween(r, 1, 2))
	}
	return out
}

func scaleGV(c *scaleCourse) string {
	if c.teacherFemale() {
		return "cô"
	}
	return "thầy"
}

// pickScaleLearner chọn một khoá phổ biến và một học viên (chưa hoàn tiền) của khoá đó; withProgress yêu cầu đã học >= 1 bài.
func (w *scaleWorld) pickScaleLearner(r *rand.Rand, withProgress bool) (*scaleCourse, *scaleEnroll) {
	for tries := 0; tries < 30; tries++ {
		c := w.courses[scaleWeighted(r, w.coursePopularity())]
		peers := w.plan.byCourse[c]
		if len(peers) < 5 || len(c.Topics) == 0 {
			continue
		}
		e := peers[r.Intn(len(peers))]
		if e.Refunded || (withProgress && (w.learn.done[e] == nil || w.learn.done[e].Completed < 1)) {
			continue
		}
		return c, e
	}
	return nil, nil
}

// finishScaleThread đặt thời điểm bài, sinh trả lời + bình chọn và ghi bộ đếm của bài gốc.
func (w *scaleWorld) finishScaleThread(r *rand.Rand, out *scaleDiscussionRows, d model.Discussion, e *scaleEnroll, c *scaleCourse, topic, gv string, replies int) {
	peers := w.plan.byCourse[c]
	at := scaleGrowthTime(r, maxTime(e.At.Add(24*time.Hour), w.now.AddDate(0, 0, -scaleWindowDays)), w.now.Add(-time.Hour))
	d.CreatedAt, d.UpdatedAt = at, at
	last := at
	var items []model.Discussion
	for n := 0; n < replies; n++ {
		last = scaleLater(last, time.Duration(scaleBetween(r, 1, 30))*time.Hour, w.now)
		rep := model.Discussion{ParentID: &d.ID, UserID: peers[r.Intn(len(peers))].Student.User.ID,
			Content: scaleFill(scalePick(r, scaleStudentReplies), topic, c.Title, c.Project, gv)}
		if n == 0 && (d.LessonID != nil || scaleChance(r, 0.55)) {
			rep.UserID, rep.IsInstructorAnswer = c.InstructorID, true
			rep.Content = scaleFill(scalePick(r, scaleInstructorReplies), topic, c.Title, c.Project, gv)
		}
		rep.ID = scaleID("discussion", d.ID.String(), fmt.Sprint(n))
		rep.CreatedAt, rep.UpdatedAt = last, last
		if rep.UserID == d.UserID {
			continue
		}
		items = append(items, rep)
	}
	ups := 0
	seen := map[*scaleUser]bool{e.Student: true}
	for n := scaleBetween(r, 0, 9); n > 0; n-- {
		p := peers[r.Intn(len(peers))]
		if seen[p.Student] {
			continue
		}
		seen[p.Student] = true
		kind := "upvote"
		if scaleChance(r, 0.07) {
			kind = "downvote"
		} else {
			ups++
		}
		out.votes = append(out.votes, model.DiscussionVote{ID: scaleID("discussion_vote", d.ID.String(), p.Student.User.Email),
			CreatedAt: scaleLater(at, time.Duration(scaleBetween(r, 1, 120))*time.Hour, w.now), UserID: p.Student.User.ID, DiscussionID: d.ID, VoteType: kind})
	}
	d.ReplyCount, d.UpvoteCount = len(items), ups-(len(seen)-1-ups)
	out.posts = append(out.posts, d)
	out.posts = append(out.posts, items...)
}

func (w *scaleWorld) insertScaleDiscussions(t *scaleTx, rows *scaleDiscussionRows) error {
	if err := scaleInsert(t, "discussions", rows.posts); err != nil {
		return err
	}
	return scaleInsert(t, "discussion_votes", rows.votes)
}

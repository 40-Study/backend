package service

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// Tác giả bài diễn đàn, bình luận và đánh giá khoá học hiện tên theo leaderboard_display (cùng luật bảng xếp hạng):
// name = họ tên thật; username = chỉ tên đăng nhập; anonymous = nhãn ẩn danh, author_id/user_id = UUID 0, không avatar.
// Chính chủ và admin (người xem trong ctx) luôn thấy thật. Field luôn có mặt.

type authorCase struct {
	display string
	user    model.User
}

func authorPrivacyUsers(t *testing.T, f *s2Fixture) []authorCase {
	t.Helper()
	var out []authorCase
	for _, display := range []string{"", "name", "username", "anonymous"} {
		u := f.user("author-" + display)
		full, avatar := "Ho Ten That "+display, "https://img.test/"+display+".png"
		if err := f.db.Model(&u).Updates(map[string]any{"full_name": full, "avatar_url": avatar}).Error; err != nil {
			t.Fatal(err)
		}
		u.FullName, u.AvatarURL = &full, &avatar
		if display != "" {
			mustCreate(t, f.db, &model.UserPreference{UserID: u.ID, LeaderboardDisplay: display})
		}
		out = append(out, authorCase{display, u})
	}
	return out
}

type authorSeen struct {
	id     uuid.UUID
	name   string
	avatar *string
}

// checkAuthorSeen: reveal = người xem là chính chủ hoặc admin (thấy thật).
func checkAuthorSeen(t *testing.T, label string, c authorCase, got authorSeen, reveal bool) {
	t.Helper()
	wantID, wantName, wantAvatar := c.user.ID, *c.user.FullName, c.user.AvatarURL
	if !reveal {
		switch c.display {
		case "username":
			wantName = c.user.UserName
		case "anonymous":
			wantID, wantName, wantAvatar = uuid.Nil, AnonymousLearnerLabel, nil
		}
	}
	if got.id != wantID || got.name != wantName || (got.avatar == nil) != (wantAvatar == nil) {
		t.Errorf("%s display=%q: id=%s name=%q avatar=%v, muốn id=%s name=%q avatar=%v", label, c.display, got.id, got.name, got.avatar, wantID, wantName, wantAvatar)
	}
}

func TestAuthorNamePrivacy_DienDan(t *testing.T) {
	f := newS2Fixture(t)
	viewer, admin := f.user("viewer"), f.user("admin")
	svc := NewDiscussionService(repository.NewDiscussionRepository(f.db), repository.NewEnrollmentRepository(f.db))
	svc.SetAuthorDisplayReader(repository.NewUserPreferenceRepository(f.db))
	bg := context.Background()

	authors := authorPrivacyUsers(t, f)
	byPost := map[uuid.UUID]authorCase{}
	for _, a := range authors {
		post, err := svc.CreatePost(bg, a.user.ID, dto.CreateForumPostDTO{Title: "Bai cua " + a.display, Content: "noi dung", Category: "qna"})
		if err != nil {
			t.Fatal(err)
		}
		// Tác giả vừa tạo luôn thấy tên thật của chính mình.
		checkAuthorSeen(t, "CreatePost", a, authorSeen{post.AuthorID, post.AuthorName, post.AvatarURL}, true)
		byPost[post.ID] = a
	}
	// Mọi tác giả bình luận + trả lời dưới bài của tác giả đầu tiên.
	var hostID uuid.UUID
	for id, a := range byPost {
		if a.display == "" {
			hostID = id
		}
	}
	var hostSlug string
	if err := f.db.Model(&model.Discussion{}).Where("id = ?", hostID).Select("slug").Scan(&hostSlug).Error; err != nil || hostSlug == "" {
		t.Fatalf("slug bài: %q %v", hostSlug, err)
	}
	byComment, byReply := map[uuid.UUID]authorCase{}, map[uuid.UUID]authorCase{}
	for _, a := range authors {
		cm, err := svc.AddComment(bg, hostSlug, a.user.ID, dto.CreateForumCommentDTO{Content: "binh luan"})
		if err != nil {
			t.Fatal(err)
		}
		byComment[cm.ID] = a
		parent := cm.ID.String()
		reply, err := svc.AddComment(bg, hostSlug, a.user.ID, dto.CreateForumCommentDTO{Content: "tra loi", ParentID: &parent})
		if err != nil {
			t.Fatal(err)
		}
		checkAuthorSeen(t, "AddComment trả lời", a, authorSeen{reply.AuthorID, reply.AuthorName, reply.AvatarURL}, true)
		byReply[reply.ID] = a
	}

	viewers := []struct {
		name  string
		ctx   context.Context
		id    *uuid.UUID
		admin bool
	}{
		{"khách", bg, nil, false},
		{"người khác", WithAuthorViewer(bg, viewer.ID, false), &viewer.ID, false},
		{"admin", WithAuthorViewer(bg, admin.ID, true), &admin.ID, true},
	}
	for _, v := range viewers {
		list, err := svc.ListPosts(v.ctx, "", 1, 50, v.id)
		if err != nil {
			t.Fatal(err)
		}
		seen := 0
		for _, p := range list.Posts {
			if a, ok := byPost[p.ID]; ok {
				seen++
				checkAuthorSeen(t, "ListPosts/"+v.name, a, authorSeen{p.AuthorID, p.AuthorName, p.AvatarURL}, v.admin)
			}
		}
		if seen != len(byPost) {
			t.Fatalf("ListPosts/%s: thấy %d/%d bài", v.name, seen, len(byPost))
		}

		detail, err := svc.GetPostBySlug(v.ctx, hostSlug, v.id)
		if err != nil {
			t.Fatal(err)
		}
		checkAuthorSeen(t, "GetPostBySlug/"+v.name, byPost[hostID], authorSeen{detail.AuthorID, detail.AuthorName, detail.AvatarURL}, v.admin)
		// Chi tiết bài hiện chỉ trả bình luận trực tiếp (GetCommentsByPostID lọc parent_id = bài); trả lời lồng nếu có
		// mặt cũng phải theo luật, nên vẫn kiểm.
		count := 0
		for _, c := range detail.Comments {
			checkAuthorSeen(t, "bình luận/"+v.name, byComment[c.ID], authorSeen{c.AuthorID, c.AuthorName, c.AvatarURL}, v.admin)
			count++
			for _, r := range c.Replies {
				checkAuthorSeen(t, "trả lời/"+v.name, byReply[r.ID], authorSeen{r.AuthorID, r.AuthorName, r.AvatarURL}, v.admin)
			}
		}
		if count != len(byComment) {
			t.Fatalf("GetPostBySlug/%s: thấy %d/%d bình luận", v.name, count, len(byComment))
		}
	}

	// Chính chủ thấy tên thật của mình trên danh sách, kể cả khi chọn ẩn danh; tác giả khác vẫn theo cài đặt.
	for _, a := range authors {
		list, err := svc.ListPosts(WithAuthorViewer(bg, a.user.ID, false), "", 1, 50, &a.user.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range list.Posts {
			if other, ok := byPost[p.ID]; ok {
				checkAuthorSeen(t, "ListPosts/chính chủ "+a.display, other, authorSeen{p.AuthorID, p.AuthorName, p.AvatarURL}, other.user.ID == a.user.ID)
			}
		}
	}
}

func TestAuthorNamePrivacy_DanhGiaKhoaHoc(t *testing.T) {
	f := newS2Fixture(t)
	viewer, admin := f.user("viewer"), f.user("admin")
	course := f.course(f.user("owner"))
	svc := NewReviewService(repository.NewReviewRepository(f.db), repository.NewCourseRepository(f.db), repository.NewEnrollmentRepository(f.db), nil)
	svc.SetAuthorDisplayReader(repository.NewUserPreferenceRepository(f.db))
	bg := context.Background()

	authors := authorPrivacyUsers(t, f)
	byReview := map[uuid.UUID]authorCase{}
	for _, a := range authors {
		mustCreate(t, f.db, &model.Enrollment{UserID: a.user.ID, CourseID: course.ID, EnrolledAt: time.Now()})
		r, err := svc.CreateReview(bg, a.user.ID, course.ID, dto.CreateReviewDTO{Rating: 5})
		if err != nil {
			t.Fatal(err)
		}
		checkAuthorSeen(t, "CreateReview", a, authorSeen{r.UserID, r.UserName, r.AvatarURL}, true)
		byReview[r.ID] = a
	}

	check := func(label string, ctx context.Context, queryUser *uuid.UUID, reveal func(a authorCase) bool) {
		t.Helper()
		list, err := svc.GetReviewsByCourse(ctx, course.ID, queryUser, 1, 50)
		if err != nil {
			t.Fatal(err)
		}
		if len(list.Data) != len(byReview) {
			t.Fatalf("%s: %d đánh giá, muốn %d", label, len(list.Data), len(byReview))
		}
		for _, r := range list.Data {
			a := byReview[r.ID]
			checkAuthorSeen(t, label, a, authorSeen{r.UserID, r.UserName, r.AvatarURL}, reveal(a))
		}
	}
	never := func(authorCase) bool { return false }
	check("khách", bg, nil, never)
	check("người khác", WithAuthorViewer(bg, viewer.ID, false), &viewer.ID, never)
	check("admin", WithAuthorViewer(bg, admin.ID, true), &admin.ID, func(authorCase) bool { return true })
	for _, a := range authors {
		self := a.user.ID
		check("chính chủ "+a.display, WithAuthorViewer(bg, self, false), &self, func(o authorCase) bool { return o.user.ID == self })
	}
	// user_id trên query (phần reaction) không phải danh tính đã xác thực: gửi id của người ẩn danh không mở được tên thật.
	for _, a := range authors {
		if a.display == "anonymous" {
			check("khách giả user_id", bg, &a.user.ID, never)
		}
	}
}

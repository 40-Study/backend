package service

// AddComment phải kiểm parent_id: cùng chuỗi với bài trong URL, còn sống và không bị ẩn. Trước đây chỉ parse uuid nên
// POST /discussions/A/comments với parent_id của bình luận ở bài B gắn trả lời vào B (qua lockThreadRoot) và bỏ qua
// kiểm tra bài B đã ẩn. Postgres thật.

import (
	"context"
	"errors"
	"testing"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func (d *discussionCountFixture) addCommentTo(slug string, parentID string) (*dto.ForumCommentResponseDTO, error) {
	d.t.Helper()
	return d.svc.AddComment(context.Background(), slug, d.user, dto.CreateForumCommentDTO{Content: "trả lời", ParentID: &parentID})
}

func (d *discussionCountFixture) otherPostWithReply() (otherID string, replyID string) {
	d.t.Helper()
	other, err := d.svc.CreatePost(context.Background(), d.user, dto.CreateForumPostDTO{Title: "Bài B", Content: "x", Category: "qna"})
	if err != nil {
		d.t.Fatal(err)
	}
	c, err := d.svc.AddComment(context.Background(), other.Slug, d.user, dto.CreateForumCommentDTO{Content: "bình luận ở B"})
	if err != nil {
		d.t.Fatal(err)
	}
	return other.ID.String(), c.ID.String()
}

func TestAddComment_ParentFromOtherPost_Rejected(t *testing.T) {
	d := newDiscussionCountFixture(t)
	otherID, otherReply := d.otherPostWithReply()

	for name, parent := range map[string]string{"bài gốc của bài khác": otherID, "bình luận của bài khác": otherReply} {
		if _, err := d.addCommentTo(d.post.Slug, parent); !errors.Is(err, ErrDiscussionInvalidParent) {
			t.Errorf("%s: err = %v, muốn ErrDiscussionInvalidParent", name, err)
		}
	}
	var n int64
	d.f.db.Model(&model.Discussion{}).Where("content = ?", "trả lời").Count(&n)
	if n != 0 {
		t.Errorf("có %d trả lời bị chèn dù parent sai bài", n)
	}
}

func TestAddComment_ParentHiddenOrDeletedOrMissing_Rejected(t *testing.T) {
	d := newDiscussionCountFixture(t)
	hidden, deleted := d.reply(nil), d.reply(nil)
	d.f.exec("UPDATE discussions SET is_hidden = true WHERE id = ?", hidden)
	if err := d.svc.DeletePost(context.Background(), deleted, d.user); err != nil {
		t.Fatal(err)
	}

	for name, parent := range map[string]string{
		"parent đã ẩn":      hidden.String(),
		"parent đã xoá":     deleted.String(),
		"parent không có":   "00000000-0000-0000-0000-000000000001",
		"parent không uuid": "khong-phai-uuid",
	} {
		if _, err := d.addCommentTo(d.post.Slug, parent); !errors.Is(err, ErrDiscussionInvalidParent) {
			t.Errorf("%s: err = %v, muốn ErrDiscussionInvalidParent", name, err)
		}
	}
}

func TestAddComment_ValidNestedParent_StillWorks(t *testing.T) {
	d := newDiscussionCountFixture(t)
	top := d.reply(nil)
	nested := d.reply(ptr(top.String()))
	deep, err := d.addCommentTo(d.post.Slug, nested.String())
	if err != nil {
		t.Fatalf("trả lời lồng sâu hợp lệ bị từ chối: %v", err)
	}
	if deep.ID == nested {
		t.Fatal("id trả lời trùng parent")
	}
	if got := d.storedCount(); got != 3 {
		t.Errorf("reply_count = %d, muốn 3", got)
	}
	// parent là chính bài gốc cũng hợp lệ
	if _, err := d.addCommentTo(d.post.Slug, d.post.ID.String()); err != nil {
		t.Errorf("parent là bài gốc bị từ chối: %v", err)
	}
}

func ptr(s string) *string { return &s }

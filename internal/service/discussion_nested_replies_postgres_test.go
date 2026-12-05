package service

// Bug forum 1578501950998052975: trả lời một bình luận (parent_id = bình luận) lưu được (201) nhưng chi tiết bài
// trả "replies": [] vì GetCommentsByPostID chỉ lấy `parent_id = bài`. Postgres thật (schema tạm).
// Mutation đã kiểm: trả GetCommentsByPostID về lọc `parent_id = ?` làm TestGetPostBySlug_ReturnsNestedRepliesAtEveryDepth
// ĐỎ; hai test sau giữ hành vi lọc (nhánh đã xoá, bình luận bị ẩn) khi đã lấy cả cây.

import (
	"context"
	"testing"

	"study.com/v1/internal/dto"
)

func commentIDs(cs []dto.ForumCommentResponseDTO) []string {
	out := make([]string, 0, len(cs))
	for _, c := range cs {
		out = append(out, c.ID.String())
	}
	return out
}

func TestGetPostBySlug_ReturnsNestedRepliesAtEveryDepth(t *testing.T) {
	d := newDiscussionCountFixture(t)
	top := d.reply(nil)
	topStr := top.String()
	child := d.reply(&topStr)
	childStr := child.String()
	grandchild := d.reply(&childStr)
	other := d.reply(nil)

	detail, err := d.svc.GetPostBySlug(context.Background(), d.post.Slug, &d.user)
	if err != nil {
		t.Fatalf("lấy chi tiết: %v", err)
	}
	if got := commentIDs(detail.Comments); len(got) != 2 || got[0] != top.String() || got[1] != other.String() {
		t.Fatalf("bình luận gốc = %v, muốn [%s %s] (trả lời lồng không được bị đẩy lên gốc)", got, top, other)
	}
	l1 := detail.Comments[0].Replies
	if got := commentIDs(l1); len(got) != 1 || got[0] != child.String() {
		t.Fatalf("trả lời cấp 1 = %v, muốn [%s]", got, child)
	}
	if got := commentIDs(l1[0].Replies); len(got) != 1 || got[0] != grandchild.String() {
		t.Fatalf("trả lời cấp 2 = %v, muốn [%s]", got, grandchild)
	}
	if len(detail.Comments[1].Replies) != 0 {
		t.Errorf("bình luận không có trả lời mà Replies = %v", commentIDs(detail.Comments[1].Replies))
	}
	if got := d.storedCount(); got != 4 {
		t.Errorf("reply_count = %d, muốn 4 (khớp số bình luận hiện ra)", got)
	}
}

// Trả lời nằm dưới một trả lời đã xoá không hiện (khớp DiscussionLiveReplyCountSQL), bình luận khác giữ nguyên.
func TestGetPostBySlug_SkipsRepliesUnderDeletedReply(t *testing.T) {
	d := newDiscussionCountFixture(t)
	top := d.reply(nil)
	topStr := top.String()
	child := d.reply(&topStr)
	childStr := child.String()
	_ = d.reply(&childStr)

	if err := d.svc.DeletePost(context.Background(), child, d.user); err != nil {
		t.Fatalf("xoá trả lời: %v", err)
	}
	detail, err := d.svc.GetPostBySlug(context.Background(), d.post.Slug, &d.user)
	if err != nil {
		t.Fatalf("lấy chi tiết: %v", err)
	}
	if len(detail.Comments) != 1 || detail.Comments[0].ID != top {
		t.Fatalf("bình luận gốc = %v, muốn [%s]", commentIDs(detail.Comments), top)
	}
	if n := len(detail.Comments[0].Replies); n != 0 {
		t.Errorf("còn %d trả lời dưới nhánh đã xoá: %v", n, commentIDs(detail.Comments[0].Replies))
	}
	if got := d.storedCount(); got != 1 {
		t.Errorf("reply_count = %d, muốn 1", got)
	}
}

// Bình luận bị kiểm duyệt ẩn: người xem thường không thấy cả nhánh trả lời của nó (không bị đẩy lên gốc).
func TestGetPostBySlug_HiddenCommentHidesItsReplies(t *testing.T) {
	d := newDiscussionCountFixture(t)
	hidden := d.reply(nil)
	hiddenStr := hidden.String()
	_ = d.reply(&hiddenStr)
	visible := d.reply(nil)

	if err := d.f.db.Exec("UPDATE discussions SET is_hidden = true WHERE id = ?", hidden).Error; err != nil {
		t.Fatalf("ẩn bình luận: %v", err)
	}
	detail, err := d.svc.GetPostBySlug(context.Background(), d.post.Slug, &d.user)
	if err != nil {
		t.Fatalf("lấy chi tiết: %v", err)
	}
	if got := commentIDs(detail.Comments); len(got) != 1 || got[0] != visible.String() {
		t.Fatalf("người xem thường thấy %v, muốn chỉ [%s]", got, visible)
	}
}

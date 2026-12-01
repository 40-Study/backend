package service

import (
	"context"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// AuthorDisplayReader đọc cài đặt "Hiển thị trên bảng xếp hạng" (user_preferences.leaderboard_display) của nhiều người một
// lần. Tác giả bài diễn đàn, bình luận và đánh giá khoá học hiện tên theo CÙNG luật với bảng xếp hạng (presentLeaderboardUser):
// "username" chỉ hiện tên đăng nhập, "anonymous" hiện nhãn ẩn danh và giấu id/avatar; chính chủ và admin luôn thấy thật.
type AuthorDisplayReader interface {
	LeaderboardDisplays(ctx context.Context, userIDs []uuid.UUID) (map[uuid.UUID]string, error)
}

type authorViewerKey struct{}

// WithAuthorViewer gắn người xem ĐÃ XÁC THỰC (handler lấy từ token, không bao giờ từ query) và cờ admin hệ thống (handler
// quyết định bằng isAdminActor) vào ctx. Không gắn = khách: chỉ thấy tên theo cài đặt của tác giả. Đi qua ctx thay vì tham số
// vì có route (danh sách đánh giá) nhận user_id từ query cho phần reaction, mà id đó không được dùng để mở khoá tên thật.
func WithAuthorViewer(ctx context.Context, userID uuid.UUID, isAdmin bool) context.Context {
	return context.WithValue(ctx, authorViewerKey{}, &LeaderboardViewer{UserID: userID, IsAdmin: isAdmin})
}

func authorViewerFrom(ctx context.Context) *LeaderboardViewer {
	v, _ := ctx.Value(authorViewerKey{}).(*LeaderboardViewer)
	return v
}

// authorView là phần danh tính tác giả mà người xem được thấy. ID = uuid.Nil khi tác giả ẩn danh (giữ kiểu chuỗi UUID của
// author_id/user_id cho client cũ; id thật dẫn tới hồ sơ nên không được lộ).
type authorView struct {
	ID     uuid.UUID
	Name   string
	Avatar *string
}

// authorPresenter dựng authorView cho một tác giả (id + bản ghi user đã preload).
type authorPresenter func(authorID uuid.UUID, u model.User) authorView

// revealAuthor: không áp riêng tư (người xem chính là tác giả, vd vừa tạo bài/bình luận/đánh giá).
func revealAuthor(authorID uuid.UUID, u model.User) authorView {
	name := u.UserName
	if u.FullName != nil && *u.FullName != "" {
		name = *u.FullName
	}
	return authorView{ID: authorID, Name: name, Avatar: u.AvatarURL}
}

// newAuthorPresenter đọc cài đặt của mọi tác giả trong authorIDs một lần rồi trả presenter áp luật cho người xem trong ctx
// (WithAuthorViewer; không có = khách). reader nil (chưa nối) thì coi mọi tác giả là "name" như trước khi có luật này.
func newAuthorPresenter(ctx context.Context, reader AuthorDisplayReader, authorIDs []uuid.UUID) (authorPresenter, error) {
	displays := map[uuid.UUID]string{}
	if reader != nil && len(authorIDs) > 0 {
		var err error
		if displays, err = reader.LeaderboardDisplays(ctx, authorIDs); err != nil {
			return nil, err
		}
	}
	viewer := authorViewerFrom(ctx)
	return func(authorID uuid.UUID, u model.User) authorView {
		who := presentLeaderboardUser(displays[authorID], authorID, u.FullName, u.UserName, u.AvatarURL, viewer)
		out := authorView{Name: who.DisplayName, Avatar: who.AvatarURL}
		if who.UserID != nil {
			out.ID = *who.UserID
		}
		return out
	}, nil
}

package service

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

// ErrDiscussionLessonNotFound (R7, code-reviewer-260919-1557): lesson_id gui len (tao bai hoi
// dap theo bai, hoac doc /lessons/:lessonId/discussions) khong ton tai/khong thuoc khoa nao —
// truoc day FK sai roi thang xuong Postgres, tra ve 500 tho qua err.Error(). Handler anh xa
// sang 404.
var ErrDiscussionLessonNotFound = errors.New("lesson not found")

// ErrDiscussionNotEnrolled (R7): user chua enroll khoa hoc chua bai hoc nay — truoc day
// doc/ghi hoi dap theo bai KHONG kiem enroll gi ca, bat ky ai da dang nhap deu doc duoc Q&A
// cua bat ky bai tra phi nao (kha viec ghi con te hon: tao duoc bai hoi dap gan vao bai chua tung
// hoc). Handler anh xa sang 403, dung mau voi ErrNoteNotEnrolled (note_service.go).
var ErrDiscussionNotEnrolled = errors.New("not enrolled in the course containing this lesson")

// ErrDiscussionInvalidParent: parent_id của bình luận không hợp lệ (không phải uuid, không tồn tại, đã xoá/ẩn, hoặc
// thuộc bài khác với bài trong URL). Trước đây không kiểm nên trả lời gắn được vào bài khác và bỏ qua kiểm tra ẩn của bài
// đó. Handler ánh xạ sang 400.
var ErrDiscussionInvalidParent = errors.New("invalid parent_id")

type DiscussionServiceInterface interface {
	CreatePost(ctx context.Context, userID uuid.UUID, req dto.CreateForumPostDTO) (*dto.ForumPostResponseDTO, error)
	GetPostBySlug(ctx context.Context, slug string, userID *uuid.UUID) (*dto.ForumPostDetailResponseDTO, error)
	ListPosts(ctx context.Context, category string, page, pageSize int, userID *uuid.UUID) (*dto.ForumPostListResponseDTO, error)
	// ListPostsByLesson (Phase 1 §5): hoi dap gan voi MOT bai hoc cu the — GET
	// /lessons/:lessonId/discussions, tra CUNG SHAPE voi ListPosts.
	//
	// R7: userID BAT BUOC phai co gia tri (route da qua AuthMiddleware) va PHAI la nguoi da
	// enroll khoa hoc chua lessonID — xem ErrDiscussionNotEnrolled/ErrDiscussionLessonNotFound.
	ListPostsByLesson(ctx context.Context, lessonID uuid.UUID, page, pageSize int, userID *uuid.UUID) (*dto.ForumPostListResponseDTO, error)
	AddComment(ctx context.Context, postSlug string, userID uuid.UUID, req dto.CreateForumCommentDTO) (*dto.ForumCommentResponseDTO, error)
	VoteDiscussion(ctx context.Context, discussionID, userID uuid.UUID, voteType string) error
	RemoveVote(ctx context.Context, discussionID, userID uuid.UUID) error
	DeletePost(ctx context.Context, postID, userID uuid.UUID) error
}

type DiscussionService struct {
	repo           repository.DiscussionRepositoryInterface
	enrollmentRepo repository.EnrollmentRepositoryInterface
	// authorDisplays: cài đặt hiển thị tên của tác giả (author_privacy.go). nil = chưa nối, mọi tác giả hiện tên thật.
	authorDisplays AuthorDisplayReader
}

// SetAuthorDisplayReader nối cài đặt hiển thị tên của tác giả bài/bình luận (cùng luật bảng xếp hạng).
func (s *DiscussionService) SetAuthorDisplayReader(r AuthorDisplayReader) { s.authorDisplays = r }

// presenterFor: presenter tên tác giả cho người xem trong ctx (WithAuthorViewer), đọc cài đặt của mọi tác giả trong posts
// một lần.
func (s *DiscussionService) presenterFor(ctx context.Context, posts []model.Discussion) (authorPresenter, error) {
	ids := make([]uuid.UUID, 0, len(posts))
	for _, p := range posts {
		ids = append(ids, p.UserID)
	}
	return newAuthorPresenter(ctx, s.authorDisplays, ids)
}

func NewDiscussionService(repo repository.DiscussionRepositoryInterface, enrollmentRepo repository.EnrollmentRepositoryInterface) *DiscussionService {
	return &DiscussionService{repo: repo, enrollmentRepo: enrollmentRepo}
}

// requireEnrolledInLessonCourse (R7): dung CHUNG mot ham cho ca doc (ListPostsByLesson) va ghi
// (CreatePost khi co lesson_id) — GetCourseIDByLessonID tra loi "lesson not found in any course"
// khi lessonID khong ton tai HOAC section chua no da bi xoa mem (cung logic voi
// NoteService.CreateNote), nen mot lan goi nay dong thoi tra loi ca "lesson_id co ton tai/thuoc
// khoa nao khong" lan "user co enroll khoa do khong" — khong can hai buoc rieng.
func (s *DiscussionService) requireEnrolledInLessonCourse(ctx context.Context, userID, lessonID uuid.UUID) error {
	courseID, err := s.enrollmentRepo.GetCourseIDByLessonID(ctx, lessonID)
	if err != nil {
		return ErrDiscussionLessonNotFound
	}
	enrollment, err := s.enrollmentRepo.GetByUserAndCourse(ctx, userID, courseID)
	if err != nil {
		return err
	}
	if enrollment == nil {
		return ErrDiscussionNotEnrolled
	}
	return nil
}

func (s *DiscussionService) CreatePost(ctx context.Context, userID uuid.UUID, req dto.CreateForumPostDTO) (*dto.ForumPostResponseDTO, error) {
	// R7: kiem TRUOC khi sinh slug/tao ban ghi — mot bai hoi dap gan vao lesson_id khong ton tai
	// truoc day roi thang xuong FK constraint cua Postgres, tra ve 500 tho qua err.Error(); mot
	// bai gan vao bai hoc CUA KHOA MA USER CHUA ENROLL truoc day tao duoc binh thuong.
	var lessonID *uuid.UUID
	if req.LessonID != nil && *req.LessonID != "" {
		parsed, err := uuid.Parse(*req.LessonID)
		if err != nil {
			return nil, errors.New("invalid lesson_id")
		}
		if err := s.requireEnrolledInLessonCourse(ctx, userID, parsed); err != nil {
			return nil, err
		}
		lessonID = &parsed
	}

	slug, err := utils.GenerateUniqueSlug(req.Title, func(candidate string) (bool, error) {
		return s.repo.SlugExists(ctx, candidate)
	})
	if err != nil {
		return nil, err
	}

	post := &model.Discussion{
		UserID:   userID,
		Title:    &req.Title,
		Content:  req.Content,
		Category: &req.Category,
		Slug:     &slug,
		LessonID: lessonID,
	}

	if err := s.repo.CreatePost(ctx, post); err != nil {
		return nil, err
	}

	// Reload with user
	created, err := s.repo.GetPostByID(ctx, post.ID)
	if err != nil || created == nil {
		return nil, errors.New("failed to load created post")
	}

	return mapPostToDTO(created, nil, revealAuthor), nil
}

func (s *DiscussionService) GetPostBySlug(ctx context.Context, slug string, userID *uuid.UUID) (*dto.ForumPostDetailResponseDTO, error) {
	post, err := s.repo.GetPostBySlug(ctx, slug)
	if err != nil {
		return nil, err
	}
	// Review QA2 H1: bài đã bị kiểm duyệt ẩn chỉ người kiểm duyệt còn xem được (để duyệt lại trước khi bỏ ẩn).
	if post == nil || (post.IsHidden && !IsModeratorView(ctx)) {
		return nil, errors.New("post not found")
	}

	comments, err := s.repo.GetCommentsByPostID(ctx, post.ID)
	if err != nil {
		return nil, err
	}
	comments = visibleComments(ctx, comments)

	// Gather all IDs for vote lookup
	var userVoteMap map[uuid.UUID]string
	if userID != nil {
		allIDs := []uuid.UUID{post.ID}
		for _, c := range comments {
			allIDs = append(allIDs, c.ID)
		}
		userVoteMap, err = s.getUserVoteMap(ctx, *userID, allIDs)
		if err != nil {
			return nil, err
		}
	}

	present, err := s.presenterFor(ctx, append([]model.Discussion{*post}, comments...))
	if err != nil {
		return nil, err
	}
	postVote := voteFromMap(userVoteMap, post.ID)
	postDTO := mapPostToDTO(post, postVote, present)

	commentDTOs := buildCommentTree(comments, post.ID, userVoteMap, present)

	return &dto.ForumPostDetailResponseDTO{
		ForumPostResponseDTO: *postDTO,
		Comments:             commentDTOs,
	}, nil
}

func (s *DiscussionService) ListPosts(ctx context.Context, category string, page, pageSize int, userID *uuid.UUID) (*dto.ForumPostListResponseDTO, error) {
	if page < 1 {
		page = 1
	}
	pageSize = utils.ClampPageSize(pageSize, 10, 50)

	posts, total, err := s.repo.ListForumPosts(ctx, category, page, pageSize)
	if err != nil {
		return nil, err
	}

	var userVoteMap map[uuid.UUID]string
	if userID != nil && len(posts) > 0 {
		ids := make([]uuid.UUID, len(posts))
		for i, p := range posts {
			ids[i] = p.ID
		}
		userVoteMap, err = s.getUserVoteMap(ctx, *userID, ids)
		if err != nil {
			return nil, err
		}
	}

	present, err := s.presenterFor(ctx, posts)
	if err != nil {
		return nil, err
	}
	postDTOs := make([]dto.ForumPostResponseDTO, len(posts))
	for i, p := range posts {
		vote := voteFromMap(userVoteMap, p.ID)
		postDTOs[i] = *mapPostToDTO(&p, vote, present)
	}

	return &dto.ForumPostListResponseDTO{
		Posts:    postDTOs,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}, nil
}

func (s *DiscussionService) ListPostsByLesson(ctx context.Context, lessonID uuid.UUID, page, pageSize int, userID *uuid.UUID) (*dto.ForumPostListResponseDTO, error) {
	// R7: route nay da qua AuthMiddleware (router/discussion_router.go) nen userID luon co gia
	// tri o request that — kiem tuong minh o day de service TU BAO VE minh, khong phu thuoc vao
	// dung mot middleware dung o dung route (mot test/route khac goi thang service se khong con
	// vo tinh bo qua kiem tra). Truoc ban va nay: bat ky ai da dang nhap deu doc duoc Q&A cua
	// bat ky bai tra phi nao, khong can enroll.
	if userID == nil {
		return nil, ErrDiscussionNotEnrolled
	}
	if err := s.requireEnrolledInLessonCourse(ctx, *userID, lessonID); err != nil {
		return nil, err
	}

	if page < 1 {
		page = 1
	}
	pageSize = utils.ClampPageSize(pageSize, 10, 50)

	posts, total, err := s.repo.ListPostsByLessonID(ctx, lessonID, page, pageSize)
	if err != nil {
		return nil, err
	}

	var userVoteMap map[uuid.UUID]string
	if userID != nil && len(posts) > 0 {
		ids := make([]uuid.UUID, len(posts))
		for i, p := range posts {
			ids[i] = p.ID
		}
		userVoteMap, err = s.getUserVoteMap(ctx, *userID, ids)
		if err != nil {
			return nil, err
		}
	}

	present, err := s.presenterFor(ctx, posts)
	if err != nil {
		return nil, err
	}
	postDTOs := make([]dto.ForumPostResponseDTO, len(posts))
	for i, p := range posts {
		vote := voteFromMap(userVoteMap, p.ID)
		postDTOs[i] = *mapPostToDTO(&p, vote, present)
	}

	return &dto.ForumPostListResponseDTO{
		Posts:    postDTOs,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}, nil
}

func (s *DiscussionService) AddComment(ctx context.Context, postSlug string, userID uuid.UUID, req dto.CreateForumCommentDTO) (*dto.ForumCommentResponseDTO, error) {
	post, err := s.repo.GetPostBySlug(ctx, postSlug)
	if err != nil {
		return nil, err
	}
	// Bài đã ẩn không nhận thêm bình luận (kể cả từ người kiểm duyệt: bỏ ẩn trước rồi mới trả lời).
	if post == nil || post.IsHidden {
		return nil, errors.New("post not found")
	}

	comment := &model.Discussion{
		UserID:   userID,
		Content:  req.Content,
		ParentID: &post.ID,
	}

	if req.ParentID != nil {
		parentID, err := s.validateReplyParent(ctx, post.ID, *req.ParentID)
		if err != nil {
			return nil, err
		}
		comment.ParentID = &parentID
	}

	// Chèn + đếm lại reply_count của bài gốc trong một giao dịch (review L2).
	if err := s.repo.CreateReply(ctx, comment); err != nil {
		return nil, err
	}

	created, err := s.repo.GetPostByID(ctx, comment.ID)
	if err != nil || created == nil {
		return nil, errors.New("failed to load created comment")
	}

	return mapCommentToDTO(created, nil, revealAuthor), nil
}

// validateReplyParent: parent phải còn sống, không bị ẩn và nằm trong cùng chuỗi với bài postID (CreateReply đếm lại theo
// bài gốc của parent, nên parent của bài khác sẽ đẩy trả lời sang bài đó).
func (s *DiscussionService) validateReplyParent(ctx context.Context, postID uuid.UUID, rawParentID string) (uuid.UUID, error) {
	parentID, err := uuid.Parse(rawParentID)
	if err != nil {
		return uuid.Nil, ErrDiscussionInvalidParent
	}
	parent, err := s.repo.GetPostByID(ctx, parentID) // đã xoá mềm thì trả nil
	if err != nil {
		return uuid.Nil, err
	}
	if parent == nil || parent.IsHidden {
		return uuid.Nil, ErrDiscussionInvalidParent
	}
	rootID, err := s.repo.ThreadRootID(ctx, parentID)
	if err != nil {
		return uuid.Nil, err
	}
	if rootID != postID {
		return uuid.Nil, ErrDiscussionInvalidParent
	}
	return parentID, nil
}

func (s *DiscussionService) VoteDiscussion(ctx context.Context, discussionID, userID uuid.UUID, voteType string) error {
	existing, err := s.repo.GetUserVote(ctx, userID, discussionID)
	if err != nil {
		return err
	}

	if existing != nil {
		if existing.VoteType == voteType {
			return errors.New("already voted with same type")
		}
		// Change vote: remove old, add new
		if err := s.repo.DeleteVote(ctx, userID, discussionID); err != nil {
			return err
		}
		delta := 0
		if voteType == "upvote" {
			delta = 1
		} else {
			delta = -1
		}
		if err := s.repo.IncrementUpvoteCount(ctx, discussionID, delta); err != nil {
			return err
		}
	} else {
		delta := 0
		if voteType == "upvote" {
			delta = 1
		} else {
			delta = -1
		}
		if err := s.repo.IncrementUpvoteCount(ctx, discussionID, delta); err != nil {
			return err
		}
	}

	vote := &model.DiscussionVote{
		UserID:       userID,
		DiscussionID: discussionID,
		VoteType:     voteType,
	}
	return s.repo.CreateVote(ctx, vote)
}

func (s *DiscussionService) RemoveVote(ctx context.Context, discussionID, userID uuid.UUID) error {
	existing, err := s.repo.GetUserVote(ctx, userID, discussionID)
	if err != nil {
		return err
	}
	if existing == nil {
		return errors.New("no vote to remove")
	}

	delta := 0
	if existing.VoteType == "upvote" {
		delta = -1
	} else {
		delta = 1
	}

	if err := s.repo.IncrementUpvoteCount(ctx, discussionID, delta); err != nil {
		return err
	}
	return s.repo.DeleteVote(ctx, userID, discussionID)
}

func (s *DiscussionService) DeletePost(ctx context.Context, postID, userID uuid.UUID) error {
	post, err := s.repo.GetPostByID(ctx, postID)
	if err != nil {
		return err
	}
	if post == nil {
		return errors.New("post not found")
	}
	if post.UserID != userID {
		return errors.New("forbidden: not the owner")
	}
	return s.repo.DeletePost(ctx, postID)
}

// --- helpers ---

func (s *DiscussionService) getUserVoteMap(ctx context.Context, userID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	votes, err := s.repo.GetUserVotes(ctx, userID, ids)
	if err != nil {
		return nil, err
	}
	m := make(map[uuid.UUID]string, len(votes))
	for _, v := range votes {
		m[v.DiscussionID] = v.VoteType
	}
	return m, nil
}

func voteFromMap(m map[uuid.UUID]string, id uuid.UUID) *string {
	if m == nil {
		return nil
	}
	if v, ok := m[id]; ok {
		return &v
	}
	return nil
}

// mapPostToDTO: tên/id/avatar tác giả đi qua present (luật hiển thị tên của tác giả theo người xem).
func mapPostToDTO(post *model.Discussion, userVote *string, present authorPresenter) *dto.ForumPostResponseDTO {
	slug := ""
	if post.Slug != nil {
		slug = *post.Slug
	}
	title := ""
	if post.Title != nil {
		title = *post.Title
	}
	category := ""
	if post.Category != nil {
		category = *post.Category
	}

	author := present(post.UserID, post.User)

	return &dto.ForumPostResponseDTO{
		ID:          post.ID,
		Slug:        slug,
		Title:       title,
		Content:     post.Content,
		Category:    category,
		AuthorID:    author.ID,
		AuthorName:  author.Name,
		AvatarURL:   author.Avatar,
		CreatedAt:   post.CreatedAt,
		UpdatedAt:   post.UpdatedAt,
		UpvoteCount: post.UpvoteCount,
		ReplyCount:  post.ReplyCount,
		UserVote:    userVote,
		LessonID:    post.LessonID,
	}
}

func mapCommentToDTO(c *model.Discussion, userVote *string, present authorPresenter) *dto.ForumCommentResponseDTO {
	author := present(c.UserID, c.User)
	return &dto.ForumCommentResponseDTO{
		ID:          c.ID,
		Content:     c.Content,
		AuthorID:    author.ID,
		AuthorName:  author.Name,
		AvatarURL:   author.Avatar,
		CreatedAt:   c.CreatedAt,
		UpvoteCount: c.UpvoteCount,
		UserVote:    userVote,
		Replies:     []dto.ForumCommentResponseDTO{},
	}
}

// maxCommentTreeDepth chặn đệ quy khi dựng cây (dữ liệu lỗi có vòng parent_id). Web cho trả lời tới độ sâu 2.
const maxCommentTreeDepth = 10

// buildCommentTree dựng cây bình luận từ danh sách phẳng (mọi độ sâu) theo parent_id, bắt đầu từ bài gốc.
// Trả lời có cha không nằm trong danh sách (cha bị kiểm duyệt ẩn với người xem thường) bị bỏ cùng nhánh đó, không
// bị đẩy lên thành bình luận gốc. Thứ tự giữ theo danh sách vào (cũ trước).
func buildCommentTree(comments []model.Discussion, postID uuid.UUID, voteMap map[uuid.UUID]string, present authorPresenter) []dto.ForumCommentResponseDTO {
	childMap := map[uuid.UUID][]*model.Discussion{}
	for i := range comments {
		c := &comments[i]
		if c.ParentID == nil {
			continue
		}
		childMap[*c.ParentID] = append(childMap[*c.ParentID], c)
	}

	var attach func(parentID uuid.UUID, depth int) []dto.ForumCommentResponseDTO
	attach = func(parentID uuid.UUID, depth int) []dto.ForumCommentResponseDTO {
		out := []dto.ForumCommentResponseDTO{}
		if depth > maxCommentTreeDepth {
			return out
		}
		for _, c := range childMap[parentID] {
			node := mapCommentToDTO(c, voteFromMap(voteMap, c.ID), present)
			node.Replies = attach(c.ID, depth+1)
			out = append(out, *node)
		}
		return out
	}
	return attach(postID, 1)
}

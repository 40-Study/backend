package service

import "errors"

// Lỗi nghiệp vụ của rời nhóm, quản lý thành viên và duyệt/huỷ yêu cầu xin vào. Handler ánh xạ từng lỗi sang
// một `code` ổn định (group_error_response.go) để client xử lý theo mã. Thông điệp giữ nguyên câu tiếng Anh cũ
// vì web còn khớp theo câu ở những nơi chưa đọc `code` (web/src/lib/error-messages.ts).
var (
	// ErrGroupNotMember: người gọi không phải thành viên ACTIVE của nhóm (rời nhóm, hoặc thao tác cần vai trò).
	ErrGroupNotMember = errors.New("not a member of this group")
	// ErrGroupOwnerCannotLeave: chủ nhóm phải chuyển quyền sở hữu trước khi rời.
	ErrGroupOwnerCannotLeave = errors.New("owner cannot leave the group, transfer ownership first")
	// ErrGroupMemberNotFound: người bị thao tác (đổi vai, gỡ, cấm, bỏ cấm) không có trong nhóm.
	ErrGroupMemberNotFound    = errors.New("member not found")
	ErrGroupOwnerRoleLocked   = errors.New("cannot change owner role")
	ErrGroupCannotRemoveOwner = errors.New("cannot remove the owner")
	ErrGroupCannotBanOwner    = errors.New("cannot ban the owner")
	ErrGroupMemberNotBanned   = errors.New("member is not banned")
	// ErrGroupRequestNotFound / ErrGroupRequestWrongGroup: yêu cầu xin vào không tồn tại hoặc thuộc nhóm khác
	// (cùng một mã cho client, không phân biệt).
	ErrGroupRequestNotFound   = errors.New("request not found")
	ErrGroupRequestWrongGroup = errors.New("request does not belong to this group")
	ErrGroupRequestNotPending = errors.New("request is not pending")
	// ErrGroupNoPendingRequest: huỷ yêu cầu xin vào nhưng người gọi không có yêu cầu nào đang chờ ở nhóm này.
	ErrGroupNoPendingRequest = errors.New("no pending join request")
)

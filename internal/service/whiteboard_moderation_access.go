package service

import (
	"context"
	"errors"

	"github.com/google/uuid"
)

// SetAdminCheck: nguồn "người này là admin hệ thống" (quyền SYSTEM_SETTINGS_MANAGE). Admin được giám sát mọi buổi
// live (Join cấp quyền như giáo viên, kể cả publish data khi bảng khoá), nên REST bảng trắng cũng coi admin là thành
// viên và người quản trị buổi. nil = không ai được coi là admin.
func (s *WhiteboardService) SetAdminCheck(fn func(ctx context.Context, userID uuid.UUID) bool) {
	s.isAdmin = fn
}

func (s *WhiteboardService) callerIsAdmin(ctx context.Context, userID uuid.UUID) bool {
	return s.isAdmin != nil && s.isAdmin(ctx, userID)
}

// ensureBoardMember: thành viên buổi (host/GV lớp/instructor khoá/học sinh lớp) hoặc admin hệ thống.
func (s *WhiteboardService) ensureBoardMember(ctx context.Context, sessionID, userID uuid.UUID) error {
	if s.callerIsAdmin(ctx, userID) {
		return nil
	}
	return s.livestreamSvc.EnsureSessionMember(ctx, sessionID, userID)
}

// canWriteLockedBoard: người được vẽ khi bảng khoá: người quản trị buổi (host/GV lớp/instructor khoá) hoặc admin hệ
// thống. false khi người gọi chỉ là thành viên thường; lỗi hạ tầng (DB, ...) được trả lên, không coi là "không quyền".
func (s *WhiteboardService) canWriteLockedBoard(ctx context.Context, sessionID, userID uuid.UUID) (bool, error) {
	if s.callerIsAdmin(ctx, userID) {
		return true, nil
	}
	err := s.livestreamSvc.EnsureSessionManage(ctx, sessionID, userID)
	switch {
	case err == nil:
		return true, nil
	case IsForbiddenErr(err), errors.Is(err, ErrClassNotFound):
		return false, nil
	default:
		return false, err
	}
}

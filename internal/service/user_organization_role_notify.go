package service

// Thông báo cho người vừa được tổ chức thêm / cấp vai (POST /users/:user_id/org-roles). Bản ghi in-app + realtime/push đi
// qua NotificationService như mọi thông báo khác.
//
// Quy ước:
//   - Người tự gán vai cho chính mình (grantedBy == userID) không nhận thông báo.
//   - Chưa là thành viên đang hoạt động của tổ chức: "Bạn đã được thêm vào tổ chức ... với vai ...".
//   - Đã là thành viên mà được cấp THÊM vai (hoặc kích hoạt lại vai đã gỡ): "Bạn được giao vai ..." (đổi vai trên web = cấp vai mới rồi gỡ vai cũ, nên lời văn không nói "thêm"). Cùng loại
//     org_member_added, data.is_new_member = false.
//   - Thu hồi vai không gửi thông báo.

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// OrgMemberNotifier gửi thông báo cho người vừa được thêm vào tổ chức (NotificationService cài đặt). Tuỳ chọn: nil = bỏ
// qua. Lỗi gửi chỉ được log, không làm hỏng việc gán vai.
type OrgMemberNotifier interface {
	SendNotification(req dto.CreateNotificationDTO) error
}

// SetNotifier nối bộ gửi thông báo org_member_added (xem OrgMemberNotifier).
func (s *UserOrganizationRoleService) SetNotifier(n OrgMemberNotifier) { s.notifier = n }

// orgRoleViLabels: nhãn tiếng Việt của vai mặc định tổ chức (cùng bảng với web lib/role-labels). Vai tự đặt tên giữ nguyên tên.
var orgRoleViLabels = map[string]string{
	repository.OrgOwnerRoleName:      "Chủ tổ chức",
	repository.OrgAdminRoleName:      "Quản trị tổ chức",
	repository.OrgAcademicRoleName:   "Giáo vụ",
	repository.OrgAccountantRoleName: "Kế toán",
	repository.OrgTeacherRoleName:    "Giảng viên",
	repository.OrgStudentRoleName:    "Học viên",
}

func orgRoleViLabel(name string) string {
	if label, ok := orgRoleViLabels[strings.ToUpper(strings.TrimSpace(name))]; ok {
		return label
	}
	return name
}

// wasActiveOrgMember: người nhận đã có vai đang hoạt động trong tổ chức TRƯỚC lần gán này (chọn lời văn thông báo). Gọi
// trước khi ghi; không cần tra khi sẽ không gửi (không có notifier, hoặc tự gán). Lỗi đọc coi như chưa là thành viên.
func (s *UserOrganizationRoleService) wasActiveOrgMember(ctx context.Context, userID, grantedBy, orgID uuid.UUID) bool {
	if s.notifier == nil || userID == grantedBy {
		return false
	}
	current, err := s.repo.FindByUserAndOrganization(ctx, userID, orgID, model.UserOrgRoleStatusActive)
	if err != nil {
		log.Printf("[org-member] đọc vai hiện tại của %s trong tổ chức %s: %v", userID, orgID, err)
		return false
	}
	return len(current) > 0
}

// notifyOrgRolesGranted báo người nhận một thông báo cho cả lần gán (nhiều vai gộp một dòng). Bấm vào: web mở khu tổ chức
// (reference_type organization, reference_id = id tổ chức).
func (s *UserOrganizationRoleService) notifyOrgRolesGranted(org *model.Organization, userID, grantedBy uuid.UUID, roleNames []string, wasMember bool) {
	if s.notifier == nil || org == nil || userID == grantedBy || len(roleNames) == 0 {
		return
	}
	labels := make([]string, len(roleNames))
	for i, name := range roleNames {
		labels[i] = orgRoleViLabel(name)
	}
	roles := strings.Join(labels, ", ")
	title := "Bạn đã được thêm vào tổ chức"
	content := fmt.Sprintf("Bạn đã được thêm vào tổ chức \"%s\" với vai %s.", org.Name, roles)
	if wasMember {
		title = "Vai trò trong tổ chức đã thay đổi"
		content = fmt.Sprintf("Bạn được giao vai %s trong tổ chức \"%s\".", roles, org.Name)
	}
	refType, refID := "organization", org.ID
	err := s.notifier.SendNotification(dto.CreateNotificationDTO{
		Title:            title,
		Content:          content,
		NotificationType: model.NotificationTypeOrgMemberAdded,
		ReferenceType:    &refType,
		ReferenceID:      &refID,
		UserIDs:          []uuid.UUID{userID},
		Data: mustJSON(map[string]any{
			"organization_id": org.ID, "organization_name": org.Name, "role_names": roleNames, "is_new_member": !wasMember,
		}),
	})
	if err != nil {
		log.Printf("[org-member] gửi thông báo %s (tổ chức %s, người nhận %s): %v", model.NotificationTypeOrgMemberAdded, org.ID, userID, err)
	}
}

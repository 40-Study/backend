package model

import "testing"

// GD0: vai tổ chức mới chọn làm active_role được (không trùng tên vai hệ thống), khác ORG_OWNER ở chỗ không cần ngoại lệ.
func TestOrgWorkingRoleNamesUsableAsActiveRole(t *testing.T) {
	for _, name := range []string{"ORG_ADMIN", "ORG_ACADEMIC", "ORG_ACCOUNTANT"} {
		if OrgRoleNameReserved(name) || OrgRoleNameBlockedForToken(name) {
			t.Errorf("%s không được bị chặn làm active_role", name)
		}
	}
}

package service

import "study.com/v1/internal/apperr"

const (
	permOrgContractsView   = "ORG_CONTRACTS_VIEW"
	permOrgContractsManage = "ORG_CONTRACTS_MANAGE"
)

// Tập quyền any-of của hợp đồng: ghi ngụ ý đọc.
var (
	orgContractReadPerms  = []string{permOrgContractsView, permOrgContractsManage}
	orgContractWritePerms = []string{permOrgContractsManage}
)

// OrgContractExpiringDays: hợp đồng còn từ hôm nay tới chừng này ngày là "sắp hết hạn".
const OrgContractExpiringDays = 30

// Mã lỗi ổn định của hợp đồng nhân sự.
var (
	ErrOrgContractNotFound   = apperr.NotFound("Không tìm thấy hợp đồng.")
	ErrOrgContractTerminated = apperr.ConflictCode("ORG_CONTRACT_TERMINATED", "Hợp đồng đã chấm dứt nên không sửa được.")
	ErrOrgContractNoFile     = apperr.NotFound("Hợp đồng chưa có tệp đính kèm.")
	ErrOrgStaffHasContact    = apperr.ConflictCode("ORG_STAFF_HAS_CONTRACTS", "Hồ sơ còn hợp đồng nên không xoá được. Hãy xoá hợp đồng trước hoặc chuyển trạng thái sang ngừng hoạt động.")
)

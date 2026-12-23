package service

// Phạm vi (scope) của token MCP. Một token chỉ dùng được những tool mà (1) vai trò gắn với token được gọi theo hợp đồng
// tool nền tảng (aiPlatformTools[].roles), VÀ (2) phạm vi tương ứng có trong token. Sau đó service nghiệp vụ vẫn kiểm
// quyền thật như trên web (con đã liên kết + con cho phép xem, đã ghi danh, lớp mình phụ trách...). Token không bao giờ
// vượt quá quyền của chính người dùng: phạm vi chỉ THU HẸP. Phạm vi ":read" chỉ đọc; phạm vi ghi (Write=true) mở các tool
// thao tác (mcp_write_tools.go), luôn qua hai bước chuẩn bị -> người dùng đồng ý -> confirm_action.

// Vai trò được tạo token MCP. ADMIN và vai trò tổ chức không được: tài khoản quản trị có quyền rộng, không cho mang ra
// ngoài qua một token dài hạn.
var MCPTokenRoles = []string{"STUDENT", "PARENT", "TEACHER"}

const (
	MCPScopeCourses  = "courses:read"
	MCPScopeLearning = "learning:read"
	MCPScopeChildren = "children:read"
	MCPScopeTuition  = "tuition:read"
	MCPScopeTeaching = "teaching:read"
	MCPScopeFinance  = "finance:read"

	MCPScopeMessages      = "messages:send"
	MCPScopeCalendar      = "calendar:write"
	MCPScopeChildrenWrite = "children:write"
	MCPScopeTeachingWrite = "teaching:write"
	MCPScopeScheduleWrite = "schedule:write"
)

// MCPScopeInfo: mô tả một phạm vi cho trang tạo token (nhãn và giải thích tiếng Việt, danh sách tool theo vai trò).
type MCPScopeInfo struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Description string   `json:"description"`
	Tools       []string `json:"tools"`
	Sensitive   bool     `json:"sensitive"` // dữ liệu tiền bạc/điểm của người khác: trang tạo token không chọn sẵn
	Write       bool     `json:"write"`     // cho agent thao tác thay người dùng (luôn cần xác nhận từng lần); không chọn sẵn
}

var mcpScopeText = map[string]struct {
	label, desc      string
	sensitive, write bool
}{
	MCPScopeCourses:       {"Khoá học công khai", "Tìm khoá học, xem thông tin công khai của khoá và hồ sơ giáo viên.", false, false},
	MCPScopeLearning:      {"Việc học của tôi", "Lịch học, bài học gần đây, bài tập, điểm số và nội dung bài học đã ghi danh.", false, false},
	MCPScopeChildren:      {"Việc học của con", "Danh sách con đã liên kết, lịch học, tiến độ, điểm, chuyên cần, bài tập (theo quyền con đã cho phép).", false, false},
	MCPScopeTuition:       {"Học phí", "Các khoản học phí chưa thanh toán và đã thanh toán gần đây.", true, false},
	MCPScopeTeaching:      {"Lớp tôi dạy", "Lịch dạy, lớp phụ trách, học sinh và tiến độ, bài tập, buổi học, đơn xin nghỉ, cuộc thi, số liệu buổi học, tìm buổi live, lời giảng gần đây, soạn bản nháp bài tập cho buổi live, chat, người trong phòng, câu hỏi nhanh và mức tập trung của buổi live, danh bạ lớp.", false, false},
	MCPScopeFinance:       {"Ví và doanh thu", "Số dư ví, giao dịch gần đây, phí sàn và doanh thu theo khoá.", true, false},
	MCPScopeMessages:      {"Gửi tin nhắn", "Gửi tin nhắn thay bạn cho người bạn được phép nhắn trên web (con, giáo viên của con/của bạn, học sinh và phụ huynh lớp bạn dạy).", true, true},
	MCPScopeCalendar:      {"Thêm lịch cá nhân", "Thêm sự kiện vào lịch cá nhân của bạn.", false, true},
	MCPScopeChildrenWrite: {"Nhắn về đánh giá buổi học của con", "Gửi lời nhắn cho giảng viên kèm phiếu đánh giá buổi học của con.", true, true},
	MCPScopeTeachingWrite: {"Quản lý lớp dạy", "Duyệt hoặc từ chối đơn xin nghỉ của học sinh, dời hạn nộp bài tập, soạn và giao bài tập trong buổi livestream.", true, true},
	MCPScopeScheduleWrite: {"Sửa lịch dạy", "Thêm, dời, huỷ buổi học của lớp bạn dạy và gửi đơn xin nghỉ buổi dạy.", true, true},
}

// mcpToolScopes: vai trò -> tool -> phạm vi cần có. Tool không có ở đây thì KHÔNG mở qua MCP cho vai trò đó.
var mcpToolScopes = map[string]map[string]string{
	"STUDENT": {
		"search_courses": MCPScopeCourses, "get_course_overview": MCPScopeCourses, "get_teacher_profile": MCPScopeCourses,
		"get_my_schedule": MCPScopeLearning, "get_my_recent_learning": MCPScopeLearning, "get_my_assignments": MCPScopeLearning,
		"get_my_grades": MCPScopeLearning, "get_lesson_content": MCPScopeLearning,
		"get_my_tuition": MCPScopeTuition,
		"send_message":   MCPScopeMessages, "create_personal_event": MCPScopeCalendar,
	},
	"PARENT": {
		"search_courses": MCPScopeCourses, "get_course_overview": MCPScopeCourses, "get_teacher_profile": MCPScopeCourses,
		"list_my_children": MCPScopeChildren, "get_child_overview": MCPScopeChildren, "get_child_schedule": MCPScopeChildren,
		"get_child_recent_learning": MCPScopeChildren, "get_child_grades": MCPScopeChildren, "get_child_attendance": MCPScopeChildren,
		"get_child_assignments": MCPScopeChildren,
		"get_child_tuition":     MCPScopeTuition,
		"send_message":          MCPScopeMessages, "create_personal_event": MCPScopeCalendar, "add_evaluation_note": MCPScopeChildrenWrite,
	},
	"TEACHER": {
		"search_courses": MCPScopeCourses, "get_course_overview": MCPScopeCourses, "get_teacher_profile": MCPScopeCourses,
		"get_my_schedule": MCPScopeTeaching, "get_my_classes": MCPScopeTeaching, "get_class_insights": MCPScopeTeaching,
		"get_class_students": MCPScopeTeaching, "get_teacher_assignments": MCPScopeTeaching, "get_class_sessions": MCPScopeTeaching,
		"get_absence_requests": MCPScopeTeaching, "get_my_contests": MCPScopeTeaching, "get_teacher_analytics": MCPScopeTeaching,
		"get_lesson_content": MCPScopeTeaching, "get_my_contacts": MCPScopeTeaching,
		"get_livestream_chat": MCPScopeTeaching, "get_livestream_room_overview": MCPScopeTeaching, "get_my_livestream_sessions": MCPScopeTeaching,
		"get_my_wallet": MCPScopeFinance, "get_my_course_stats": MCPScopeFinance,
		"send_message": MCPScopeMessages, "create_personal_event": MCPScopeCalendar,
		"review_absence_request": MCPScopeTeachingWrite, "extend_assignment_deadline": MCPScopeTeachingWrite,
		"create_class_session": MCPScopeScheduleWrite, "reschedule_class_session": MCPScopeScheduleWrite,
		"cancel_class_session": MCPScopeScheduleWrite, "create_leave_request": MCPScopeScheduleWrite,
	},
}

// mcpScopeOrder: thứ tự hiển thị cố định.
var mcpScopeOrder = []string{MCPScopeCourses, MCPScopeLearning, MCPScopeChildren, MCPScopeTeaching, MCPScopeTuition, MCPScopeFinance,
	MCPScopeMessages, MCPScopeCalendar, MCPScopeChildrenWrite, MCPScopeTeachingWrite, MCPScopeScheduleWrite}

// MCPRoleAllowed: vai trò có được tạo token MCP không.
func MCPRoleAllowed(role string) bool {
	_, ok := mcpToolScopes[role]
	return ok
}

// MCPScopesForRole: các phạm vi vai trò được chọn, kèm danh sách tool (sắp xếp) của từng phạm vi.
func MCPScopesForRole(role string) []MCPScopeInfo {
	tools := mcpToolScopes[role]
	out := make([]MCPScopeInfo, 0, len(mcpScopeOrder))
	for _, id := range mcpScopeOrder {
		var names []string
		for _, name := range mcpToolNamesSorted() {
			if tools[name] == id {
				names = append(names, name)
			}
		}
		if len(names) == 0 {
			continue
		}
		t := mcpScopeText[id]
		out = append(out, MCPScopeInfo{ID: id, Label: t.label, Description: t.desc, Tools: names, Sensitive: t.sensitive, Write: t.write})
	}
	return out
}

// mcpToolScope: phạm vi cần để vai trò gọi tool; "" = tool không mở qua MCP cho vai trò này.
func mcpToolScope(role, tool string) string {
	return mcpToolScopes[role][tool]
}

// normalizeMCPScopes lọc trùng, bỏ phạm vi rỗng, và từ chối phạm vi không thuộc vai trò. Trả theo thứ tự hiển thị.
func normalizeMCPScopes(role string, requested []string) ([]string, bool) {
	allowed := map[string]bool{}
	for _, s := range MCPScopesForRole(role) {
		allowed[s.ID] = true
	}
	want := map[string]bool{}
	for _, s := range requested {
		if !allowed[s] {
			return nil, false
		}
		want[s] = true
	}
	out := make([]string, 0, len(want))
	for _, id := range mcpScopeOrder {
		if want[id] {
			out = append(out, id)
		}
	}
	return out, len(out) > 0
}

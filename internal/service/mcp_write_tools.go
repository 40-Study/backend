package service

import "strings"

// Tool thao tác (ghi) qua MCP. Mỗi tool chỉ CHUẨN BỊ: kiểm quyền và dựng lại thao tác bằng đúng bộ kiểm của thẻ hành động
// trợ lý AI trên web (validateAction), lưu bản nháp có hạn và trả bản xem trước + confirmation_id. Chỉ confirm_action mới
// thực hiện, và chỉ sau khi người dùng đồng ý. Bảng vai trò -> tool -> phạm vi nằm ở mcpToolScopes (mcp_scopes.go).

const mcpConfirmTool = "confirm_action"

// mcpWriteTool: cách đổi tham số MCP sang (kind, target, text, payload) của bộ kiểm thẻ hành động.
type mcpWriteTool struct {
	// kinds thử lần lượt theo vai trò (gửi tin: phụ huynh -> con hoặc giảng viên...); thẻ hợp lệ đầu tiên được dùng.
	kinds    func(role string, args aiToolArgs) []string
	targetOf string   // tên tham số chứa mã đối tượng ("" = không có đích)
	textOf   string   // tên tham số là nội dung gửi kèm
	payload  []string // tham số chuyển nguyên vào payload
	hint     string   // gợi ý khi không chuẩn bị được (lỗi quyền/tham số)
}

func mcpKinds(kinds ...string) func(string, aiToolArgs) []string {
	return func(string, aiToolArgs) []string { return kinds }
}

var mcpWriteTools = map[string]mcpWriteTool{
	"send_message": {
		kinds: func(role string, _ aiToolArgs) []string {
			return map[string][]string{
				"PARENT":  {"message_child", "message_teacher"},
				"STUDENT": {"message_teacher"},
				"TEACHER": {aiActionMessageStudent, aiActionMessageParent},
			}[role]
		},
		targetOf: "recipient_id", textOf: "text",
		hint: "Chỉ nhắn được cho người bạn được phép nhắn trên web: phụ huynh -> con đã liên kết hoặc giảng viên đang dạy con; học sinh -> giảng viên đang dạy mình; giảng viên -> học sinh và phụ huynh của lớp mình dạy. recipient_id lấy từ list_my_children, get_my_schedule/get_my_classes (teacher_id), get_my_contacts.",
	},
	"create_personal_event": {
		kinds: mcpKinds(aiActionPersonalEvent), payload: []string{"title", "start_at", "end_at", "note"},
		hint: "Cần title và start_at ở tương lai (ISO-8601, thiếu múi giờ = giờ Việt Nam); end_at (nếu có) phải sau start_at.",
	},
	"add_evaluation_note": {
		kinds: mcpKinds(aiActionEvaluationNote), targetOf: "evaluation_id", textOf: "note", payload: []string{"child_id"},
		hint: "Cần child_id của con đã liên kết (có quyền xem tiến độ) và evaluation_id thuộc đúng con đó (lấy từ get_child_recent_learning).",
	},
	"review_absence_request": {
		kinds: func(_ string, args aiToolArgs) []string {
			switch strings.ToLower(args.str("decision")) {
			case "approve":
				return []string{aiActionApproveAbsence}
			case "reject":
				if args.str("note") == "" { // từ chối phải có lý do (luật của AbsenceRequestService.Review)
					return nil
				}
				return []string{aiActionRejectAbsence}
			}
			return nil
		},
		targetOf: "request_id", textOf: "note",
		hint: "Cần request_id của đơn đang chờ duyệt thuộc lớp bạn dạy (lấy từ get_absence_requests) và decision là approve hoặc reject; từ chối thì phải có note (lý do).",
	},
	"extend_assignment_deadline": {
		kinds: mcpKinds(aiActionExtendDeadline), targetOf: "assignment_id", payload: []string{"due_at"},
		hint: "Cần assignment_id của bài bạn quản lý (get_teacher_assignments) và due_at ở tương lai, sau hạn hiện tại.",
	},
	"create_class_session": {
		kinds: mcpKinds(aiActionCreateSession), targetOf: "class_id", payload: []string{"start_at", "end_at", "topic"},
		hint: "Cần class_id của lớp bạn được sửa lịch (get_my_classes), start_at ở tương lai, end_at cùng ngày, sau start_at, không quá 12 giờ.",
	},
	"reschedule_class_session": {
		kinds: mcpKinds(aiActionRescheduleSession), targetOf: "session_id", payload: []string{"start_at", "end_at"},
		hint: "Cần session_id của buổi chưa bắt đầu thuộc lớp bạn được sửa lịch (get_class_sessions) và khung giờ mới ở tương lai, trong một ngày.",
	},
	"cancel_class_session": {
		kinds: mcpKinds(aiActionCancelSession), targetOf: "session_id", payload: []string{"reason"},
		hint: "Cần session_id của buổi chưa bắt đầu thuộc lớp bạn được sửa lịch (get_class_sessions).",
	},
	"create_leave_request": {
		kinds: mcpKinds(aiActionCreateLeave), targetOf: "session_id", payload: []string{"reason"},
		hint: "Cần session_id của buổi bạn dạy (hoặc dạy thay) chưa kết thúc và reason không rỗng.",
	},
}

// mcpWriteSchemaNote: câu chung ở cuối mô tả mọi tool chuẩn bị thao tác.
const mcpWriteSchemaNote = " CHƯA thực hiện gì: trả bản xem trước và confirmation_id. Đọc lại bản xem trước cho người dùng, chỉ khi họ đồng ý rõ ràng mới gọi confirm_action."

var (
	mcpStartAt = mcpStr("Bắt đầu, ISO-8601 (vd 2026-12-20T19:00; thiếu múi giờ = giờ Việt Nam)", 40)
	mcpEndAt   = mcpStr("Kết thúc, ISO-8601, cùng ngày với start_at", 40)
	mcpSession = mcpStr("Mã buổi học (session_id trong get_class_sessions)", 64)
)

func init() {
	writeDefs := map[string]mcpToolDef{
		"send_message": {"Gửi tin nhắn", "Chuẩn bị gửi một tin nhắn trực tiếp thay người dùng." + mcpWriteSchemaNote,
			map[string]map[string]interface{}{
				"recipient_id": mcpStr("Mã người nhận (child_id, teacher_id, student_id, user_id của phụ huynh)", 64),
				"text":         mcpStr("Nội dung tin nhắn, đúng lời người dùng muốn gửi", aiActionTextMaxRune),
			}, []string{"recipient_id", "text"}},
		"create_personal_event": {"Thêm lịch cá nhân", "Chuẩn bị thêm một sự kiện vào lịch cá nhân của người dùng." + mcpWriteSchemaNote,
			map[string]map[string]interface{}{
				"title": mcpStr("Tên sự kiện", aiEventTitleMax), "start_at": mcpStartAt,
				"end_at": mcpStr("Kết thúc, ISO-8601 (bỏ trống = 1 giờ sau start_at)", 40), "note": mcpStr("Ghi chú", aiEventNoteMax),
			}, []string{"title", "start_at"}},
		"add_evaluation_note": {"Nhắn giảng viên về đánh giá buổi học", "Chuẩn bị gửi lời nhắn của phụ huynh cho giảng viên kèm một phiếu đánh giá buổi học của con." + mcpWriteSchemaNote,
			map[string]map[string]interface{}{
				"child_id": mcpChildID, "evaluation_id": mcpStr("Mã phiếu đánh giá (evaluation_id trong get_child_recent_learning)", 64),
				"note": mcpStr("Lời nhắn", aiEvaluationNoteMaxRunes),
			}, []string{"child_id", "evaluation_id", "note"}},
		"review_absence_request": {"Duyệt đơn xin nghỉ", "Chuẩn bị duyệt hoặc từ chối một đơn xin nghỉ đang chờ của học sinh lớp mình dạy." + mcpWriteSchemaNote,
			map[string]map[string]interface{}{
				"request_id": mcpStr("Mã đơn (request_id trong get_absence_requests)", 64),
				"decision":   map[string]interface{}{"type": "string", "enum": []string{"approve", "reject"}, "description": "approve: duyệt, reject: từ chối"},
				"note":       mcpStr("Ghi chú gửi kèm quyết định; bắt buộc khi từ chối", aiActionTextMaxRune),
			}, []string{"request_id", "decision"}},
		"extend_assignment_deadline": {"Dời hạn nộp bài", "Chuẩn bị dời hạn nộp của cả bài tập sang thời điểm muộn hơn." + mcpWriteSchemaNote,
			map[string]map[string]interface{}{
				"assignment_id": mcpStr("Mã bài tập (assignment_id trong get_teacher_assignments)", 64),
				"due_at":        mcpStr("Hạn mới, ISO-8601, sau hạn hiện tại", 40),
			}, []string{"assignment_id", "due_at"}},
		"create_class_session": {"Thêm buổi học", "Chuẩn bị thêm một buổi học cho lớp mình được sửa lịch." + mcpWriteSchemaNote,
			map[string]map[string]interface{}{"class_id": mcpClassID, "start_at": mcpStartAt, "end_at": mcpEndAt, "topic": mcpStr("Chủ đề buổi học (tuỳ chọn)", aiSessionTopicMax)},
			[]string{"class_id", "start_at", "end_at"}},
		"reschedule_class_session": {"Dời buổi học", "Chuẩn bị dời một buổi học chưa bắt đầu sang khung giờ khác." + mcpWriteSchemaNote,
			map[string]map[string]interface{}{"session_id": mcpSession, "start_at": mcpStartAt, "end_at": mcpEndAt},
			[]string{"session_id", "start_at", "end_at"}},
		"cancel_class_session": {"Huỷ buổi học", "Chuẩn bị huỷ một buổi học chưa bắt đầu." + mcpWriteSchemaNote,
			map[string]map[string]interface{}{"session_id": mcpSession, "reason": mcpStr("Lý do huỷ (tuỳ chọn)", aiSessionReasonMax)},
			[]string{"session_id"}},
		"create_leave_request": {"Xin nghỉ buổi dạy", "Chuẩn bị gửi đơn xin nghỉ một buổi mình dạy. Lớp tổ chức: đơn chờ tổ chức duyệt. Lớp cá nhân: đơn được duyệt ngay và buổi có thể bị huỷ ngay (bài dồn sang buổi sau, học viên và phụ huynh được báo). Nói rõ điều này khi đọc bản xem trước cho người dùng." + mcpWriteSchemaNote,
			map[string]map[string]interface{}{"session_id": mcpSession, "reason": mcpStr("Lý do xin nghỉ", aiLeaveReasonMaxRune)},
			[]string{"session_id", "reason"}},
		mcpConfirmTool: {"Xác nhận thao tác", "Thực hiện một thao tác đã chuẩn bị. CHỈ gọi sau khi người dùng đã xem bản xem trước và đồng ý rõ ràng trong cuộc trò chuyện; không tự xác nhận thay họ. Mỗi confirmation_id dùng được một lần, hết hạn sau 10 phút.",
			map[string]map[string]interface{}{"confirmation_id": mcpStr("confirmation_id do tool chuẩn bị trả về", 80)},
			[]string{"confirmation_id"}},
	}
	for name, def := range writeDefs {
		mcpToolDefs[name] = def
	}
}

func mcpIsWriteTool(name string) bool {
	_, ok := mcpWriteTools[name]
	return ok || name == mcpConfirmTool
}

// mcpWriteScopes: các phạm vi ghi mà token có (confirm_action hiện khi có ít nhất một).
func mcpHasWriteScope(p *MCPPrincipal) bool {
	for _, s := range p.Scopes {
		if mcpScopeText[s].write {
			return true
		}
	}
	return false
}

var mcpWriteAnnotations = map[string]interface{}{
	"readOnlyHint": false, "destructiveHint": false, "idempotentHint": false, "openWorldHint": false,
}

var mcpConfirmAnnotations = map[string]interface{}{
	"readOnlyHint": false, "destructiveHint": true, "idempotentHint": false, "openWorldHint": false,
}

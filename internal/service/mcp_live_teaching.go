package service

// MCP cho giảng viên đang dạy live: đọc ngữ cảnh buổi, soạn bản nháp bài tập (chạy thử lời giải mẫu trên máy chấm),
// rồi chuẩn bị "Giao bài" (create_live_assignment) — chỉ confirm_action mới tạo và công bố bài cho học sinh.

func mcpArr(desc string, maxItems int, item map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{"type": "array", "description": desc, "maxItems": maxItems, "items": item}
}

func mcpObj(props map[string]interface{}, required ...string) map[string]interface{} {
	o := map[string]interface{}{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		o["required"] = required
	}
	return o
}

var mcpDraftLiveAssignmentProps = map[string]map[string]interface{}{
	"session_id":       mcpLiveSessionID,
	"kind":             mcpEnum("code: bài lập trình chấm bằng test; multiple_choice: trắc nghiệm 4 đáp án; essay: tự luận", "code", LiveDraftKindCode, LiveDraftKindMC, LiveDraftKindEssay),
	"title":            mcpStr("Tiêu đề bài (3-200 ký tự)", 200),
	"description":      mcpStr("Đề bài (bài code: nêu rõ định dạng input/output và ví dụ; tự luận: câu hỏi)", liveDraftMaxStatement),
	"difficulty":       mcpEnum("Độ khó", "medium", "easy", "medium", "hard"),
	"duration_minutes": mcpInt("Thời gian làm bài tính từ lúc giao (phút)", 15, 5, 240),
	"languages":        mcpArr("Ngôn ngữ cho phép (bài code)", 5, map[string]interface{}{"type": "string", "enum": []string{"python", "cpp", "c", "java", "javascript", "go"}}),
	"starter_code":     mcpStr("Code khởi đầu cho học sinh (tuỳ chọn)", liveDraftMaxStarterCode),
	"time_limit_ms":    mcpInt("Giới hạn thời gian mỗi test (ms)", 2000, 100, 10000),
	"memory_limit_mb":  mcpInt("Giới hạn bộ nhớ (MB)", 256, 64, 256),
	"test_cases": mcpArr("Test stdin/stdout (bài code), 1-20, ít nhất một test không ẩn", liveDraftMaxTests, mcpObj(map[string]interface{}{
		"input": mcpStr("stdin", liveDraftMaxFieldRunes), "expected_output": mcpStr("stdout đúng", liveDraftMaxFieldRunes),
		"is_hidden": map[string]interface{}{"type": "boolean", "description": "true = học sinh không thấy test này"},
	}, "input", "expected_output")),
	"reference_solution": mcpObj(map[string]interface{}{
		"language":    map[string]interface{}{"type": "string", "enum": []string{"python", "cpp", "c", "java", "javascript", "go"}},
		"source_code": mcpStr("Lời giải mẫu đọc stdin, in stdout; được chạy trên mọi test rồi bỏ đi, không lưu", liveDraftMaxSolution),
	}, "language", "source_code"),
	"questions": mcpArr("Câu hỏi (bài trắc nghiệm), 1-20", liveDraftMaxQuestions, mcpObj(map[string]interface{}{
		"question":      mcpStr("Nội dung câu hỏi", liveDraftMaxFieldRunes),
		"answers":       map[string]interface{}{"type": "array", "minItems": 4, "maxItems": 4, "items": map[string]interface{}{"type": "string", "maxLength": 500}},
		"correct_index": map[string]interface{}{"type": "integer", "minimum": 0, "maximum": 3},
	}, "question", "answers", "correct_index")),
	"min_words": mcpInt("Số từ tối thiểu (tự luận, 0 = không giới hạn)", 0, 0, 5000),
	"max_words": mcpInt("Số từ tối đa (tự luận, 0 = không giới hạn)", 0, 0, 5000),
}

func init() {
	mcpToolDefs["get_live_session_context"] = mcpToolDef{"Ngữ cảnh buổi live", "Lời giảng ~5 phút gần nhất (khi giảng viên bật AI chép lời), các chương đã tóm tắt và bài tập đã giao của một buổi livestream bạn quản trị.",
		map[string]map[string]interface{}{"session_id": mcpLiveSessionID}, []string{"session_id"}}
	mcpToolDefs["draft_live_assignment"] = mcpToolDef{"Soạn bài tập cho buổi live", "Soạn bản nháp bài tập (code có test, trắc nghiệm, tự luận) cho buổi livestream bạn quản trị. Bài code nên kèm reference_solution: máy chấm chạy nó trên mọi test; lệch thì không lưu và trả mismatches để sửa. CHƯA giao cho học sinh: trả draft_id để gọi create_live_assignment.",
		mcpDraftLiveAssignmentProps, []string{"session_id", "kind", "title"}}
	mcpToolDefs[aiActionCreateLiveAssignment] = mcpToolDef{"Giao bài tập trong buổi live", "Chuẩn bị giao một bản nháp (draft_id từ draft_live_assignment) cho cả lớp trong buổi live: tạo bài, nhập test và công bố ngay." + mcpWriteSchemaNote,
		map[string]map[string]interface{}{"draft_id": mcpStr("draft_id do draft_live_assignment trả về (hết hạn sau 30 phút)", 64)}, []string{"draft_id"}}
	mcpWriteTools[aiActionCreateLiveAssignment] = mcpWriteTool{kinds: mcpKinds(aiActionCreateLiveAssignment), targetOf: "draft_id",
		hint: "Cần draft_id còn hạn do chính bạn soạn bằng draft_live_assignment, cho buổi livestream bạn quản trị."}
	teacher := mcpToolScopes["TEACHER"]
	teacher["get_live_session_context"] = MCPScopeTeaching
	teacher["draft_live_assignment"] = MCPScopeTeaching // chỉ lưu bản nháp, không đổi gì trong lớp
	teacher[aiActionCreateLiveAssignment] = MCPScopeTeachingWrite
}

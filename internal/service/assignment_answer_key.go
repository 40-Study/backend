package service

import (
	"encoding/json"
	"strings"
)

// Bài trắc nghiệm của phòng live (web ExercisePanel) lưu cả đề lẫn ĐÁP ÁN trong assignment.starter_code dạng JSON
// {type:"multiple_choice", questions:[{question, answers, correctIndex}]} (định dạng cũ: {answers, correctIndex} ở gốc).
// Trước đây starter_code được trả nguyên cho mọi người xem được bài (sandbox, chi tiết, danh sách) nên học viên đọc
// được correctIndex trước khi làm. Chấm điểm (processMultipleChoiceSubmission) đọc bản ĐẦY ĐỦ từ DB qua
// AssignmentService.GetByID; chỉ BẢN TRẢ VỀ cho người không quản lý được bài mới bị gỡ đáp án.
//
// Chưa có luật "hiện đáp án sau khi nộp" cho assignment (khác quiz có show_correct_answers) nên đáp án giữ kín cả sau
// khi học viên nộp; bài nộp vẫn trả điểm và số câu đúng.

// answerKeyFields: khoá mang đáp án/lời giải. So bằng strings.EqualFold (gập chữ Unicode như encoding/json khi khớp
// tên trường), vì grader (processMultipleChoiceSubmission) đọc JSON KHÔNG phân biệt hoa thường: {"Questions":[{
// "CorrectIndex":1}]} vẫn được chấm, nên cũng phải bị gỡ. "answers" (danh sách phương án) KHÔNG thuộc nhóm này —
// học viên cần nó để làm bài.
var answerKeyFields = []string{
	"correctIndex", "correct_index", "correctIndexes", "correct_indexes", "correctIndices", "correct_indices",
	"correctAnswer", "correct_answer", "correctAnswers", "correct_answers", "answer", "isCorrect", "is_correct",
	"explanation", "explanations", "solution",
}

func isAnswerKeyField(key string) bool {
	for _, f := range answerKeyFields {
		if strings.EqualFold(key, f) {
			return true
		}
	}
	return false
}

// isMultipleChoiceConfig nhận diện cấu hình trắc nghiệm: type multiple_choice, hoặc có mảng questions, hoặc định dạng
// cũ có correctIndex ở gốc — mọi tên khoá so không phân biệt hoa thường (cùng cách grader đọc). JSON khác (vd cấu
// hình bài code dạng object) không bị đụng tới.
func isMultipleChoiceConfig(cfg map[string]json.RawMessage) bool {
	for k, raw := range cfg {
		switch {
		case strings.EqualFold(k, "type"):
			var t string
			if json.Unmarshal(raw, &t) == nil && strings.EqualFold(strings.TrimSpace(t), "multiple_choice") {
				return true
			}
		case strings.EqualFold(k, "questions"), strings.EqualFold(k, "correctIndex"), strings.EqualFold(k, "correct_index"):
			return true
		}
	}
	return false
}

// stripAnswerKeys gỡ các khoá đáp án khỏi mọi object lồng trong v (câu hỏi, phương án dạng object). Trả true khi có
// gỡ ít nhất một khoá.
func stripAnswerKeys(v any) bool {
	changed := false
	switch node := v.(type) {
	case map[string]any:
		for k, child := range node {
			if isAnswerKeyField(k) {
				delete(node, k)
				changed = true
				continue
			}
			if stripAnswerKeys(child) {
				changed = true
			}
		}
	case []any:
		for _, child := range node {
			if stripAnswerKeys(child) {
				changed = true
			}
		}
	}
	return changed
}

// RedactAnswerKey trả starter_code đã gỡ đáp án nếu đó là cấu hình trắc nghiệm; starter_code không phải JSON object
// hoặc không phải trắc nghiệm (mã nguồn mẫu) được trả NGUYÊN VẸN. Không có gì để gỡ thì cũng trả nguyên chuỗi gốc.
func RedactAnswerKey(starterCode string) string {
	trimmed := strings.TrimSpace(starterCode)
	if !strings.HasPrefix(trimmed, "{") {
		return starterCode
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal([]byte(trimmed), &probe); err != nil || !isMultipleChoiceConfig(probe) {
		return starterCode
	}
	// UseNumber: giữ nguyên số (không ép float64) khi dựng lại JSON.
	var cfg map[string]any
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(&cfg); err != nil {
		return "" // đã nhận là trắc nghiệm mà không đọc lại được: thất bại đóng, không trả bản có đáp án
	}
	if !stripAnswerKeys(cfg) {
		return starterCode
	}
	out, err := json.Marshal(cfg)
	if err != nil {
		// Không dựng lại được bản đã gỡ thì không trả cấu hình (thất bại đóng), không trả bản có đáp án.
		return ""
	}
	return string(out)
}

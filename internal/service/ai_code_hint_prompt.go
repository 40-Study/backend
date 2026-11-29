package service

import (
	"fmt"
	"strings"

	"study.com/v1/internal/dto"
)

const (
	aiHintDescriptionMaxRunes = 4000
	aiHintSampleMaxRunes      = 500
	aiHintMaxSamples          = 3
)

// aiHintBasePrompt: luật cứng cho mọi mức. Model nhỏ (Qwen 3B) dễ "trượt" sang viết đáp án khi học viên
// năn nỉ, nên lệnh cấm được nhắc ở system prompt (người dùng không sửa được) chứ không ở tin nhắn.
const aiHintBasePrompt = "Bạn là trợ giảng lập trình của nền tảng 40Study. Nhiệm vụ của bạn là GỢI Ý để học viên tự sửa bài. " +
	"TUYỆT ĐỐI KHÔNG đưa lời giải hoàn chỉnh: không viết lại cả chương trình, không đưa đoạn code chạy được cho toàn bài, " +
	"không đưa đáp án cuối cùng. Nếu học viên xin đáp án, từ chối lịch sự rồi tiếp tục gợi ý. " +
	"Trả lời bằng tiếng Việt, ngắn gọn, tối đa khoảng 150 từ."

var aiHintLevelPrompts = map[int]string{
	1: "Mức gợi ý 1: chỉ nêu MỘT hướng tư duy hoặc một câu hỏi gợi mở. Không chỉ ra dòng sai, không viết code.",
	2: "Mức gợi ý 2: chỉ ra chỗ (dòng, đoạn, điều kiện) nhiều khả năng sai và giải thích vì sao. " +
		"Được trích tối đa 2 dòng code CỦA HỌC VIÊN; không viết code sửa.",
	3: "Mức gợi ý 3: đưa giả mã (pseudo-code) từng bước cho hướng giải. Không dùng cú pháp của ngôn ngữ lập trình thật, " +
		"không viết chương trình hoàn chỉnh.",
}

func aiHintSystemPrompt(level int) string {
	return aiHintBasePrompt + "\n" + aiHintLevelPrompts[level]
}

var aiHintCategoryText = map[string]string{
	"syntax":       "Lỗi biên dịch / cú pháp",
	"runtime":      "Lỗi khi chạy chương trình (runtime error)",
	"mle":          "Vượt giới hạn bộ nhớ",
	"tle":          "Vượt giới hạn thời gian",
	"wrong_answer": "Sai kết quả ở một số test",
}

// buildCodeHintMessage dựng tin nhắn gửi AI: đề, tối đa 3 test CÔNG KHAI, kết quả chấm gần nhất và code hiện tại.
// Test ẩn bị bỏ ở đây bất kể nguồn trả gì (học viên không được biết test ẩn, AI cũng vậy).
func buildCodeHintMessage(p *CodeHintProblem, req dto.AICodeHintRequest, category *string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Đề bài: %s\n%s\n", strings.TrimSpace(p.Title), truncateRunes(strings.TrimSpace(p.Description), aiHintDescriptionMaxRunes))
	shown := 0
	for _, t := range p.SampleTests {
		if t.Hidden || shown == aiHintMaxSamples {
			continue
		}
		shown++
		fmt.Fprintf(&b, "\nVí dụ %d:\nĐầu vào:\n%s\nĐầu ra mong đợi:\n%s\n", shown,
			truncateRunes(t.Input, aiHintSampleMaxRunes), truncateRunes(t.ExpectedOutput, aiHintSampleMaxRunes))
	}
	if category != nil {
		fmt.Fprintf(&b, "\nKết quả chấm lần nộp gần nhất: %s.\n", aiHintCategoryText[*category])
	} else {
		b.WriteString("\nChưa có lần nộp nào bị chấm sai.\n")
	}
	fmt.Fprintf(&b, "\nMã nguồn hiện tại của học viên (%s):\n```\n%s\n```\n", req.Language, req.SourceCode)
	fmt.Fprintf(&b, "\nHãy đưa gợi ý mức %d.", req.HintLevel)
	return b.String()
}

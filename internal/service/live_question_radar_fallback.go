package service

// Gom câu hỏi bằng từ khoá khi chưa có AI (hoặc AI lỗi/trả kết quả không hợp lệ). Hoàn toàn tất định: cùng danh sách tin
// nhắn luôn ra cùng chủ đề, cùng thứ tự, không phụ thuộc map iteration hay thời gian.

import (
	"sort"
	"strings"
	"unicode"

	"study.com/v1/internal/utils"
)

// radarGroup: một chủ đề; idx là chỉ số (tăng dần) trong danh sách tin nhắn đưa vào radar.
type radarGroup struct {
	label string
	idx   []int
}

const (
	radarMaxClusters   = 8
	radarOtherLabel    = "Câu hỏi khác"
	radarFallbackMinDF = 2
)

// radarQuestionCues: cụm từ (đã bỏ dấu) cho thấy một tin nhắn là câu hỏi hoặc lời nhờ giải đáp dù không có dấu "?".
var radarQuestionCues = []string{
	"sao", "vi sao", "tai sao", "the nao", "nhu the nao", "nhu nao", "lam sao", "lam the nao", "la gi", "la sao", "bao nhieu",
	"co phai", "o dau", "khi nao", "giai thich", "chua hieu", "khong hieu", "ko hieu", "chua ro", "khong ro", "ko ro", "bi loi",
	"loi gi", "duoc khong", "co duoc", "cho hoi", "cho em hoi", "hoi thay", "hoi co", "nghia la",
}

// radarStopwords: từ đã bỏ dấu không mang chủ đề (xưng hô, hư từ, từ để hỏi); không dùng làm khoá gom nhóm.
var radarStopwords = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`la va co khong ko k a ah ak nha nhe nhi oi em thay anh chi minh toi ban cho hoi vay the nao sao gi
		duoc bi do nay kia de thi ma cua trong cac nhung mot nhieu voi tai vi lam nhu bao o dau khi ai hay roi da dang se cung lai
		nua qua rat hon chua hieu ro giai thich hoac neu giup ve vao ra len xuong cai nay ay thoi luon ne day dc ok`) {
		m[w] = true
	}
	return m
}()

// radarWord: một từ của tin nhắn: dạng hạ chữ thường có dấu (để hiện) và dạng bỏ dấu (để so khớp).
type radarWord struct{ shown, folded string }

func radarWords(text string) []radarWord {
	var out []radarWord
	for _, w := range strings.FieldsFunc(strings.ToLower(radarSanitizeText(text)), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		out = append(out, radarWord{shown: w, folded: utils.FoldVietnamese(w)})
	}
	return out
}

func radarLooksLikeQuestion(text string) bool {
	words := radarWords(text)
	if len(words) == 0 {
		return false
	}
	if strings.ContainsAny(text, "?？") {
		return true
	}
	folded := make([]string, len(words))
	for i, w := range words {
		folded[i] = w.folded
	}
	padded := " " + strings.Join(folded, " ") + " "
	for _, cue := range radarQuestionCues {
		if strings.Contains(padded, " "+cue+" ") {
			return true
		}
	}
	return false
}

// radarTerms: các khoá gom nhóm của một câu hỏi (từ đơn và cặp từ liền kề, đã bỏ stopword) -> dạng hiển thị.
func radarTerms(text string) map[string]string {
	terms := map[string]string{}
	var prev *radarWord
	for _, w := range radarWords(text) {
		w := w
		if radarStopwords[w.folded] || (len([]rune(w.folded)) < 2 && !unicode.IsDigit([]rune(w.folded)[0])) {
			prev = nil
			continue
		}
		terms[w.folded] = w.shown
		if prev != nil {
			terms[prev.folded+" "+w.folded] = prev.shown + " " + w.shown
		}
		prev = &w
	}
	return terms
}

// fallbackRadarGroups gom các câu hỏi theo khoá chung: lần lượt chọn khoá xuất hiện ở nhiều câu hỏi chưa xếp nhất
// (cặp từ được ưu tiên vì cụ thể hơn), gom mọi câu chứa khoá đó thành một chủ đề; phần còn lại vào "Câu hỏi khác".
func fallbackRadarGroups(msgs []radarMessage) []radarGroup {
	type question struct {
		idx   int
		terms map[string]string
	}
	var pending []question
	for i, m := range msgs {
		if radarLooksLikeQuestion(m.Text) {
			pending = append(pending, question{idx: i, terms: radarTerms(m.Text)})
		}
	}
	var groups []radarGroup
	for len(groups) < radarMaxClusters-1 && len(pending) > 0 {
		df, shown := map[string]int{}, map[string]string{}
		for _, q := range pending {
			for term, display := range q.terms {
				df[term]++
				if _, ok := shown[term]; !ok {
					shown[term] = display
				}
			}
		}
		best, bestScore := "", 0
		for term, n := range df {
			score := n
			if strings.Contains(term, " ") {
				score = n * 2
			}
			if n < radarFallbackMinDF {
				continue
			}
			if score > bestScore || (score == bestScore && (len(term) > len(best) || (len(term) == len(best) && term < best))) {
				best, bestScore = term, score
			}
		}
		if best == "" {
			break
		}
		group := radarGroup{label: "Hỏi về “" + shown[best] + "”"}
		rest := pending[:0:0]
		for _, q := range pending {
			if _, ok := q.terms[best]; ok {
				group.idx = append(group.idx, q.idx)
			} else {
				rest = append(rest, q)
			}
		}
		groups, pending = append(groups, group), rest
	}
	if len(pending) > 0 {
		other := radarGroup{label: radarOtherLabel}
		for _, q := range pending {
			other.idx = append(other.idx, q.idx)
		}
		groups = append(groups, other)
	}
	for i := range groups {
		sort.Ints(groups[i].idx)
	}
	return groups
}

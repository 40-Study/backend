package service

import (
	"context"
	"math"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/aiharness"
)

// Xếp hạng ngữ nghĩa (tuỳ chọn) cho search_courses: nhúng câu hỏi và các ứng viên đầu qua harness /v1/embed rồi trộn
// cosine với điểm từ khoá. Harness không có route embedding (503), lỗi mạng hay vector hỏng: trả false và người gọi
// giữ nguyên thứ tự từ khoá, không báo lỗi ra ngoài.

const (
	aiCourseVectorCacheMax = 5000
	aiCourseEmbedTimeout   = 8 * time.Second
	aiSemanticWeight       = 0.65
)

type aiCourseVector struct {
	updatedAt int64
	vec       []float64
}

// aiCourseVectorCache: vector khoá học trong RAM, khoá theo course_id + updated_at (khoá sửa nội dung thì tự nhúng lại).
type aiCourseVectorCache struct {
	mu    sync.RWMutex
	items map[uuid.UUID]aiCourseVector
}

func newAICourseVectorCache() *aiCourseVectorCache {
	return &aiCourseVectorCache{items: map[uuid.UUID]aiCourseVector{}}
}

func (c *aiCourseVectorCache) get(id uuid.UUID, updatedAt time.Time) []float64 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if v, ok := c.items[id]; ok && v.updatedAt == updatedAt.UnixNano() {
		return v.vec
	}
	return nil
}

func (c *aiCourseVectorCache) put(id uuid.UUID, updatedAt time.Time, vec []float64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.items) >= aiCourseVectorCacheMax {
		c.items = map[uuid.UUID]aiCourseVector{} // đầy: bỏ hết, các khoá đang được tìm sẽ tự nạp lại
	}
	c.items[id] = aiCourseVector{updatedAt: updatedAt.UnixNano(), vec: vec}
}

func aiCosine(a, b []float64) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += a[i] * b[i]
		na += a[i] * a[i]
		nb += b[i] * b[i]
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

// semanticRerank xếp lại aiCourseRerankTop ứng viên đầu của rows (đang theo thứ tự từ khoá) và trả true khi đã dùng
// được embedding. rows giữ nguyên khi trả false.
func (s *AIPlatformToolService) semanticRerank(ctx context.Context, query string, rows []aiCourseRow) bool {
	if s.d.Embedder == nil || len(rows) == 0 {
		return false
	}
	embedder := s.d.Embedder()
	if embedder == nil {
		return false
	}
	top := rows[:min(len(rows), aiCourseRerankTop)]
	texts, missing := []string{query}, []int{}
	vectors := make([][]float64, len(top))
	for i := range top {
		if vectors[i] = s.vectors.get(top[i].ID, top[i].UpdatedAt); vectors[i] == nil {
			missing = append(missing, i)
			texts = append(texts, aiClip(top[i].searchText(), 1500))
		}
	}
	ctx, cancel := context.WithTimeout(ctx, aiCourseEmbedTimeout)
	defer cancel()
	embedded, err := embedder.Embed(ctx, texts)
	if err != nil || len(embedded) != len(texts) || len(embedded[0]) == 0 {
		return false
	}
	for n, i := range missing {
		vec := embedded[n+1]
		if len(vec) != len(embedded[0]) {
			return false
		}
		vectors[i] = vec
		s.vectors.put(top[i].ID, top[i].UpdatedAt, vec)
	}
	maxLexical := 0.0
	for i := range top {
		maxLexical = math.Max(maxLexical, top[i].lexical)
	}
	for i := range top {
		if len(vectors[i]) != len(embedded[0]) { // vector cũ trong cache khác số chiều (đổi model nhúng)
			return false
		}
		top[i].semantic = aiCosine(embedded[0], vectors[i])
		lexical := 0.0
		if maxLexical > 0 {
			lexical = top[i].lexical / maxLexical
		}
		top[i].score = aiSemanticWeight*top[i].semantic + (1-aiSemanticWeight)*lexical
	}
	sort.SliceStable(top, func(i, j int) bool { return top[i].score > top[j].score })
	return true
}

// HarnessCourseEmbedder: client embedding của AI harness đang bật; nil khi harness tắt (tìm kiếm dùng từ khoá).
func HarnessCourseEmbedder() aiCourseEmbedder {
	if client := aiharness.Embedder(); client != nil {
		return client
	}
	return nil
}

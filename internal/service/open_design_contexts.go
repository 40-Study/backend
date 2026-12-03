package service

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/uuid"
)

const maxDesignContextLessons = 10

// Keep the old single-source request compatible, deduplicate, and bound database work.
func designContextLessonIDs(input DesignRequest) ([]string, error) {
	if len(input.LessonIDs) > maxDesignContextLessons {
		return nil, ErrDesignInput
	}
	ids := append([]string{}, input.LessonIDs...)
	if input.LessonID != "" {
		ids = append(ids, input.LessonID)
	}
	seen := map[string]bool{}
	result := []string{}
	for _, raw := range ids {
		id, err := uuid.Parse(raw)
		if err != nil || id == uuid.Nil {
			return nil, ErrDesignInput
		}
		normalized := id.String()
		if !seen[normalized] {
			seen[normalized] = true
			result = append(result, normalized)
		}
	}
	if len(result) > maxDesignContextLessons {
		return nil, ErrDesignInput
	}
	return result, nil
}

// Resolve every explicit source through the existing ownership check before any LLM call.
// Add bounded, labelled source text for both the harness and the legacy provider fallback.
func withDesignLessonContexts(ctx context.Context, input DesignRequest, workspace DesignWorkspace, teacher uuid.UUID) (DesignRequest, error) {
	ids, err := designContextLessonIDs(input)
	if err != nil || len(ids) == 0 {
		return input, err
	}
	if workspace == nil || teacher == uuid.Nil {
		return input, ErrDesignLessonNotFound
	}
	var source strings.Builder
	budget := 40000 / len(ids)
	for _, raw := range ids {
		id, _ := uuid.Parse(raw)
		brief, err := workspace.Lesson(ctx, teacher, id)
		if err != nil || brief == nil {
			return input, ErrDesignLessonNotFound
		}
		rawBrief, err := json.Marshal(brief)
		if err != nil {
			return input, err
		}
		source.WriteString("\n--- Bài giảng: " + clip(brief.Title, 160) + " ---\n")
		source.WriteString(clip(string(rawBrief), budget))
	}
	input.LessonIDs = ids
	input.Documents = append(append([]TeachingDocument{}, input.Documents...), TeachingDocument{Name: "Nội dung các bài giảng đã chọn (nguồn tham khảo)", Text: source.String()})
	return input, nil
}

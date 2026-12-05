package service

// Session end: archive the Redis lecture context (transcript + chapters) into Postgres.
// The Redis context is read as raw JSON with local types so this does not depend on how the live context struct grows.

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

type archivedSegment struct {
	Start       float64 `json:"start"`
	End         float64 `json:"end"`
	Text        string  `json:"text"`
	SpeakerRole string  `json:"speaker_role"`
	SpeakerName string  `json:"speaker_name"`
	SpeakerID   string  `json:"speaker_id"`
}

type archivedQA struct {
	Question string  `json:"question"`
	Answer   string  `json:"answer"`
	TS       float64 `json:"ts"`
}

type archivedChapter struct {
	Index     int          `json:"index"`
	Start     float64      `json:"start"`
	End       float64      `json:"end"`
	Title     string       `json:"title"`
	KeyPoints []string     `json:"key_points"`
	QAs       []archivedQA `json:"student_qas"`
	Concepts  []string     `json:"concepts"`
}

type archivedContext struct {
	Segments  []archivedSegment `json:"segments"`
	Materials string            `json:"materials"`
	UpdatedAt time.Time         `json:"updated_at"`
	// Chapters live in their own Redis hash (field = chapter index), not in the context JSON.
	Chapters []archivedChapter `json:"-"`
}

// loadArchiveContext reads the shared lecture context of the scope; nil when absent or unreadable.
func (s *StudySessionAnalyticsService) loadArchiveContext(ctx context.Context, key string) *archivedContext {
	if s.study == nil || s.study.rdb == nil {
		return nil
	}
	raw, err := s.study.rdb.Get(ctx, studyContextKey(key)).Bytes()
	if err != nil {
		return nil
	}
	var lec archivedContext
	if json.Unmarshal(raw, &lec) != nil {
		return nil
	}
	lec.Chapters = s.loadArchiveChapters(ctx, key)
	return &lec
}

// loadArchiveChapters reads the rolling chapter hash kept next to the lecture context, ordered by chapter index.
func (s *StudySessionAnalyticsService) loadArchiveChapters(ctx context.Context, key string) []archivedChapter {
	rows, err := s.study.rdb.HGetAll(ctx, studyContextKey(key)+":chapters").Result()
	if err != nil || len(rows) == 0 {
		return nil
	}
	out := make([]archivedChapter, 0, len(rows))
	for _, raw := range rows {
		var c archivedChapter
		if json.Unmarshal([]byte(raw), &c) == nil {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Index < out[j].Index })
	return out
}

func jsonOrEmptyArray(v interface{}) datatypes.JSON {
	raw, err := json.Marshal(v)
	if err != nil || string(raw) == "null" {
		return datatypes.JSON("[]")
	}
	return datatypes.JSON(raw)
}

// archiveMarker identifies one version of the lecture context (last update + chapter count). Many learners end the same
// lesson; the marker lets only the first one rewrite the shared archive.
func archiveMarker(sc analyticsScope, lec *archivedContext) string {
	return fmt.Sprintf("study:archive:%s:%s:%d:%d", sc.Type, sc.ID, lec.UpdatedAt.UnixNano(), len(lec.Chapters))
}

// ArchiveContext copies the transcript and chapters of the scope into Postgres. Safe to repeat: it replaces the earlier
// copy, an unchanged context is not rewritten, and an empty Redis context (expired) leaves the stored copy untouched.
func (s *StudySessionAnalyticsService) ArchiveContext(ctx context.Context, scope StudyScope, user uuid.UUID) (chunks, chapters int, err error) {
	sc, err := scopeFromStudy(scope)
	if err != nil {
		return 0, 0, err
	}
	key, err := StudyScopeKey(scope, user)
	if err != nil {
		return 0, 0, err
	}
	lec := s.loadArchiveContext(ctx, key)
	if lec == nil || (len(lec.Segments) == 0 && len(lec.Chapters) == 0) {
		return 0, 0, nil
	}
	marker := archiveMarker(sc, lec)
	if s.study.rdb.Exists(ctx, marker).Val() > 0 {
		return 0, 0, nil
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if len(lec.Segments) > 0 {
			if err := tx.Where("scope_type = ? AND scope_id = ?", sc.Type, sc.ID).Delete(&model.SessionTranscriptChunk{}).Error; err != nil {
				return err
			}
			rows := make([]model.SessionTranscriptChunk, 0, len(lec.Segments))
			for i, seg := range lec.Segments {
				if strings.TrimSpace(seg.Text) == "" {
					continue
				}
				rows = append(rows, model.SessionTranscriptChunk{ScopeType: sc.Type, ScopeID: sc.ID, Seq: i, StartSec: seg.Start, EndSec: seg.End,
					Text: seg.Text, SpeakerRole: clipRunes(seg.SpeakerRole, 10), SpeakerName: clipRunes(seg.SpeakerName, 120), SpeakerID: clipRunes(seg.SpeakerID, 64)})
			}
			if len(rows) > 0 {
				if err := tx.CreateInBatches(&rows, 200).Error; err != nil {
					return err
				}
			}
			chunks = len(rows)
		}
		if len(lec.Chapters) > 0 {
			if err := tx.Where("scope_type = ? AND scope_id = ?", sc.Type, sc.ID).Delete(&model.SessionChapterSummary{}).Error; err != nil {
				return err
			}
			rows := make([]model.SessionChapterSummary, 0, len(lec.Chapters))
			for _, ch := range lec.Chapters {
				rows = append(rows, model.SessionChapterSummary{ScopeType: sc.Type, ScopeID: sc.ID, ChapterIndex: ch.Index, StartSec: ch.Start, EndSec: ch.End,
					Title: clipRunes(ch.Title, 300), KeyPoints: jsonOrEmptyArray(ch.KeyPoints), StudentQAs: jsonOrEmptyArray(ch.QAs), Concepts: jsonOrEmptyArray(ch.Concepts)})
			}
			if err := tx.CreateInBatches(&rows, 100).Error; err != nil {
				return err
			}
			chapters = len(rows)
		}
		return nil
	})
	if err != nil {
		return 0, 0, fmt.Errorf("archive study context: %w", err)
	}
	s.study.rdb.Set(ctx, marker, "1", 24*time.Hour)
	return chunks, chapters, nil
}

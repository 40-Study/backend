package service

// Học liệu giảng dạy cho AI Studio ngoài khung khoá học và bài đọc: lời thoại video, buổi live đã dạy (chương +
// lời giảng) và tình hình lớp. Mọi truy vấn đều khoá theo giáo viên đang đăng nhập: buổi live phải do giáo viên
// đó chủ trì hoặc thuộc lớp họ được phân công; số liệu lớp chỉ của lớp họ được phân công và chỉ ở dạng tổng hợp
// của nhóm từ 3 học sinh trở lên. Lời giảng không kèm tên hay id người nói, nhưng vẫn là lời nói nguyên văn nên có
// thể nhắc tên ai đó. Quản trị hệ thống (AsAdmin) được coi như phụ trách mọi lớp.
//
// Bảng lời giảng / chương / quiz kiểm tra nhanh của buổi học có thể chưa tồn tại ở môi trường chưa bật lưu trữ
// phân tích buổi học, nên từng nguồn được kiểm bằng HasTable và bỏ qua khi thiếu.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	designLiveSessionLimit    = 5
	designLiveTranscriptRunes = 9000

	tableSessionTranscripts = "session_transcript_chunks"
	tableSessionChapters    = "session_chapter_summaries"
)

// designZone: giờ Việt Nam cho mốc thời gian hiển thị với giáo viên.
var designZone = time.FixedZone("ICT", 7*3600)

type DesignLiveChapter struct {
	Title     string   `json:"title"`
	Start     string   `json:"start"`
	End       string   `json:"end"`
	KeyPoints []string `json:"key_points"`
	Concepts  []string `json:"concepts"`
}

type DesignLiveSession struct {
	ID          string              `json:"id"`
	Title       string              `json:"title"`
	ClassName   string              `json:"class_name"`
	CourseTitle string              `json:"course_title"`
	TaughtAt    string              `json:"taught_at"`
	Chapters    []DesignLiveChapter `json:"chapters"`
	Transcript  string              `json:"transcript"`
}

// DesignTeachingMaterial: phần học liệu mở rộng của workspace. Tách khỏi DesignWorkspace để workspace chỉ có
// khung khoá học (và các bản giả trong test) vẫn dùng được.
type DesignTeachingMaterial interface {
	LiveSessions(ctx context.Context, teacher uuid.UUID, courseIDs []uuid.UUID) ([]DesignLiveSession, error)
	ClassInsights(ctx context.Context, teacher uuid.UUID, courseIDs []uuid.UUID) ([]DesignClassInsight, error)
}

// addStudioTeachingMaterial bổ sung buổi live đã dạy và tình hình lớp vào payload workspace gửi StudioAgent.
// Lỗi đọc một nguồn không chặn lượt soạn: nguồn đó chỉ vắng mặt và agent không thấy công cụ tương ứng.
func addStudioTeachingMaterial(ctx context.Context, workspace DesignWorkspace, teacher uuid.UUID, out map[string]interface{}) {
	if teacher == uuid.Nil || out == nil {
		return
	}
	courseIDs := designLoadedCourseIDs(out)
	// Số liệu ghi danh / doanh thu khoá học (open_design_course_stats.go) nằm ngoài giao diện học liệu nên xử lý riêng.
	if source, ok := workspace.(DesignCourseStatsSource); ok {
		if stats, err := source.CourseStats(ctx, teacher, courseIDs); err == nil && stats != nil && len(stats.Courses) > 0 {
			out["course_stats"] = stats
		}
	}
	material, ok := workspace.(DesignTeachingMaterial)
	if !ok {
		return
	}
	if sessions, err := material.LiveSessions(ctx, teacher, courseIDs); err == nil && len(sessions) > 0 {
		out["live_sessions"] = sessions
	}
	if insights, err := material.ClassInsights(ctx, teacher, courseIDs); err == nil && len(insights) > 0 {
		out["class_insights"] = insights
	}
}

// designLoadedCourseIDs: khoá học của các bài giảng giáo viên đã gắn làm bối cảnh, để ưu tiên buổi live / lớp cùng khoá.
func designLoadedCourseIDs(ws map[string]interface{}) []uuid.UUID {
	lessons, _ := ws["lessons"].(map[string]interface{})
	selected, _ := ws["selected_lesson_ids"].([]string)
	seen := map[uuid.UUID]bool{}
	var ids []uuid.UUID
	for _, raw := range selected {
		brief, _ := lessons[raw].(*DesignLessonBrief)
		if brief == nil {
			continue
		}
		if id, err := uuid.Parse(brief.CourseID); err == nil && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids
}

func designClock(sec float64) string {
	total := int(sec)
	if total < 0 {
		total = 0
	}
	if total >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", total/3600, (total%3600)/60, total%60)
	}
	return fmt.Sprintf("%02d:%02d", total/60, total%60)
}

func designSpeakerLabel(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "teacher", "host", "assistant":
		return "Giáo viên"
	case "student", "viewer":
		return "Học sinh"
	}
	return ""
}

func jsonStrings(raw []byte) []string {
	var out []string
	if len(raw) == 0 || json.Unmarshal(raw, &out) != nil {
		return []string{}
	}
	return out
}

// courseFilter: danh sách khoá rỗng được thay bằng uuid.Nil để mệnh đề "IN" luôn hợp lệ và không khớp dòng nào.
func courseFilter(courseIDs []uuid.UUID) []uuid.UUID {
	if len(courseIDs) == 0 {
		return []uuid.UUID{uuid.Nil}
	}
	return courseIDs
}

func (w *OpenDesignWorkspace) hasTable(ctx context.Context, name string) bool {
	if _, ok := w.tables.Load(name); ok {
		return true
	}
	// HasTable trả false cả khi truy vấn lỗi (request bị huỷ, DB chập chờn), nên chỉ nhớ kết quả "có":
	// một lần đọc hỏng không được tắt nguồn học liệu này cho tới khi khởi động lại.
	exists := w.db.WithContext(ctx).Migrator().HasTable(name)
	if exists {
		w.tables.Store(name, true)
	}
	return exists
}

// LiveSessions: tối đa 5 buổi live đã kết thúc gần nhất của giáo viên có chương tóm tắt hoặc lời giảng đã lưu,
// ưu tiên buổi thuộc các khoá đang làm bối cảnh.
func (w *OpenDesignWorkspace) LiveSessions(ctx context.Context, teacher uuid.UUID, courseIDs []uuid.UUID) ([]DesignLiveSession, error) {
	hasChapters, hasTranscripts := w.hasTable(ctx, tableSessionChapters), w.hasTable(ctx, tableSessionTranscripts)
	if !hasChapters && !hasTranscripts {
		return nil, nil
	}
	var material []string
	if hasChapters {
		material = append(material, "EXISTS (SELECT 1 FROM "+tableSessionChapters+" ch WHERE ch.scope_type = 'live' AND ch.scope_id = ls.id)")
	}
	if hasTranscripts {
		material = append(material, "EXISTS (SELECT 1 FROM "+tableSessionTranscripts+" tr WHERE tr.scope_type = 'live' AND tr.scope_id = ls.id)")
	}
	var rows []struct {
		ID          uuid.UUID
		Title       string
		ClassName   string
		CourseTitle string
		TaughtAt    *time.Time
	}
	err := w.db.WithContext(ctx).Raw(`
SELECT ls.id, ls.title, c.name AS class_name, COALESCE(co.title, '') AS course_title,
       COALESCE(ls.started_at, ls.scheduled_at, ls.ended_at) AS taught_at
  FROM livestream_sessions ls
  JOIN classes c ON c.id = ls.class_id AND c.deleted_at IS NULL
  LEFT JOIN courses co ON co.id = COALESCE(ls.course_id, c.course_id) AND co.deleted_at IS NULL
 WHERE ls.deleted_at IS NULL AND ls.status = 'ended'
   AND (@admin OR ls.host_id = @teacher
        OR EXISTS (SELECT 1 FROM teacher_classes tc WHERE tc.class_id = ls.class_id AND tc.teacher_id = @teacher))
   AND (`+strings.Join(material, " OR ")+`)
 ORDER BY (COALESCE(ls.course_id, c.course_id) IN @courses) DESC, COALESCE(ls.ended_at, ls.started_at, ls.scheduled_at) DESC NULLS LAST
 LIMIT @limit`,
		map[string]interface{}{"teacher": teacher, "admin": w.admin, "courses": courseFilter(courseIDs), "limit": designLiveSessionLimit}).Scan(&rows).Error
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	ids := make([]uuid.UUID, len(rows))
	sessions := make([]DesignLiveSession, len(rows))
	index := map[uuid.UUID]*DesignLiveSession{}
	for i, r := range rows {
		ids[i] = r.ID
		sessions[i] = DesignLiveSession{ID: r.ID.String(), Title: r.Title, ClassName: r.ClassName, CourseTitle: r.CourseTitle, Chapters: []DesignLiveChapter{}}
		if r.TaughtAt != nil {
			sessions[i].TaughtAt = r.TaughtAt.In(designZone).Format("2006-01-02 15:04")
		}
		index[r.ID] = &sessions[i]
	}
	if hasChapters {
		if err := w.loadLiveChapters(ctx, ids, index); err != nil {
			return nil, err
		}
	}
	if hasTranscripts {
		if err := w.loadLiveTranscripts(ctx, ids, index); err != nil {
			return nil, err
		}
	}
	return sessions, nil
}

func (w *OpenDesignWorkspace) loadLiveChapters(ctx context.Context, ids []uuid.UUID, index map[uuid.UUID]*DesignLiveSession) error {
	var rows []struct {
		ScopeID   uuid.UUID
		StartSec  float64
		EndSec    float64
		Title     string
		KeyPoints []byte
		Concepts  []byte
	}
	err := w.db.WithContext(ctx).Raw(`SELECT scope_id, start_sec, end_sec, title, key_points, concepts FROM `+tableSessionChapters+`
 WHERE scope_type = 'live' AND scope_id IN ? ORDER BY scope_id, chapter_index LIMIT 200`, ids).Scan(&rows).Error
	if err != nil {
		return err
	}
	for _, r := range rows {
		s := index[r.ScopeID]
		s.Chapters = append(s.Chapters, DesignLiveChapter{Title: r.Title, Start: designClock(r.StartSec), End: designClock(r.EndSec),
			KeyPoints: jsonStrings(r.KeyPoints), Concepts: jsonStrings(r.Concepts)})
	}
	return nil
}

// loadLiveTranscripts ghép lời giảng thành các dòng "[MM:SS] Vai trò: nội dung"; tên người nói không được đưa vào.
func (w *OpenDesignWorkspace) loadLiveTranscripts(ctx context.Context, ids []uuid.UUID, index map[uuid.UUID]*DesignLiveSession) error {
	for _, id := range ids {
		lines, err := w.transcriptLines(ctx, "live", id, designLiveTranscriptRunes)
		if err != nil {
			return err
		}
		index[id].Transcript = lines
	}
	return nil
}

// transcriptLines đọc lời thoại đã lưu của một buổi live ('live', id buổi) hoặc video bài giảng ('vod', id bài giảng).
func (w *OpenDesignWorkspace) transcriptLines(ctx context.Context, scopeType string, scopeID uuid.UUID, budget int) (string, error) {
	var rows []struct {
		StartSec    float64
		Text        string
		SpeakerRole string
	}
	err := w.db.WithContext(ctx).Raw(`SELECT start_sec, text, speaker_role FROM `+tableSessionTranscripts+`
 WHERE scope_type = ? AND scope_id = ? ORDER BY seq LIMIT 600`, scopeType, scopeID).Scan(&rows).Error
	if err != nil {
		return "", err
	}
	var b strings.Builder
	used := 0
	for _, r := range rows {
		line := "[" + designClock(r.StartSec) + "] "
		if label := designSpeakerLabel(r.SpeakerRole); label != "" {
			line += label + ": "
		}
		line += strings.Join(strings.Fields(r.Text), " ")
		used += len([]rune(line)) + 1
		if used > budget {
			break
		}
		b.WriteString(line + "\n")
	}
	return strings.TrimSpace(b.String()), nil
}

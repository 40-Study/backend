package service

// Huỷ buổi có bài qua đường dồn bài (DELETE và PUT status=cancelled) khi buổi đã có phòng live (Postgres thật): phòng
// bị đóng, buổi huỷ vẫn giữ livestream_session_id, bài dồn sang buổi sau và có buổi bù.

import (
	"context"
	"testing"
	"time"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestCancelShift_EndsAttachedLiveRoom_Postgres(t *testing.T) {
	for _, viaPut := range []bool{false, true} {
		name := "DELETE"
		if viaPut {
			name = "PUT status=cancelled"
		}
		t.Run(name, func(t *testing.T) {
			f, rooms := newClassSessionLiveRoomFixture(t)
			ctx := context.Background()
			var class model.Class
			if err := f.db.First(&class, "id = ?", f.classID).Error; err != nil {
				t.Fatal(err)
			}
			sec := model.Section{CourseID: *class.CourseID, Title: "Chương 1", DisplayOrder: 1}
			mustCreate(t, f.db, &sec)
			lessons := make([]model.Lesson, 2)
			for i := range lessons {
				lessons[i] = model.Lesson{SectionID: sec.ID, Title: []string{"Bài 1", "Bài 2"}[i], DisplayOrder: i + 1}
				mustCreate(t, f.db, &lessons[i])
			}
			first := classSessionAt(f, 1, "10:10", "11:10", nil)
			second := classSessionAt(f, 2, "10:10", "11:10", nil)
			f.db.Model(&model.ClassSession{}).Where("id = ?", second.ID).Update("date", first.Date.AddDate(0, 0, 7))
			for i, id := range []interface{}{first.ID, second.ID} {
				f.db.Model(&model.ClassSession{}).Where("id = ?", id).Updates(map[string]interface{}{"lesson_id": lessons[i].ID, "section_id": sec.ID})
			}
			if err := rooms.Sweep(ctx, liveRoomNow); err != nil {
				t.Fatal(err)
			}
			got := reloadClassSession(t, f, first.ID)
			if got.LivestreamSessionID == nil {
				t.Fatal("lượt quét phải gắn phòng cho buổi 1")
			}
			liveID := *got.LivestreamSessionID

			sched := NewScheduleService(repository.NewScheduleRepository(f.db), repository.NewClassRepository(f.db), repository.NewCourseRepository(f.db), nil, nil)
			sched.SetLiveRoomSync(rooms.SyncSession)
			if viaPut {
				status := string(model.SessionCancelled)
				if _, err := sched.UpdateSession(ctx, first.ID, f.teacher, false, dto.UpdateClassSessionDTO{Status: &status}); err != nil {
					t.Fatal(err)
				}
			} else if _, err := sched.CancelSessionWithResult(ctx, first.ID, f.teacher, false, "Giảng viên ốm"); err != nil {
				t.Fatal(err)
			}

			got = reloadClassSession(t, f, first.ID)
			if got.Status != model.SessionCancelled || got.LessonID != nil {
				t.Fatalf("buổi 1 phải huỷ và bỏ bài: %s %v", got.Status, got.LessonID)
			}
			if got.LivestreamSessionID == nil || *got.LivestreamSessionID != liveID {
				t.Fatalf("buổi huỷ phải giữ livestream_session_id %s, có %v", liveID, got.LivestreamSessionID)
			}
			if l := liveStatus(t, f, liveID); l.Status != model.LivestreamStatusEnded {
				t.Fatalf("phòng của buổi huỷ phải đóng, có %s", l.Status)
			}
			if s2 := reloadClassSession(t, f, second.ID); s2.LessonID == nil || *s2.LessonID != lessons[0].ID {
				t.Fatalf("bài 1 phải dồn sang buổi 2, có %v", s2.LessonID)
			}
			var makeup model.ClassSession
			if err := f.db.First(&makeup, "makeup_for_session_id = ?", first.ID).Error; err != nil {
				t.Fatalf("thiếu buổi bù: %v", err)
			}
			if makeup.LessonID == nil || *makeup.LessonID != lessons[1].ID || makeup.LivestreamSessionID != nil {
				t.Fatalf("buổi bù = bài %v, phòng %v", makeup.LessonID, makeup.LivestreamSessionID)
			}
			// Lượt quét sau không mở lại phòng đã đóng của buổi huỷ.
			if err := rooms.Sweep(ctx, liveRoomNow.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
			if l := liveStatus(t, f, liveID); l.Status != model.LivestreamStatusEnded {
				t.Fatalf("phòng đã đóng bị mở lại: %s", l.Status)
			}
		})
	}
}

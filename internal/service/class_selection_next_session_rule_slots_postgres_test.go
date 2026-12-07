package service

// Buổi học kế tiếp = sớm nhất giữa buổi thật chưa huỷ và ô lịch lặp tuần chưa được sinh thành buổi thật (giờ VN), cùng một
// luật cho trang khoá, checkout và thông báo xếp lớp.

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

func TestNextSession_RealSessionsPlusUnmaterializedRuleSlots_Postgres(t *testing.T) {
	f := newCSFixture(t)
	ctx := context.Background()
	teacher := f.user("teacher")
	course := f.course(teacher, "Khoá ô lịch lặp", 499000)
	today := time.Now().In(vnZone)
	dow := int(today.AddDate(0, 0, 2).Weekday())
	slot := today.AddDate(0, 0, 2).Format(dateLayout)
	week := today.AddDate(0, 0, 9).Format(dateLayout)
	nextOf := func(c model.Class) *struct{ Date, Start string } {
		list, err := f.sel.OpenClasses(ctx, course.ID, uuid.Nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range list {
			if o.ID == c.ID && o.NextSession != nil {
				return &struct{ Date, Start string }{o.NextSession.Date, o.NextSession.StartTime}
			}
		}
		return nil
	}
	mk := func(name string) (model.Class, model.ClassSchedule) {
		c := f.class(course, name)
		sc := model.ClassSchedule{ClassID: c.ID, DayOfWeek: dow, StartTime: "19:00", EndTime: "21:00", EffectiveFrom: *dayVN(-7)}
		mustCreate(t, f.db, &sc)
		return c, sc
	}

	t.Run("buổi thật chỉ từ tuần sau: ô lịch lặp sớm hơn chưa có buổi thật vẫn là buổi tới", func(t *testing.T) {
		c, sc := mk("Buổi thật tuần sau")
		mustCreate(t, f.db, &model.ClassSession{ClassID: c.ID, ScheduleID: &sc.ID, SessionNumber: 1, Date: *dayVN(9), StartTime: "19:00", EndTime: "21:00"})
		if got := nextOf(c); got == nil || got.Date != slot || got.Start != "19:00" {
			t.Errorf("next_session = %+v, muốn ô lịch lặp %s 19:00", got, slot)
		}
	})

	t.Run("ô đã có buổi thật thì dùng buổi thật, không suy trùng", func(t *testing.T) {
		c, sc := mk("Ô đã sinh buổi")
		mustCreate(t, f.db, &model.ClassSession{ClassID: c.ID, ScheduleID: &sc.ID, SessionNumber: 1, Date: *dayVN(2), StartTime: "19:00", EndTime: "21:00"})
		if got := nextOf(c); got == nil || got.Date != slot || got.Start != "19:00" {
			t.Errorf("next_session = %+v, muốn %s 19:00", got, slot)
		}
	})

	t.Run("ô đã bị huỷ không được suy lại: buổi tới là buổi thật kế tiếp", func(t *testing.T) {
		c, sc := mk("Ô đã huỷ")
		mustCreate(t, f.db, &model.ClassSession{ClassID: c.ID, ScheduleID: &sc.ID, SessionNumber: 1, Date: *dayVN(2), StartTime: "19:00", EndTime: "21:00", Status: model.ClassSessionStatus("cancelled")})
		mustCreate(t, f.db, &model.ClassSession{ClassID: c.ID, ScheduleID: &sc.ID, SessionNumber: 2, Date: *dayVN(9), StartTime: "19:00", EndTime: "21:00"})
		if got := nextOf(c); got == nil || got.Date != week || got.Start != "19:00" {
			t.Errorf("next_session = %+v, muốn %s 19:00", got, week)
		}
	})

	t.Run("buổi thật sớm hơn ô lịch lặp thì thắng", func(t *testing.T) {
		c, _ := mk("Buổi bù sớm")
		mustCreate(t, f.db, &model.ClassSession{ClassID: c.ID, SessionNumber: 1, Date: *dayVN(1), StartTime: "08:00", EndTime: "09:00"})
		if got := nextOf(c); got == nil || got.Date != today.AddDate(0, 0, 1).Format(dateLayout) || got.Start != "08:00" {
			t.Errorf("next_session = %+v, muốn buổi bù ngày mai 08:00", got)
		}
	})
}

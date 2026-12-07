package service

import (
	"errors"
	"testing"
	"time"

	"study.com/v1/internal/dto"
)

// 07/12/2026 là thứ hai; 15:07 giờ Việt Nam.
var pastSlotNow = time.Date(2026, 12, 7, 15, 7, 0, 0, sessionDayZone)

func TestProposalDates_SkipsTodaySlotsAlreadyPassed(t *testing.T) {
	today := ictToday(pastSlotNow)
	slots := []weeklySlot{
		{day: 1, start: "08:00", end: "10:00"},
		{day: 1, start: "18:00", end: "20:00"},
	}
	got := proposalDates(today, slots, 3, pastSlotNow)
	want := []struct{ date, start string }{{"2026-12-07", "18:00"}, {"2026-12-14", "08:00"}, {"2026-12-14", "18:00"}}
	if len(got) != len(want) {
		t.Fatalf("len = %d, muốn %d", len(got), len(want))
	}
	for i, w := range want {
		if d := got[i].date.Format(dateLayout); d != w.date || got[i].slot.start.String() != w.start {
			t.Errorf("buổi %d = %s %s, muốn %s %s", i+1, d, got[i].slot.start, w.date, w.start)
		}
	}
}

func TestProposalDates_OnlySlotTodayPassedMovesToNextWeek(t *testing.T) {
	today := ictToday(pastSlotNow)
	got := proposalDates(today, []weeklySlot{{day: 1, start: "08:00", end: "10:00"}}, 1, pastSlotNow)
	if len(got) != 1 || got[0].date.Format(dateLayout) != "2026-12-14" {
		t.Fatalf("buổi đầu = %+v, muốn 2026-12-14", got)
	}
}

func TestParsePlannedSessions_TodayPastClockHasOwnError(t *testing.T) {
	today := ictToday(pastSlotNow)
	row := func(date, start string) []dto.ConfirmSessionDTO {
		return []dto.ConfirmSessionDTO{{Date: date, StartTime: start, EndTime: "20:00"}}
	}
	if _, err := parsePlannedSessions(row("2026-12-07", "08:00"), today, pastSlotNow); !errors.Is(err, ErrScheduleTimeInPast) {
		t.Fatalf("hôm nay 08:00 lúc 15:07: err=%v, muốn ErrScheduleTimeInPast", err)
	}
	if _, err := parsePlannedSessions(row("2026-12-06", "18:00"), today.AddDate(0, 0, -1), pastSlotNow); !errors.Is(err, ErrScheduleStartInPast) {
		t.Fatalf("hôm qua: err=%v, muốn ErrScheduleStartInPast", err)
	}
	if _, err := parsePlannedSessions(row("2026-12-07", "18:00"), today, pastSlotNow); err != nil {
		t.Fatalf("hôm nay 18:00: %v", err)
	}
	if ErrScheduleTimeInPast.Message == ErrScheduleStartInPast.Message {
		t.Fatal("hai lỗi phải có câu báo khác nhau")
	}
}

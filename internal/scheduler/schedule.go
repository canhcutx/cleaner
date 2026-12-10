package scheduler

import (
	"strconv"
	"strings"
	"time"

	"mole-desktop/internal/config"
)

const (
	// StartupGrace delays catch-up runs after launch so startup I/O settles first.
	StartupGrace = 5 * time.Minute

	defaultScheduleHour   = 10
	defaultScheduleMinute = 0
)

// ComputeNextRun calculates the next scheduled execution time and whether a missed
// schedule window should trigger a one-time catch-up run after StartupGrace.
func ComputeNextRun(s config.DesktopSettings, now time.Time) (next time.Time, dueCatchUp bool) {
	if !s.ScheduleEnabled {
		return time.Time{}, false
	}

	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}
	localNow := now.In(loc)

	hour, minute := parseScheduleTime(s.ScheduleTime)
	freq := strings.ToLower(strings.TrimSpace(s.ScheduleFrequency))

	var mostRecent, nextFuture time.Time
	if freq == "daily" {
		mostRecent, nextFuture = dailySlots(localNow, hour, minute)
	} else {
		weekday := s.ScheduleWeekday
		if weekday < int(time.Sunday) || weekday > int(time.Saturday) {
			weekday = int(time.Sunday)
		}
		mostRecent, nextFuture = weeklySlots(localNow, time.Weekday(weekday), hour, minute)
	}

	if rawLast := strings.TrimSpace(s.LastScheduledRun); rawLast != "" {
		if lastRun, err := time.Parse(time.RFC3339Nano, rawLast); err == nil {
			if lastRun.In(loc).Before(mostRecent) {
				return localNow.Add(StartupGrace), true
			}
		}
	}

	return nextFuture, false
}

func dailySlots(now time.Time, hour, minute int) (mostRecent, nextFuture time.Time) {
	loc := now.Location()
	todaySlot := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, loc)
	if todaySlot.After(now) {
		prevSlot := time.Date(now.Year(), now.Month(), now.Day()-1, hour, minute, 0, 0, loc)
		return prevSlot, todaySlot
	}
	tomorrowSlot := time.Date(now.Year(), now.Month(), now.Day()+1, hour, minute, 0, 0, loc)
	return todaySlot, tomorrowSlot
}

func weeklySlots(now time.Time, target time.Weekday, hour, minute int) (mostRecent, nextFuture time.Time) {
	loc := now.Location()
	daysBack := (int(now.Weekday()) - int(target) + 7) % 7
	candidate := time.Date(now.Year(), now.Month(), now.Day()-daysBack, hour, minute, 0, 0, loc)
	if candidate.After(now) {
		prevWeek := time.Date(candidate.Year(), candidate.Month(), candidate.Day()-7, hour, minute, 0, 0, loc)
		return prevWeek, candidate
	}
	nextWeek := time.Date(candidate.Year(), candidate.Month(), candidate.Day()+7, hour, minute, 0, 0, loc)
	return candidate, nextWeek
}

func parseScheduleTime(raw string) (hour, minute int) {
	trimmed := strings.TrimSpace(raw)
	parts := strings.Split(trimmed, ":")
	if len(parts) != 2 {
		return defaultScheduleHour, defaultScheduleMinute
	}
	h, errH := strconv.Atoi(parts[0])
	m, errM := strconv.Atoi(parts[1])
	if errH != nil || errM != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return defaultScheduleHour, defaultScheduleMinute
	}
	return h, m
}

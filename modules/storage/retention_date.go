package storage

import "time"

func retentionDay(now time.Time) time.Time {
	// Use the same local calendar as the daily, weekly and monthly schedules.
	year, month, day := now.Date()
	return time.Date(year, month, day, 0, 0, 0, 0, now.Location())
}

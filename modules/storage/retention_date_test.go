package storage

import (
	"testing"
	"time"
)

func TestRetentionDay(t *testing.T) {
	msk := time.FixedZone("MSK", 3*60*60)
	for _, day := range []int{25, 26, 27} {
		want := time.Date(2026, 12, day, 0, 0, 0, 0, msk)
		for _, hour := range []int{0, 12, 19, 21, 22, 23} {
			now := time.Date(2026, 12, day, hour, 38, 31, 0, msk)
			if got := retentionDay(now); !got.Equal(want) {
				t.Errorf("at %v: got %v, want %v", now, got, want)
			}
		}
	}
}

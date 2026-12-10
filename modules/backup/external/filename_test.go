package external

import (
	"testing"
	"time"
)

func TestArchiveNameUsesSelectedClock(t *testing.T) {
	stamp := time.Date(2026, 12, 7, 18, 30, 20, 0, time.UTC)
	moscow := time.FixedZone("MSK", 3*60*60)
	tests := map[string]string{
		"synthetic-2026-12-07_18-30_UTC.sql.gz.gpg": "synthetic-2026-12-07_21-30.sql.gz.gpg",
		"synthetic_2026-12-07_18-30.tsbak":          "synthetic_2026-12-07_21-30.tsbak",
		"custom.sql.gz":                             "custom.sql.gz",
	}
	for name, want := range tests {
		if got := archiveName(name, stamp.In(moscow)); got != want {
			t.Errorf("archiveName(%q) = %q, want %q", name, got, want)
		}
	}
}

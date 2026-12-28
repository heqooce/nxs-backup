package sftp

import (
	"testing"
	"time"
)

func TestExpiredCandidates(t *testing.T) {
	cutoff := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	old := rotationCandidate{"old", cutoff.Add(-time.Second)}
	current := rotationCandidate{"current", cutoff}
	tied := rotationCandidate{"z", cutoff}
	for _, byCount := range []bool{false, true} {
		got := expiredCandidates([]rotationCandidate{old, current}, current.file, byCount, 1, cutoff)
		if len(got) != 1 || got[0] != old {
			t.Fatalf("byCount=%v: expired %v", byCount, got)
		}
	}
	got := expiredCandidates([]rotationCandidate{tied, current}, current.file, true, 1, cutoff)
	if len(got) != 1 || got[0] != tied {
		t.Fatalf("expected to keep current upload on tie, expired %v", got)
	}
}

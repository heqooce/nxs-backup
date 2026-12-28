package sftp

import (
	"sort"
	"time"
)

type rotationCandidate struct {
	file    string
	modTime time.Time
}

// expiredCandidates sorts the directory entries in place by SFTP modification time.
func expiredCandidates(files []rotationCandidate, replacement string, useCount bool, count int, cutoff time.Time) []rotationCandidate {
	if !useCount {
		stale := files[:0]
		for _, file := range files {
			if file.modTime.Before(cutoff) {
				stale = append(stale, file)
			}
		}
		return stale
	}
	if count >= len(files) {
		return nil
	}
	sort.Slice(files, func(i, j int) bool {
		a, b := files[i], files[j]
		if !a.modTime.Equal(b.modTime) {
			return a.modTime.After(b.modTime)
		}
		// SFTP timestamps can have one-second precision.
		if a.file == replacement || b.file == replacement {
			return a.file == replacement && b.file != replacement
		}
		return a.file > b.file
	})
	return files[max(0, count):]
}

package sftp

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"

	"github.com/nixys/nxs-backup/modules/logger"
	"github.com/nixys/nxs-backup/modules/storage"
)

type rotationCandidate struct {
	file     string
	metadata backupMetadata
}

func archiveFamily(name string) string {
	match := timestampInName.FindStringSubmatchIndex(name)
	if match == nil {
		return name
	}
	return name[:match[4]] + name[match[1]-1:]
}

func (s *SFTP) deleteDescBackup(logCh chan logger.LogRecord, jobName, ofs string) error {
	root := path.Join(s.backupPath, ofs)
	current := s.published[ofs]
	delete(s.published, ofs)
	if len(current.files) == 0 {
		return s.rotationError(logCh, jobName, fmt.Errorf("rotation blocked for %q: no verified delivery in this run", root))
	}
	family := archiveFamily(path.Base(current.files[0]))
	replacements := make(map[string]string, len(current.files))
	for _, file := range current.files {
		replacements[path.Dir(file)] = file
	}

	targets := make(map[string]string)
	verified := make(map[string]backupMetadata)
	expired := make(map[string]bool)
	for _, period := range storage.RetentionPeriodsList {
		count, cutoff := storage.GetRetention(period, s.Retention)
		dir := path.Join(root, period.String())
		entries, err := s.client.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return s.rotationError(logCh, jobName, fmt.Errorf("list %q: %w", dir, err))
		}
		var candidates []rotationCandidate
		for _, entry := range entries {
			name := entry.Name()
			if strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".part") {
				continue
			}
			file := path.Join(dir, name)
			if entry.Mode()&fs.ModeSymlink != 0 {
				target, err := s.client.ReadLink(file)
				if err != nil {
					return s.rotationError(logCh, jobName, fmt.Errorf("read link %q: %w", file, err))
				}
				if !path.IsAbs(target) {
					target = path.Join(dir, target)
				}
				targets[file] = path.Clean(target)
			} else if !entry.Mode().IsRegular() {
				continue
			}
			if (count == 0 && cutoff.IsZero()) || archiveFamily(name) != family {
				continue
			}
			metadata, err := s.readBackupMetadata(file)
			if errors.Is(err, fs.ErrNotExist) {
				// Legacy files without a sidecar are left to the migration inventory.
				continue
			}
			if err != nil {
				return s.rotationError(logCh, jobName, fmt.Errorf("read rotation metadata for %q: %w", file, err))
			}
			candidates = append(candidates, rotationCandidate{file, metadata})
		}
		sort.Slice(candidates, func(i, j int) bool {
			return candidates[i].metadata.CreatedTimestamp > candidates[j].metadata.CreatedTimestamp
		})
		before := len(expired)
		replacement := replacements[dir]
		for i, artifact := range candidates {
			pastLimit := artifact.metadata.CreatedTimestamp < float64(cutoff.Unix())
			if (s.Retention.UseCount && i >= count) || (!s.Retention.UseCount && pastLimit) {
				expired[artifact.file] = true
			}
		}

		if len(expired) == before {
			continue
		}
		if replacement == "" || expired[replacement] {
			return s.rotationError(logCh, jobName, fmt.Errorf("rotation blocked for %q: no current replacement within retention", dir))
		}
		metadata, err := s.readBackupMetadata(replacement)
		if err != nil {
			return s.rotationError(logCh, jobName, fmt.Errorf("read replacement %q: %w", replacement, err))
		}
		if metadata != current.metadata {
			return s.rotationError(logCh, jobName, fmt.Errorf("replacement metadata for %q changed since publication", replacement))
		}
		if err := s.verifyPair(root, replacement, metadata, verified, func(file string, m backupMetadata) error { return s.verifyUpload(file, m, current.samples) }); err != nil {
			return s.rotationError(logCh, jobName, fmt.Errorf("verify replacement %q: %w", replacement, err))
		}
	}

	// Protect targets reached by surviving references before making any changes.
	protected := make(map[string]bool)
	for link, target := range targets {
		if expired[link] {
			continue
		}
		for target != "" && !protected[target] {
			protected[target] = true
			target = targets[target]
		}
	}
	for link := range targets {
		if expired[link] && !protected[link] {
			if err := s.removeArchivePair(link); err != nil {
				return s.rotationError(logCh, jobName, err)
			}
			delete(expired, link)
		}
	}
	for file := range expired {
		if !protected[file] {
			if err := s.removeArchivePair(file); err != nil {
				return s.rotationError(logCh, jobName, err)
			}
		}
	}
	return nil
}

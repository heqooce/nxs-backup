package external

import (
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/nixys/nxs-backup/misc"
)

var archiveTimestamp = regexp.MustCompile(`(^|[-_])([0-9]{4}-[0-9]{2}-[0-9]{2}_[0-9]{2}-[0-9]{2})(_UTC)?\.`)

func archiveName(name string, stamp time.Time) string {
	match := archiveTimestamp.FindStringSubmatchIndex(name)
	if match == nil {
		return name
	}
	// The match ends with the first dot of the original extension.
	return name[:match[4]] + stamp.Format(misc.BackupTimeLayout) + name[match[1]-1:]
}

func (j *job) stageBackupName(source string, created time.Time) (string, error) {
	base := filepath.Base(source)
	name := archiveName(base, misc.BackupTime(created))
	if name == base {
		return source, nil
	}

	dir, err := os.MkdirTemp(filepath.Dir(source), ".nxs-archive-")
	if err != nil {
		return "", err
	}
	// The private directory prevents replacing an existing backup with the same name.
	j.stagingDir = dir
	target := filepath.Join(dir, name)
	if err := os.Rename(source, target); err != nil {
		return "", err
	}
	return target, nil
}

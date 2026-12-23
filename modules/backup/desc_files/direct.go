package desc_files

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Stage only a link. Encryption and cleanup may unlink their input.
func stageFile(tmpDir, source string, backupTime func(time.Time) time.Time) (string, os.FileInfo, error) {
	info, err := os.Lstat(source)
	if err != nil {
		return "", nil, err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.ModTime().After(time.Now()) {
		return "", nil, fmt.Errorf("expected a non-empty regular file with a valid modification time: %q", source)
	}
	dir, err := os.MkdirTemp(tmpDir, ".nxs-file-")
	if err != nil {
		return "", nil, err
	}
	base := info.Name()
	ext := filepath.Ext(base)
	if ext == "" {
		ext = ".bin"
	}
	stamp := backupTime(info.ModTime()).Format("2006-01-02_15-04")
	link := filepath.Join(dir, strings.TrimSuffix(base, ext)+"_"+stamp+ext)
	if err := os.Symlink(source, link); err != nil {
		_ = os.Remove(dir)
		return "", nil, err
	}
	return link, info, nil
}

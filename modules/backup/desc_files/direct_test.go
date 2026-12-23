package desc_files

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStageFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "latestbackup.tsbak")
	if err := os.WriteFile(src, []byte("tableau"), 0600); err != nil {
		t.Fatal(err)
	}
	stamp := time.Date(2025, 2, 1, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(src, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	link, info, err := stageFile(dir, src, time.Time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(link) != "latestbackup_2025-02-01_03-04.tsbak" || !info.ModTime().Equal(stamp) {
		t.Fatal(link, info)
	}
	if target, err := os.Readlink(link); err != nil || target != src {
		t.Fatal(target, err)
	}
	if data, err := os.ReadFile(link); err != nil || string(data) != "tableau" {
		t.Fatal(err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Dir(link)); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(src); err != nil || string(data) != "tableau" {
		t.Fatal("original changed", err)
	}
}

func TestStageFileRejectsInvalidInput(t *testing.T) {
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty")
	if err := os.WriteFile(empty, nil, 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(empty, link); err != nil {
		t.Fatal(err)
	}
	for _, src := range []string{dir, empty, link, filepath.Join(dir, "absent")} {
		if _, _, err := stageFile(dir, src, time.Time.UTC); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
}

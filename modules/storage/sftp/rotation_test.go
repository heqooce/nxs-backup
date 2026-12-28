package sftp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nixys/nxs-backup/misc"
	"github.com/nixys/nxs-backup/modules/logger"
	"github.com/nixys/nxs-backup/modules/storage"
)

func writeTestPair(t *testing.T, dir, prefix string, stamp time.Time) string {
	t.Helper()
	name := filepath.Join(dir, prefix+"_"+misc.BackupTime(stamp).Format(misc.BackupTimeLayout)+".tar.gz")
	if err := os.WriteFile(name, []byte("synthetic archive"), 0600); err != nil {
		t.Fatal(err)
	}
	metadata, err := makeMetadata(name, stamp)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(metadata)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name+".json", data, 0600); err != nil {
		t.Fatal(err)
	}
	return name
}

func TestRotationRequiresVerifiedReplacementAndKeepsOtherFamilies(t *testing.T) {
	s := testSFTP(t)
	s.backupPath = t.TempDir()
	s.Retention = storage.Retention{Days: 7}
	ofs := "synthetic"
	dir := filepath.Join(s.backupPath, ofs, "daily")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	// The newly uploaded snapshot is older than the previous one in JSON.
	old := writeTestPair(t, dir, "owned", now.AddDate(0, 0, -10))
	uploaded := now.AddDate(0, 0, -9)
	if err := os.Chtimes(old, uploaded, uploaded); err != nil {
		t.Fatal(err)
	}
	snapshot := now.AddDate(0, 0, -20)
	other := writeTestPair(t, dir, "unrelated", now.AddDate(0, 0, -20))
	replacement := writeTestPair(t, dir, "owned", snapshot)
	events := make(chan logger.LogRecord, 4)

	replacementMetadata, err := s.readBackupMetadata(replacement)
	if err != nil {
		t.Fatal(err)
	}
	published := publishedBackup{files: []string{replacement}, metadata: replacementMetadata}
	s.published = map[string]publishedBackup{ofs: published}
	if err := os.WriteFile(replacement, []byte("corrupted archive"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.deleteDescBackup(events, "synthetic", ofs); err == nil {
		t.Fatal("rotation accepted an invalid replacement")
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatalf("previous archive lost: %v", err)
	}

	writeTestPair(t, dir, "owned", snapshot)
	s.published[ofs] = published
	if err := s.deleteDescBackup(events, "synthetic", ofs); err != nil {
		t.Fatal(err)
	}
	assertAbsent(t, old)
	assertAbsent(t, old+".json")
	for _, name := range []string{other, other + ".json", replacement, replacement + ".json"} {
		if _, err := os.Stat(name); err != nil {
			t.Fatalf("expected %q to remain: %v", name, err)
		}
	}
}

func TestAuditReportsCorruptionAndMissingMetadata(t *testing.T) {
	s := testSFTP(t)
	s.backupPath = t.TempDir()
	now := time.Now()
	archive := writeTestPair(t, s.backupPath, "owned", now)
	if err := os.WriteFile(archive, []byte("synthetic archivE"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListBackups(""); err == nil {
		t.Fatal("audit accepted a same-size archive with different bytes")
	}
	if err := os.Remove(archive + ".json"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListBackups(""); err == nil {
		t.Fatal("audit accepted a missing sidecar")
	}
	s.auditMetadataSince = now.Add(time.Hour)
	if _, err := s.ListBackups(""); err != nil {
		t.Fatalf("audit rejected a legacy archive: %v", err)
	}
}

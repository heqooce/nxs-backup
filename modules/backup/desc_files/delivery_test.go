package desc_files

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/nixys/nxs-backup/interfaces"
	"github.com/nixys/nxs-backup/modules/logger"
	"github.com/nixys/nxs-backup/modules/metrics"
)

type snapshotSink struct {
	interfaces.Storage
	data []byte
	fail bool
}

func (s *snapshotSink) DeliverSnapshot(_ chan logger.LogRecord, _ string, obj interfaces.DumpObject, _, _ string) error {
	data, err := os.ReadFile(obj.TmpFile)
	if err != nil {
		return err
	}
	s.data = data
	if s.fail {
		return errors.New("simulated delivery error")
	}
	return nil
}

func TestDirectDeliveryCleanup(t *testing.T) {
	for _, fail := range []bool{false, true} {
		dir := t.TempDir()
		src := filepath.Join(dir, "latestbackup.tsbak")
		if err := os.WriteFile(src, []byte("tableau"), 0600); err != nil {
			t.Fatal(err)
		}
		sink := &snapshotSink{fail: fail}
		j, err := Init(JobParams{Name: "test", Metrics: metrics.InitData(metrics.DataOpts{}), Storages: interfaces.Storages{sink}, Sources: []SourceParams{{Name: "files", Direct: true, Targets: []string{src}}}})
		if err != nil {
			t.Fatal(err)
		}
		err = j.DoBackup(make(chan logger.LogRecord, 32), dir)
		if (err != nil) != fail || string(sink.data) != "tableau" {
			t.Fatalf("delivery: %v, data %q", err, sink.data)
		}
		if err := j.CleanupTmpData(); err != nil {
			t.Fatal(err)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 || entries[0].Name() != "latestbackup.tsbak" {
			t.Fatal(entries, err)
		}
		if data, err := os.ReadFile(src); err != nil || string(data) != "tableau" {
			t.Fatal("original changed", err)
		}
	}
}

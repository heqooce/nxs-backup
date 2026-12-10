package interfaces

import (
	"io"
	"os"
	"path"
	"time"

	"github.com/hashicorp/go-multierror"

	"github.com/nixys/nxs-backup/misc"
	"github.com/nixys/nxs-backup/modules/backend/targz"
	"github.com/nixys/nxs-backup/modules/logger"
	"github.com/nixys/nxs-backup/modules/metrics"
	"github.com/nixys/nxs-backup/modules/storage"
)

type TargetFiles struct {
	List    []string
	ListErr error
}

type TargetsOnStorages map[string]TargetFiles

type Storage interface {
	Clone() Storage
	Configure(storage.Params)
	DeliveryBackup(logCh chan logger.LogRecord, jobName, tmpBackupPath, ofs, bakType string) error
	DeleteOldBackups(logCh chan logger.LogRecord, ofsPart string, job Job, full bool) error
	GetFileReader(string) (io.Reader, error)
	GetName() string
	IsLocal() int
	ListBackups(string) ([]string, error)
	Close() error
}

type snapshotStorage interface {
	DeliverSnapshot(logCh chan logger.LogRecord, jobName string, snapshot DumpObject, ofs, bakType string) error
}

type Storages []Storage

func (s Storages) RequiresSnapshotTime() bool {
	for _, st := range s {
		if _, ok := unwrapStorage(st).(snapshotStorage); ok {
			return true
		}
	}
	return false
}

func (s Storages) Len() int           { return len(s) }
func (s Storages) Less(i, j int) bool { return s[i].IsLocal() < s[j].IsLocal() }
func (s Storages) Swap(i, j int)      { s[i], s[j] = s[j], s[i] }

func (s Storages) DeleteOldBackups(logCh chan logger.LogRecord, j Job, ofsPath string) error {
	errs := new(multierror.Error)

	for _, st := range s {
		if ofsPath != "" {
			err := st.DeleteOldBackups(logCh, ofsPath, j, true)
			if err != nil {
				errs = multierror.Append(errs, err)
			}
		} else {
			for _, ofsPart := range j.GetTargetOfsList() {
				err := st.DeleteOldBackups(logCh, ofsPart, j, false)
				if err != nil {
					errs = multierror.Append(errs, err)
				}
			}
		}
	}
	return errs.ErrorOrNil()
}

func (s Storages) Delivery(logCh chan logger.LogRecord, job Job) error {
	errs := new(multierror.Error)
	if len(s) == 0 {
		return nil
	}
	configured, encryptionEnabled := s[0].(storageWithGPG)
	objects := job.GetDumpObjects()
	verifyFormat := encryptionEnabled || s.RequiresSnapshotTime()

	for ofs, dumpObj := range objects {
		if dumpObj.Delivered {
			continue
		}
		if verifyFormat && dumpObj.encryptionDir == "" {
			if err := targz.Validate(dumpObj.TmpFile); err != nil {
				logCh <- logger.Log(job.GetName(), "").Errorf("Invalid prepared archive %q: %v", dumpObj.TmpFile, err)
				errs = multierror.Append(errs, err)
				continue
			}
		}
		if encryptionEnabled && dumpObj.encryptionDir == "" {
			var err error
			dumpObj, err = encryptDumpObject(configured.encryptor, dumpObj)
			if err != nil {
				logCh <- logger.Log(job.GetName(), "").Errorf("GPG encryption for %q: %v", dumpObj.TmpFile, err)
				errs = multierror.Append(errs, err)
				continue
			}
			objects[ofs] = dumpObj
		}
		deliveryErrs := new(multierror.Error)
		startTime := time.Now()
		ok := float64(0)
		for _, st := range s {
			st = unwrapStorage(st)
			var err error
			if timed, ok := st.(snapshotStorage); ok {
				err = timed.DeliverSnapshot(logCh, job.GetName(), dumpObj, ofs, string(job.GetType()))
			} else {
				err = st.DeliveryBackup(logCh, job.GetName(), dumpObj.TmpFile, ofs, string(job.GetType()))
			}
			if err != nil {
				deliveryErrs = multierror.Append(deliveryErrs, err)
			}
		}
		if deliveryErrs.Len() == 0 {
			ok = float64(1)
		}
		job.SetOfsMetrics(ofs, map[string]float64{
			metrics.DeliveryOk:   ok,
			metrics.DeliveryTime: float64(time.Since(startTime).Nanoseconds() / 1e6),
		})
		if deliveryErrs.Len() < len(s) {
			job.SetDumpObjectDelivered(ofs)
		}
		errs = multierror.Append(errs, deliveryErrs.ErrorOrNil())
	}

	return errs.ErrorOrNil()
}

func (s Storages) ListBackups(ofs string) TargetsOnStorages {
	result := make(TargetsOnStorages)
	for _, st := range s {
		list, err := st.ListBackups(ofs)
		result[st.GetName()] = TargetFiles{
			List:    list,
			ListErr: err,
		}
	}

	return result
}

func (s Storages) CleanupTmpData(job Job) error {
	errs := new(multierror.Error)

	for _, dumpObj := range job.GetDumpObjects() {

		tmpBakFile := dumpObj.TmpFile
		if job.GetType() == misc.IncFiles {
			// cleanup tmp metadata files
			_ = os.Remove(path.Join(tmpBakFile + ".inc"))
			initFile := path.Join(tmpBakFile + ".init")
			if _, err := os.Stat(initFile); err == nil {
				_ = os.Remove(initFile)
			}
		}

		// cleanup tmp backup file
		if dumpObj.encryptionDir != "" {
			if err := os.RemoveAll(dumpObj.encryptionDir); err != nil {
				errs = multierror.Append(errs, err)
			}
			continue
		}
		if err := os.Remove(tmpBakFile); err != nil {
			errs = multierror.Append(errs, err)
		}
	}
	return errs.ErrorOrNil()
}

func (s Storages) Close() error {
	for _, st := range s {
		_ = st.Close()
	}
	return nil
}

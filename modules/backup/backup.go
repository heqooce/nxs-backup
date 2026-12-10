package backup

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"time"

	"github.com/hashicorp/go-multierror"

	"github.com/nixys/nxs-backup/interfaces"
	"github.com/nixys/nxs-backup/misc"
	"github.com/nixys/nxs-backup/modules/logger"
)

type RunResult struct {
	Attempted bool
	Delivered bool
	Snapshot  time.Time
}

func Perform(logCh chan logger.LogRecord, job interfaces.Job) (RunResult, error) {
	var result RunResult
	var errs *multierror.Error
	var tmpDirPath string

	if !job.NeedToMakeBackup() {
		logCh <- logger.Log(job.GetName(), "").Infof("According to the backup plan today new backups are not created for job %s", job.GetName())
		return result, nil
	}

	if job.GetStoragesCount() == 0 {
		logCh <- logger.Log(job.GetName(), "").Warn("There are no configured storages for job.")
		return result, nil
	}

	result.Attempted = true
	if !job.IsBackupSafety() {
		if err := job.DeleteOldBackups(logCh, ""); err != nil {
			errs = multierror.Append(errs, err)
		}
	}

	logCh <- logger.Log(job.GetName(), "").Info("Starting")

	if jobTmpDir := job.GetTempDir(); jobTmpDir != "" {
		tmpDirPath = path.Join(jobTmpDir, fmt.Sprintf("%s_%s", job.GetType(), misc.GetDateTimeNow("")))
		err := os.MkdirAll(tmpDirPath, os.ModePerm)
		if err != nil {
			logCh <- logger.Log(job.GetName(), "").Errorf("Job `%s` failed. Unable to create tmp dir with next error: %s", job.GetName(), err)
			errs = multierror.Append(errs, err)
			return result, errs.ErrorOrNil()
		}
	}

	if err := job.DoBackup(logCh, tmpDirPath); err != nil {
		errs = multierror.Append(errs, err)
	} else {
		objects := job.GetDumpObjects()
		result.Delivered = len(objects) > 0
		for _, target := range job.GetTargetOfsList() {
			if _, exists := objects[target]; !exists {
				result.Delivered = false
			}
		}
		allSnapshotsKnown := true
		for _, object := range objects {
			result.Delivered = result.Delivered && object.Delivered
			if object.CreatedAt.IsZero() {
				allSnapshotsKnown = false
			} else if result.Snapshot.IsZero() || object.CreatedAt.Before(result.Snapshot) {
				result.Snapshot = object.CreatedAt
			}
		}
		if !result.Delivered || !allSnapshotsKnown {
			result.Snapshot = time.Time{}
		}
	}

	_ = job.CleanupTmpData()
	_ = filepath.Walk(tmpDirPath,
		func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}

			// try to delete empty dirs
			if info.IsDir() {
				_ = os.Remove(path)
			}
			return nil
		})
	// cleanup tmp dir
	_ = os.Remove(tmpDirPath)

	if job.IsBackupSafety() && errs.ErrorOrNil() == nil {
		if err := job.DeleteOldBackups(logCh, ""); err != nil {
			errs = multierror.Append(errs, err)
		}
	}

	logCh <- logger.Log(job.GetName(), "").Info("Finished")

	return result, errs.ErrorOrNil()
}

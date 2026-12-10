package start_backup

import (
	"fmt"
	"os"
	"path"
	"time"

	"github.com/hashicorp/go-multierror"
	"github.com/nightlyone/lockfile"

	"github.com/nixys/nxs-backup/interfaces"
	"github.com/nixys/nxs-backup/modules/backup"
	"github.com/nixys/nxs-backup/modules/logger"
	"github.com/nixys/nxs-backup/modules/metrics"
)

type Opts struct {
	InitErr     error
	Done        chan error
	EvCh        chan logger.LogRecord
	WaitPrev    time.Duration
	JobName     string
	Jobs        map[string]interfaces.Job
	FileJobs    interfaces.Jobs
	DBJobs      interfaces.Jobs
	ExtJobs     interfaces.Jobs
	MetricsData *metrics.Data
}

type startBackup struct {
	initErr     error
	done        chan error
	evCh        chan logger.LogRecord
	waitPrev    time.Duration
	jobName     string
	jobs        map[string]interfaces.Job
	fileJobs    interfaces.Jobs
	dbJobs      interfaces.Jobs
	extJobs     interfaces.Jobs
	metricsData *metrics.Data
}

func Init(o Opts) *startBackup {
	return &startBackup{
		initErr:     o.InitErr,
		done:        o.Done,
		evCh:        o.EvCh,
		waitPrev:    o.WaitPrev,
		jobName:     o.JobName,
		jobs:        o.Jobs,
		fileJobs:    o.FileJobs,
		dbJobs:      o.DBJobs,
		extJobs:     o.ExtJobs,
		metricsData: o.MetricsData,
	}
}

func (sb *startBackup) Run() {
	var (
		err  error
		errs *multierror.Error
	)

	defer func() { sb.done <- errs.ErrorOrNil() }()

	if sb.initErr != nil {
		errs = multierror.Append(errs, sb.initErr)
		sb.evCh <- logger.Log("", "").Errorf("Backup plan initialised with errors: %v", sb.initErr)
	}

	sb.evCh <- logger.Log("", "").Info("Backup starting.")

	lock, err := lockfile.New(path.Join(os.TempDir(), "nxs-backup.lck"))
	if err != nil {
		errs = multierror.Append(errs, err)
		return
	}
	waitUntil := time.Now().Add(time.Minute * sb.waitPrev)
	for {
		err = lock.TryLock()
		remaining := time.Until(waitUntil)
		if err == nil || remaining <= 0 {
			break
		}
		time.Sleep(min(5*time.Second, remaining))
	}
	if err != nil {
		err = fmt.Errorf("cannot acquire backup lock: %w", err)
		sb.evCh <- logger.Log("", "").Error(err)
		errs = multierror.Append(errs, err)
		return
	}
	defer func() { _ = lock.Unlock() }()

	if sb.jobName == "external" || sb.jobName == "all" {
		if len(sb.extJobs) > 0 {
			sb.evCh <- logger.Log("", "").Info("Starting backup external jobs.")
			for _, job := range sb.extJobs {
				if err := sb.runJob(job); err != nil {
					errs = multierror.Append(errs, err)
				}
			}
		} else {
			sb.evCh <- logger.Log("", "").Info("No external jobs.")
		}
	}
	if sb.jobName == "databases" || sb.jobName == "all" {
		if len(sb.dbJobs) > 0 {
			sb.evCh <- logger.Log("", "").Info("Starting backup databases jobs.")
			for _, job := range sb.dbJobs {
				if err := sb.runJob(job); err != nil {
					errs = multierror.Append(errs, err)
				}
			}
		} else {
			sb.evCh <- logger.Log("", "").Info("No databases jobs.")
		}
	}
	if sb.jobName == "files" || sb.jobName == "all" {
		if len(sb.fileJobs) > 0 {
			sb.evCh <- logger.Log("", "").Info("Starting backup files jobs.")
			for _, job := range sb.fileJobs {
				if err := sb.runJob(job); err != nil {
					errs = multierror.Append(errs, err)
				}
			}
		} else {
			sb.evCh <- logger.Log("", "").Info("No files jobs.")
		}
	}

	if job, ok := sb.jobs[sb.jobName]; ok {
		if err = sb.runJob(job); err != nil {
			errs = multierror.Append(errs, err)
		}
	}

	sb.evCh <- logger.Log("", "").Infof("Backup finished.\n")
}

func (sb *startBackup) runJob(job interfaces.Job) error {
	started := time.Now()
	result, runErr := backup.Perform(sb.evCh, job)
	if !result.Attempted {
		return runErr
	}
	sb.metricsData.RecordRun(job.GetName(), started, time.Now(), result.Snapshot, result.Delivered, runErr == nil)
	if err := sb.metricsData.SaveFile(); err != nil {
		sb.evCh <- logger.Log(job.GetName(), "").Errorf("Save backup metrics: %v", err)
		return multierror.Append(runErr, err).ErrorOrNil()
	}
	return runErr
}

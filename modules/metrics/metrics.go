package metrics

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/nightlyone/lockfile"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/sirupsen/logrus"
	"github.com/vmihailenco/msgpack"

	"github.com/nixys/nxs-backup/misc"
)

const (
	AccessRetry = 3

	BackupOk        = "backup_ok"
	BackupTime      = "backup_time"
	BackupTimestamp = "backup_timestamp"
	BackupSize      = "size"
	UploadBytes     = "upload_bytes"
	UploadTotal     = "upload_total"
	DeliveryOk      = "delivery_ok"
	DeliveryTime    = "delivery_time"
	UpdateAvailable = "update_available"
)

type Data struct {
	Project             string
	Server              string
	NewVersionAvailable float64
	Enabled             bool

	Job  map[string]JobData
	Runs map[string]JobRun

	metricsFile  string
	textfilePath string
	expectations []JobExpectation
}

type JobData struct {
	JobName       string
	JobType       misc.BackupType
	TargetMetrics map[string]TargetData
}

type TargetData struct {
	Source string
	Target string
	Values map[string]float64
}

type DataOpts struct {
	TextfilePath        string
	Expectations        []JobExpectation
	Project             string
	Server              string
	MetricsFile         string
	NewVersionAvailable float64
	Enabled             bool
}

// InitData initializes the metrics data by
// creating a new Data instance with the provided options.
func InitData(opts DataOpts) *Data {
	return &Data{
		Project:             opts.Project,
		Server:              opts.Server,
		NewVersionAvailable: opts.NewVersionAvailable,
		Enabled:             opts.Enabled,
		Job:                 make(map[string]JobData),
		metricsFile:         opts.MetricsFile,
		textfilePath:        opts.TextfilePath,
		expectations:        opts.Expectations,
	}
}

func (md *Data) MetricFilePath() string {
	return md.metricsFile
}

func (md *Data) RegisterJob(jd JobData) *Data {
	md.Job[jd.JobName] = jd
	return md
}

func (md *Data) UploadProgress(job, ofs string, sent, total int64) error {
	if md == nil || !md.Enabled {
		return nil
	}
	target, ok := md.Job[job].TargetMetrics[ofs]
	if !ok || target.Values == nil {
		return nil
	}
	target.Values[UploadBytes] = float64(sent)
	target.Values[UploadTotal] = float64(total)
	return md.SaveFile()
}

func (md *Data) SaveFile() error {
	//skip if metrics disabled
	if !md.Enabled {
		return nil
	}

	lockPath, err := filepath.Abs(md.metricsFile + ".lock")
	if err != nil {
		return err
	}
	lock, err := lockfile.New(lockPath)
	if err != nil {
		return err
	}
	for i := 0; i < AccessRetry; i++ {
		if err = lock.TryLock(); err == nil {
			break
		}
		if i+1 < AccessRetry {
			time.Sleep(time.Second)
		}
	}
	if err != nil {
		return fmt.Errorf("lock metrics file: %w", err)
	}
	defer lock.Unlock()

	od, err := readFile(md.metricsFile)
	if err != nil {
		return err
	}

	// Preserve per-target samples when only a subset of configured jobs ran.
	for jobName, job := range od.Job {
		current, ok := md.Job[jobName]
		if !ok {
			md.Job[jobName] = job
			continue
		}
		for target, previous := range job.TargetMetrics {
			if active, exists := current.TargetMetrics[target]; exists && len(active.Values) == 0 {
				current.TargetMetrics[target] = previous
			}
		}
	}
	md.mergeRuns(od.Runs)
	if md.textfilePath != "" {
		md.initializeWindows(md.expectations, time.Now())
	}

	f, err := os.CreateTemp(filepath.Dir(md.metricsFile), ".nxs-metrics-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = msgpack.NewEncoder(f).Encode(md)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), md.metricsFile); err != nil {
		return err
	}
	if md.textfilePath == "" {
		return nil
	}

	// Publish the merged snapshot before releasing the state lock.
	exporter := InitExporter(ExporterOpts{
		Project: md.Project, Server: md.Server, Expectations: md.expectations, Log: logrus.New(),
	})
	exporter.snapshot = md
	registry := prometheus.NewRegistry()
	if err := registry.Register(exporter); err != nil {
		return err
	}
	return prometheus.WriteToTextfile(md.textfilePath, registry)
}

func readFile(path string) (*Data, error) {
	var (
		f   *os.File
		d   Data
		err error
	)

	retry := AccessRetry
	for retry > 0 {
		f, err = os.Open(path)
		if errors.Is(err, os.ErrNotExist) {
			return &d, nil
		}
		if err != nil {
			time.Sleep(1 * time.Second)
			retry--
		} else {
			break
		}
	}
	if err != nil {
		return &d, err
	}
	defer func() { _ = f.Close() }()

	dec := msgpack.NewDecoder(f)
	err = dec.Decode(&d)
	if errors.Is(err, io.EOF) {
		err = nil
		d.Job = make(map[string]JobData)
	}
	return &d, err
}

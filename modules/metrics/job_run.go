package metrics

import "time"

type JobExpectation struct {
	Name   string
	MaxAge time.Duration
}

type JobRun struct {
	MonitoringSince float64
	FirstAttempt    float64
	LastFinished    float64
	LastSuccess     float64
	LastSnapshot    float64
	Success         bool
}

// StartMonitoring persists the initial freshness window before the exporter serves metrics.
func (md *Data) StartMonitoring(jobs []JobExpectation, now time.Time) error {
	if md.initializeWindows(jobs, now) || md.textfilePath != "" {
		return md.SaveFile()
	}
	return nil
}

func (md *Data) initializeWindows(jobs []JobExpectation, now time.Time) bool {
	if md.Runs == nil {
		md.Runs = make(map[string]JobRun)
	}
	changed := false
	for _, job := range jobs {
		if job.Name == "" || job.MaxAge <= 0 {
			continue
		}
		run := md.Runs[job.Name]
		if run.MonitoringSince == 0 {
			run.MonitoringSince = unixSeconds(now)
			md.Runs[job.Name] = run
			changed = true
		}
	}
	return changed
}

func (md *Data) RecordRun(job string, started, finished, snapshot time.Time, delivered, success bool) {
	if md.Runs == nil {
		md.Runs = make(map[string]JobRun)
	}
	state := md.Runs[job]
	if state.FirstAttempt == 0 {
		state.FirstAttempt = unixSeconds(started)
	}
	state.LastFinished = unixSeconds(finished)
	state.Success = success
	if delivered {
		state.LastSuccess = state.LastFinished
		if !snapshot.IsZero() {
			state.LastSnapshot = max(state.LastSnapshot, unixSeconds(snapshot))
		}
	}
	md.Runs[job] = state
}

func (md *Data) mergeRuns(previous map[string]JobRun) {
	if md.Runs == nil {
		md.Runs = make(map[string]JobRun)
	}
	for name, old := range previous {
		current, exists := md.Runs[name]
		if !exists {
			md.Runs[name] = old
			continue
		}
		if old.MonitoringSince > 0 && (current.MonitoringSince == 0 || old.MonitoringSince < current.MonitoringSince) {
			current.MonitoringSince = old.MonitoringSince
		}
		if old.LastFinished > current.LastFinished {
			current.LastFinished = old.LastFinished
			current.Success = old.Success
		}
		if old.FirstAttempt > 0 && (current.FirstAttempt == 0 || old.FirstAttempt < current.FirstAttempt) {
			current.FirstAttempt = old.FirstAttempt
		}
		current.LastSuccess = max(current.LastSuccess, old.LastSuccess)
		current.LastSnapshot = max(current.LastSnapshot, old.LastSnapshot)
		md.Runs[name] = current
	}
}

func unixSeconds(stamp time.Time) float64 {
	return float64(stamp.Unix()) + float64(stamp.Nanosecond())/1e9
}

func (j JobRun) freshnessReference(exporterStarted float64) float64 {
	switch {
	case j.LastSnapshot != 0:
		return j.LastSnapshot
	case j.LastSuccess != 0:
		return j.LastSuccess
	case j.FirstAttempt != 0 && j.MonitoringSince != 0:
		return min(j.FirstAttempt, j.MonitoringSince)
	case j.FirstAttempt != 0:
		return j.FirstAttempt
	case j.MonitoringSince != 0:
		return j.MonitoringSince
	default:
		return exporterStarted
	}
}

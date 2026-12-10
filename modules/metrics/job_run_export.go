package metrics

import "github.com/prometheus/client_golang/prometheus"

var metricsReadSuccess = prometheus.NewDesc(
	"nxs_backup_metrics_read_success", "Whether the exporter could read persisted backup metrics",
	[]string{"project", "server"}, nil,
)

var runDescriptors = map[string]*prometheus.Desc{
	"last_run_success":                      runMetric("last_run_success", "Whether the last completed run succeeded"),
	"last_run_timestamp_seconds":            runMetric("last_run_timestamp_seconds", "Time the last backup run finished"),
	"last_success_timestamp_seconds":        runMetric("last_success_timestamp_seconds", "Time the last successful delivery run finished"),
	"last_snapshot_timestamp_seconds":       runMetric("last_snapshot_timestamp_seconds", "Time of the oldest target snapshot in the newest successfully delivered backup set, when recorded"),
	"max_age_seconds":                       runMetric("max_age_seconds", "Maximum configured age of a backup before it is stale"),
	"freshness_reference_timestamp_seconds": runMetric("freshness_reference_timestamp_seconds", "Snapshot time, successful delivery time or start of initial grace for freshness alerts"),
}

func runMetric(name, help string) *prometheus.Desc {
	return prometheus.NewDesc("nxs_backup_job_"+name, help, []string{"project", "server", "job_name"}, nil)
}

func (e *Exporter) collectRuns(data *Data, ch chan<- prometheus.Metric) {
	for name, expectation := range e.expectations {
		gauge := func(key string, value float64) {
			ch <- prometheus.MustNewConstMetric(runDescriptors[key], prometheus.GaugeValue, value, e.project, e.server, name)
		}
		state := data.Runs[name]
		if state.LastFinished > 0 {
			success := 0.0
			if state.Success {
				success = 1
			}
			gauge("last_run_success", success)
			gauge("last_run_timestamp_seconds", state.LastFinished)
		}
		if state.LastSuccess > 0 {
			gauge("last_success_timestamp_seconds", state.LastSuccess)
		}
		if state.LastSnapshot > 0 {
			gauge("last_snapshot_timestamp_seconds", state.LastSnapshot)
		}
		if expectation.MaxAge > 0 {
			gauge("max_age_seconds", expectation.MaxAge.Seconds())
			gauge("freshness_reference_timestamp_seconds", state.freshnessReference(e.startedAt))
		}
	}
}

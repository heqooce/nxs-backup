package metrics

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/sirupsen/logrus"
)

func TestJobHistorySurvivesFailedRunAndAnotherJob(t *testing.T) {
	file := filepath.Join(t.TempDir(), "metrics")
	process := func() *Data {
		return InitData(DataOpts{Enabled: true, MetricsFile: file})
	}
	save := func(data *Data) {
		t.Helper()
		if err := data.SaveFile(); err != nil {
			t.Fatal(err)
		}
	}

	first := process()
	first.RecordRun("synthetic-db", time.Unix(100, 0), time.Unix(110, 0), time.Unix(101, 0), true, true)
	save(first)
	failed := process()
	failed.RecordRun("synthetic-db", time.Unix(200, 0), time.Unix(210, 0), time.Time{}, false, false)
	save(failed)
	other := process()
	other.RecordRun("synthetic-files", time.Unix(300, 0), time.Unix(310, 0), time.Time{}, true, true)
	save(other)

	result, err := readFile(file)
	if err != nil {
		t.Fatal(err)
	}
	state := result.Runs["synthetic-db"]
	if state.FirstAttempt != 100 || state.LastFinished != 210 || state.LastSnapshot != 101 || state.LastSuccess != 110 || state.Success {
		t.Fatalf("unexpected job state after failed run: %+v", state)
	}
}

func TestExporterUsesGraceForNewJob(t *testing.T) {
	e := InitExporter(ExporterOpts{
		Log:            logrus.New(),
		MetricFilePath: filepath.Join(t.TempDir(), "metrics"),
		Project:        "synthetic",
		Server:         "test-node",
		Expectations:   []JobExpectation{{Name: "synthetic-db", MaxAge: 26 * time.Hour}},
	})
	e.startedAt = 12345
	registry := prometheus.NewRegistry()
	registry.MustRegister(e)
	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	seenReference := false
	for _, family := range families {
		switch family.GetName() {
		case "nxs_backup_job_last_run_success":
			t.Fatal("an unrun job must not be reported as failed")
		case "nxs_backup_job_freshness_reference_timestamp_seconds":
			metric := family.Metric[0]
			if metric.GetGauge().GetValue() != 12345 {
				t.Fatalf("unexpected grace reference: %v", metric)
			}
			labels := map[string]string{}
			for _, label := range metric.Label {
				labels[label.GetName()] = label.GetValue()
			}
			if labels["server"] != "test-node" || labels["job_name"] != "synthetic-db" {
				t.Fatalf("missing source labels: %v", labels)
			}
			seenReference = true
		}
	}
	if !seenReference {
		t.Fatal("freshness reference metric is missing")
	}
}

func TestInitialFreshnessWindowSurvivesExporterRestart(t *testing.T) {
	file := filepath.Join(t.TempDir(), "metrics")
	expectations := []JobExpectation{{Name: "synthetic", MaxAge: time.Hour}}
	for _, now := range []int64{1000, 2000} {
		process := InitData(DataOpts{Enabled: true, MetricsFile: file})
		if err := process.StartMonitoring(expectations, time.Unix(now, 0)); err != nil {
			t.Fatal(err)
		}
	}
	data, err := readFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if got := data.Runs["synthetic"].freshnessReference(2000); got != 1000 {
		t.Fatalf("freshness deadline moved on exporter restart: got %v, want 1000", got)
	}
}

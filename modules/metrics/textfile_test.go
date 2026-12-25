package metrics

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTextfileLifecycle(t *testing.T) {
	dir := t.TempDir()
	opts := DataOpts{
		Enabled: true, Project: "test", Server: "node",
		MetricsFile: filepath.Join(dir, "state"), TextfilePath: filepath.Join(dir, "backup.prom"),
		Expectations: []JobExpectation{{Name: "db", MaxAge: time.Hour}, {Name: "files"}},
	}
	check := func(samples ...string) {
		t.Helper()
		b, err := os.ReadFile(opts.TextfilePath)
		if err != nil {
			t.Fatal(err)
		}
		for _, sample := range samples {
			if !strings.Contains(string(b), sample+"\n") {
				t.Fatalf("missing %s in %s", sample, b)
			}
		}
	}
	const db = `{job_name="db",project="test",server="node"} `
	if err := InitData(opts).StartMonitoring(opts.Expectations, time.Unix(100, 0)); err != nil {
		t.Fatal(err)
	}
	check("nxs_backup_job_freshness_reference_timestamp_seconds"+db+"100", "nxs_backup_job_max_age_seconds"+db+"3600")
	save := func(name string, ts int64, ok bool) {
		t.Helper()
		data := InitData(opts)
		now := time.Unix(ts, 0)
		data.RecordRun(name, now, now, time.Time{}, ok, ok)
		if err := data.SaveFile(); err != nil {
			t.Fatal(err)
		}
	}
	save("db", 200, true)
	save("files", 250, true)
	save("db", 300, false)
	check("nxs_backup_job_last_run_success"+db+"0", "nxs_backup_job_last_success_timestamp_seconds"+db+"200",
		`nxs_backup_job_last_run_success{job_name="files",project="test",server="node"} 1`)
	if err := os.WriteFile(opts.MetricsFile, []byte{0xc1}, 0600); err != nil {
		t.Fatal(err)
	}
	if err := InitData(opts).SaveFile(); err == nil {
		t.Fatal("expected invalid state error")
	}
	check("nxs_backup_job_last_success_timestamp_seconds" + db + "200")
}

func TestUploadProgressTextfile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.prom")
	d := InitData(DataOpts{Enabled: true, MetricsFile: filepath.Join(dir, "state"), TextfilePath: path})
	d.RegisterJob(JobData{JobName: "job", TargetMetrics: map[string]TargetData{"file": {Values: map[string]float64{}}}})
	if err := d.UploadProgress("job", "file", 42, 100); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"nxs_backup_sftp_upload_read_bytes{", "nxs_backup_sftp_upload_size_bytes{"} {
		if !strings.Contains(string(data), key) {
			t.Fatal(string(data))
		}
	}
}

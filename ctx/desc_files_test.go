package ctx

import (
	"os"
	"path/filepath"
	"testing"

	conf "github.com/nixys/nxs-go-conf"
)

func TestDescFilesTarConfig(t *testing.T) {
	for _, tc := range []struct {
		option string
		direct bool
	}{
		{"", false}, {"    tar: true\n", false}, {"    tar: false\n", true},
	} {
		file := filepath.Join(t.TempDir(), "job.conf")
		data := "job_name: test\ntype: desc_files\nsources:\n  - name: files\n    targets: [/data/test.tsbak]\n    gzip: false\n" + tc.option
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		var j jobConf
		if err := conf.Load(&j, conf.Settings{ConfPath: file, ConfType: conf.ConfigTypeYAML, UnknownDeny: true}); err != nil {
			t.Fatal(err)
		}
		if len(j.Sources) != 1 {
			t.Fatal("expected one source")
		}
		tar := j.Sources[0].Tar
		if (tar != nil && !*tar) != tc.direct {
			t.Errorf("unexpected tar mode for %q", tc.option)
		}
	}
}

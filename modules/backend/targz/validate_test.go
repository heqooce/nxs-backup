package targz

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func TestValidateRejectsTruncatedGzip(t *testing.T) {
	var compressed bytes.Buffer
	w := gzip.NewWriter(&compressed)
	if _, err := w.Write([]byte("synthetic backup")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(t.TempDir(), "synthetic.sql.gz")
	if err := os.WriteFile(name, compressed.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Validate(name); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, compressed.Bytes()[:compressed.Len()-4], 0600); err != nil {
		t.Fatal(err)
	}
	if err := Validate(name); err == nil {
		t.Fatal("truncated GZIP accepted")
	}
}

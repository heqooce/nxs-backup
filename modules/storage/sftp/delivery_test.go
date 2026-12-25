package sftp

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	sftplib "github.com/pkg/sftp"

	"github.com/nixys/nxs-backup/misc"
)

func TestPublishArchiveKeepsJSONOnVerificationFailure(t *testing.T) {
	local, remote := t.TempDir(), t.TempDir()
	const name = "synthetic-2026-12-07_18-30_UTC.sql.gz"
	source := filepath.Join(local, name)
	destination := filepath.Join(remote, name)
	if err := os.WriteFile(source, []byte("synthetic archive"), 0600); err != nil {
		t.Fatal(err)
	}
	stamp := time.Date(2026, 12, 7, 18, 30, 20, 0, time.UTC)
	metadata, err := makeMetadata(source, stamp)
	if err != nil {
		t.Fatal(err)
	}
	metadata.Size++
	data, err := json.Marshal(metadata)
	if err != nil {
		t.Fatal(err)
	}

	store := testSFTP(t)

	part := destination + ".json.part"
	if err := os.WriteFile(part, []byte("simulated concurrent metadata upload"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := store.publishArchive(destination, source, data, metadata, &uploadStream{digest: sha256.New()}); err == nil {
		t.Fatal("expected metadata upload to fail")
	}
	assertAbsent(t, destination+".part")
	assertAbsent(t, destination)
	if err := os.Remove(part); err != nil {
		t.Fatal(err)
	}

	if err := store.publishArchive(destination, source, data, metadata, &uploadStream{digest: sha256.New()}); err == nil {
		t.Fatal("expected size mismatch")
	}
	if _, err := os.Stat(destination + ".json"); err != nil {
		t.Fatalf("diagnostic metadata is missing: %v", err)
	}
	assertAbsent(t, destination+".part")
	assertAbsent(t, destination)

	if _, err := store.ListBackups(remote); err != nil {
		t.Fatalf("JSON should be allowed during upload grace: %v", err)
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(destination+".json", old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ListBackups(remote); err == nil {
		t.Fatal("orphaned JSON was not detected")
	}

	if err := os.Remove(destination + ".json"); err != nil {
		t.Fatal(err)
	}
	metadata.Size--
	data, err = json.Marshal(metadata)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.publishArchive(destination, source, data, metadata, &uploadStream{digest: sha256.New()}); err != nil {
		t.Fatal(err)
	}
	if err := store.verifyArchive(destination, metadata); err != nil {
		t.Fatal(err)
	}
	assertAbsent(t, destination+".part")
}

func assertAbsent(t *testing.T, name string) {
	t.Helper()
	if _, err := os.Stat(name); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected %q to be absent: %v", name, err)
	}
}

func TestMetadataUsesConfiguredTimeZone(t *testing.T) {
	previous := misc.BackupTimeZone
	misc.BackupTimeZone = time.FixedZone("Europe/Moscow", 3*60*60)
	t.Cleanup(func() { misc.BackupTimeZone = previous })

	stamp := time.Date(2026, 12, 7, 18, 30, 20, 0, time.UTC)
	name := filepath.Join(t.TempDir(), "synthetic-2026-12-07_21-30.sql.gz")
	if err := os.WriteFile(name, []byte("synthetic backup"), 0600); err != nil {
		t.Fatal(err)
	}
	metadata, err := makeMetadata(name, stamp)
	if err != nil {
		t.Fatal(err)
	}
	if metadata.TimeZone != "Europe/Moscow" || metadata.CreatedTimestamp != float64(stamp.Unix()) {
		t.Fatalf("unexpected time metadata: %+v", metadata)
	}
}

func testSFTP(t *testing.T) *SFTP {
	t.Helper()
	serverConn, clientConn := net.Pipe()
	t.Cleanup(func() { _ = serverConn.Close(); _ = clientConn.Close() })
	server, err := sftplib.NewServer(serverConn)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = server.Serve() }()
	t.Cleanup(func() { _ = server.Close() })
	client, err := sftplib.NewClientPipe(clientConn, clientConn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return &SFTP{client: client, uploadGrace: time.Hour}

}

func TestUploadModes(t *testing.T) {
	for _, mode := range []string{"sha256", "size", "sample"} {
		t.Run(mode, func(t *testing.T) {
			s := testSFTP(t)
			s.verifyMode = mode
			src := filepath.Join(t.TempDir(), "test.bin")
			dst := filepath.Join(t.TempDir(), "remote.bin")
			content := make([]byte, 2*sampleBlock+17)
			if err := os.WriteFile(src, content, 0600); err != nil {
				t.Fatal(err)
			}
			m, err := makeMetadata(src, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			data, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			upload := func() error { return s.publishArchive(dst, src, data, m, &uploadStream{digest: sha256.New()}) }
			content[0] = 1
			if err := os.WriteFile(src, content, 0600); err != nil {
				t.Fatal(err)
			}
			if upload() == nil {
				t.Fatal("accepted changed source")
			}
			assertAbsent(t, dst+".part")
			assertAbsent(t, dst)
			content[0] = 0
			if err := os.WriteFile(src, content, 0600); err != nil {
				t.Fatal(err)
			}
			if err := upload(); err != nil {
				t.Fatal(err)
			}
			content[0] = 1
			if err := os.WriteFile(dst, content, 0600); err != nil {
				t.Fatal(err)
			}
			if upload() == nil {
				t.Fatal("accepted conflicting final destination")
			}
			if s.verifyArchive(dst, m) == nil {
				t.Fatal("audit missed corruption")
			}
		})
	}
}

func TestVerifyUploadPolicy(t *testing.T) {
	s := testSFTP(t)
	file := filepath.Join(t.TempDir(), "archive")
	content := make([]byte, 20*sampleBlock)
	if err := os.WriteFile(file, content, 0600); err != nil {
		t.Fatal(err)
	}
	m, err := makeMetadata(file, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	stream := uploadStream{digest: sha256.New(), samples: samplePlan(m.Size)}
	stream.Write(content)
	for _, tc := range []struct {
		offset int
		mode   string
		accept bool
	}{
		{0, "size", true}, {0, "sample", false}, {sampleBlock, "sample", true}, {sampleBlock, "sha256", false},
	} {
		s.verifyMode = tc.mode
		content[tc.offset] = 1
		if err := os.WriteFile(file, content, 0600); err != nil {
			t.Fatal(err)
		}
		content[tc.offset] = 0
		if err := s.verifyUpload(file, m, stream.samples); (err == nil) != tc.accept {
			t.Fatalf("%+v: %v", tc, err)
		}
	}
	if err := os.Truncate(file, 1); err != nil {
		t.Fatal(err)
	}
	s.verifyMode = "size"
	if s.verifyUpload(file, m, nil) == nil {
		t.Fatal("accepted wrong size")
	}
}

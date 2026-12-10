package sftp

import (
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
	if err := store.publishArchive(destination, source, data, metadata); err == nil {
		t.Fatal("expected metadata upload to fail")
	}
	assertAbsent(t, destination+".part")
	assertAbsent(t, destination)
	if err := os.Remove(part); err != nil {
		t.Fatal(err)
	}

	if err := store.publishArchive(destination, source, data, metadata); err == nil {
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
	if err := store.publishArchive(destination, source, data, metadata); err != nil {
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

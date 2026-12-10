package sftp

import (
	"crypto/ed25519"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func TestHostKeyMismatchReportsFingerprints(t *testing.T) {
	key := func(seedByte byte) ssh.PublicKey {
		seed := make([]byte, ed25519.SeedSize)
		seed[0] = seedByte
		pub, err := ssh.NewPublicKey(ed25519.NewKeyFromSeed(seed).Public())
		if err != nil {
			t.Fatal(err)
		}
		return pub
	}
	trusted, other := key(1), key(2)
	host := "synthetic.example.invalid:22"
	remote := &net.TCPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 22}
	file := filepath.Join(t.TempDir(), "known_hosts")
	if err := os.WriteFile(file, []byte(knownhosts.Line([]string{host}, trusted)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	check, err := knownhosts.New(file)
	if err != nil {
		t.Fatal(err)
	}
	check = describeHostKeyMismatch(check)
	if err := check(host, remote, trusted); err != nil {
		t.Fatalf("trusted key rejected: %v", err)
	}
	err = check(host, remote, other)
	if err == nil || !strings.Contains(err.Error(), ssh.FingerprintSHA256(trusted)) ||
		!strings.Contains(err.Error(), ssh.FingerprintSHA256(other)) {
		t.Fatalf("expected mismatch with both fingerprints, got %v", err)
	}
}

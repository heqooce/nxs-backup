package sftp

import (
	"errors"
	"fmt"
	"net"
	"strings"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func describeHostKeyMismatch(check ssh.HostKeyCallback) ssh.HostKeyCallback {
	return func(host string, remote net.Addr, offered ssh.PublicKey) error {
		err := check(host, remote, offered)
		var mismatch *knownhosts.KeyError
		if !errors.As(err, &mismatch) || len(mismatch.Want) == 0 {
			return err
		}
		trusted := make([]string, 0, len(mismatch.Want))
		for _, entry := range mismatch.Want {
			trusted = append(trusted, entry.Key.Type()+" "+ssh.FingerprintSHA256(entry.Key))
		}
		return fmt.Errorf("%w for %s: offered %s %s; trusted %s",
			err, host, offered.Type(), ssh.FingerprintSHA256(offered), strings.Join(trusted, ", "))
	}
}

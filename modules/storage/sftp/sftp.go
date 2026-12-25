package sftp

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/nixys/nxs-backup/interfaces"
	"github.com/nixys/nxs-backup/misc"
	"github.com/nixys/nxs-backup/modules/logger"
	. "github.com/nixys/nxs-backup/modules/storage"
)

type SFTP struct {
	verifyMode         string
	progress           func(job, ofs string, sent, total int64) error
	auditMetadataSince time.Time
	published          map[string]publishedBackup
	client             *sftp.Client
	name               string
	backupPath         string
	rateLimit          int64
	rotateEnabled      bool
	uploadGrace        time.Duration
	Retention
}

type Opts struct {
	KnownHostsFile   string
	HostKeyAlgorithm string
	User             string
	Host             string
	Port             int
	Password         string
	KeyFile          string
	ConnectTimeout   time.Duration
}

func Init(name string, opts Opts, rl int64) (*SFTP, error) {

	if opts.KnownHostsFile == "" {
		return nil, fmt.Errorf("known_hosts_file is required for SFTP storage %q", name)
	}
	hostKeyCheck, err := knownhosts.New(opts.KnownHostsFile)
	if err != nil {
		return nil, fmt.Errorf("load SFTP known_hosts_file: %w", err)
	}
	sshConfig := &ssh.ClientConfig{
		User:            opts.User,
		Auth:            []ssh.AuthMethod{},
		HostKeyCallback: describeHostKeyMismatch(hostKeyCheck),
		Timeout:         opts.ConnectTimeout * time.Second,
		ClientVersion:   "SSH-2.0-" + "nxs-backup/" + misc.VERSION,
	}

	if opts.HostKeyAlgorithm != "" {
		if !slices.Contains(ssh.SupportedAlgorithms().HostKeys, opts.HostKeyAlgorithm) {
			return nil, fmt.Errorf("unsupported SFTP host_key_algorithm %q", opts.HostKeyAlgorithm)
		}
		sshConfig.HostKeyAlgorithms = []string{opts.HostKeyAlgorithm}
	}

	if opts.Password != "" {
		sshConfig.Auth = append(sshConfig.Auth, ssh.Password(opts.Password))
	}

	// Load key file if specified
	if opts.KeyFile != "" {
		key, err := os.ReadFile(opts.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("Failed to init '%s' SFTP storage. Error: %v ", name, fmt.Errorf("failed to read private key file: %w", err))
		}
		signer, err := ssh.ParsePrivateKey(key)
		if err != nil {
			return nil, fmt.Errorf("Failed to init '%s' SFTP storage. Error: %v ", name, fmt.Errorf("failed to parse private key file: %w", err))
		}
		sshConfig.Auth = append(sshConfig.Auth, ssh.PublicKeys(signer))
	}

	sshConn, err := ssh.Dial("tcp", net.JoinHostPort(opts.Host, strconv.Itoa(opts.Port)), sshConfig)
	if err != nil {
		return nil, fmt.Errorf("Failed to init '%s' SFTP storage. Error: %v ", name, fmt.Errorf("couldn't connect SSH: %w", err))
	}

	sftpClient, err := sftp.NewClient(sshConn)
	if err != nil {
		_ = sshConn.Close()
		return nil, fmt.Errorf("Failed to init '%s' SFTP storage. Error: %v ", name, fmt.Errorf("couldn't initialise SFTP: %w", err))
	}

	return &SFTP{
		name:      name,
		client:    sftpClient,
		rateLimit: rl,
	}, nil

}

func (s *SFTP) Configure(p Params) {
	s.verifyMode = p.VerifyMode
	if s.verifyMode == "" {
		s.verifyMode = "sha256"
	}
	s.progress = p.Progress
	s.backupPath = p.BackupPath
	s.rateLimit = p.RateLimit
	s.rotateEnabled = p.RotateEnabled
	s.Retention = p.Retention
	s.auditMetadataSince = p.AuditMetadataSince
	s.published = make(map[string]publishedBackup)
	s.uploadGrace = p.UploadGrace
	if s.uploadGrace <= 0 {
		s.uploadGrace = 6 * time.Hour
	}
}

func (s *SFTP) IsLocal() int { return 0 }

func (s *SFTP) DeliveryBackup(logCh chan logger.LogRecord, jobName, tmpBackupFile, ofs, bakType string) error {
	return s.DeliverSnapshot(logCh, jobName, interfaces.DumpObject{TmpFile: tmpBackupFile}, ofs, bakType)
}

func (s *SFTP) DeleteOldBackups(logCh chan logger.LogRecord, ofsPart string, job interfaces.Job, full bool) error {
	if !s.rotateEnabled {
		logCh <- logger.Log(job.GetName(), s.name).Debugf("Backup rotate skipped by config.")
		return nil
	}

	if job.GetType() == misc.IncFiles {
		// Reinitialization runs before creating the next archive.
		if full {
			return nil
		}
		return s.deleteIncBackup(logCh, job.GetName(), ofsPart)
	} else {
		return s.deleteDescBackup(logCh, job.GetName(), ofsPart)
	}
}

func (s *SFTP) removeArchivePair(file string) error {
	if err := s.client.Remove(file); err != nil {
		return fmt.Errorf("delete archive %q: %w", file, err)
	}
	if err := s.client.Remove(file + ".json"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("delete metadata for %q: %w", file, err)
	}
	return nil
}

func (s *SFTP) rotationError(logCh chan logger.LogRecord, jobName string, err error) error {
	logCh <- logger.Log(jobName, s.name).Errorf("SFTP rotation: %v", err)
	return err
}

func (s *SFTP) deleteIncBackup(logCh chan logger.LogRecord, jobName, ofs string) error {
	if s.Months <= 0 {
		return nil
	}
	now := time.Now()
	cutoff := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()).AddDate(0, -s.Months, 0)
	root := path.Join(s.backupPath, ofs)
	years, err := s.client.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return s.rotationError(logCh, jobName, err)
	}
	for _, entry := range years {
		year, err := strconv.Atoi(entry.Name())
		if err != nil || len(entry.Name()) != 4 || year > cutoff.Year() || !entry.IsDir() {
			continue
		}
		dir := path.Join(root, entry.Name())
		months, err := s.client.ReadDir(dir)
		if err != nil {
			return s.rotationError(logCh, jobName, err)
		}
		for _, entry := range months {
			number, ok := strings.CutPrefix(entry.Name(), "month_")
			month, err := strconv.Atoi(number)
			if !ok || len(number) != 2 || err != nil || month < 1 || month > 12 || !entry.IsDir() {
				continue
			}
			if time.Date(year, time.Month(month), 1, 0, 0, 0, 0, now.Location()).Before(cutoff) {
				return s.rotationError(logCh, jobName, fmt.Errorf("rotation blocked for incremental backup %q: restore chain has not been validated", path.Join(dir, entry.Name())))
			}
		}
	}
	return nil
}

func (s *SFTP) GetFileReader(ofsPath string) (io.Reader, error) {
	f, err := s.client.Open(path.Join(s.backupPath, ofsPath))
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	var buf []byte
	buf, err = io.ReadAll(f)
	if err != nil {
		return nil, err
	}

	return bytes.NewReader(buf), err
}

func (s *SFTP) Close() error {
	return s.client.Close()
}

func (s *SFTP) Clone() interfaces.Storage {
	cl := *s
	cl.published = nil
	return &cl
}

func (s *SFTP) GetName() string {
	return s.name
}

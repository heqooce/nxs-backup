package sftp

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"time"

	"github.com/nixys/nxs-backup/interfaces"
	"github.com/nixys/nxs-backup/misc"
	"github.com/nixys/nxs-backup/modules/backend/files"
	"github.com/nixys/nxs-backup/modules/logger"
	"github.com/nixys/nxs-backup/modules/storage"
)

var timestampInName = regexp.MustCompile(`(^|[-_])([0-9]{4}-[0-9]{2}-[0-9]{2}_[0-9]{2}-[0-9]{2})(_UTC)?\.`)

type backupMetadata struct {
	Name             string  `json:"name"`
	CreatedTimestamp float64 `json:"created_timestamp"`
	TimeZone         string  `json:"time_zone"`
	SHA256           string  `json:"sha256"`
	Size             int64   `json:"size"`
	Node             string  `json:"node"`
}

type publishedBackup struct {
	files    []string
	metadata backupMetadata
	samples  []sample
}

func makeMetadata(file string, created time.Time) (backupMetadata, error) {
	var metadata backupMetadata
	if created.IsZero() {
		return metadata, fmt.Errorf("snapshot timestamp missing")
	}
	localSnapshot := misc.BackupTime(created)
	zone := localSnapshot.Location().String()
	if misc.BackupTimeZone == nil {
		zone, _ = localSnapshot.Zone()
	}
	name := path.Base(file)
	if match := timestampInName.FindStringSubmatch(name); match != nil {
		stamp := localSnapshot
		if match[3] == "_UTC" {
			stamp = stamp.UTC()
		}
		if stamp.Format(misc.BackupTimeLayout) != match[2] &&
			(match[3] != "" || stamp.In(time.Local).Format(misc.BackupTimeLayout) != match[2]) {
			return metadata, fmt.Errorf("timestamp in %q does not match snapshot time %s", name, created.Format(time.RFC3339))
		}
	}
	f, err := os.Open(file)
	if err != nil {
		return metadata, err
	}
	sum, size, err := checksum(f)
	if err := errors.Join(err, f.Close()); err != nil {
		return metadata, err
	}
	if size == 0 {
		return metadata, fmt.Errorf("prepared archive is empty")
	}
	node, err := os.Hostname()
	if err != nil {
		return metadata, err
	}
	if node == "" {
		return metadata, fmt.Errorf("empty local hostname")
	}
	return backupMetadata{
		Name:             name,
		CreatedTimestamp: float64(created.Unix()) + float64(created.Nanosecond())/1e9,
		TimeZone:         zone,
		SHA256:           sum, Size: size, Node: node,
	}, nil
}

func (s *SFTP) DeliverSnapshot(logCh chan logger.LogRecord, jobName string, snapshot interfaces.DumpObject, ofs, bakType string) (err error) {
	defer func() {
		if err != nil {
			logCh <- logger.Log(jobName, s.name).Errorf("SFTP delivery %q: %v", path.Base(snapshot.TmpFile), err)
		}
	}()
	var dst, incrementalMetadata string
	var links map[string]string
	if bakType == string(misc.IncFiles) {
		dst, incrementalMetadata, links, err = storage.GetIncBackupDstAndLinks(snapshot.TmpFile, ofs, s.backupPath)
	} else {
		dst, links, err = storage.GetDescBackupDstAndLinks(snapshot.TmpFile, ofs, s.backupPath, s.Retention)
	}
	if err != nil {
		return fmt.Errorf("resolve backup destination: %w", err)
	}
	if dst == "" {
		return fmt.Errorf("no backup destination for current retention schedule")
	}
	metadata, err := makeMetadata(snapshot.TmpFile, snapshot.CreatedAt)
	if err != nil {
		return fmt.Errorf("form backup metadata: %w", err)
	}
	data, err := json.Marshal(metadata)
	if err != nil {
		return fmt.Errorf("encode backup metadata: %w", err)
	}
	delete(s.published, ofs)
	published := []string{dst}
	logCh <- logger.Log(jobName, s.name).Infof("SFTP destination %q, verify_mode=%s, bytes=%d", dst, s.verifyMode, metadata.Size)
	stream := &uploadStream{digest: sha256.New()}
	if s.progress != nil {
		var last time.Time
		stream.progress = func(n int64) {
			if n != metadata.Size && time.Since(last) < time.Minute {
				return
			}
			last = time.Now()
			if err := s.progress(jobName, ofs, n, metadata.Size); err != nil {
				logCh <- logger.Log(jobName, s.name).Warnf("Save SFTP progress: %v", err)
			}
		}
	}
	if err := s.publishArchive(dst, snapshot.TmpFile, data, metadata, stream); err != nil {
		return err
	}
	for link, target := range links {
		if path.Dir(link) == path.Dir(incrementalMetadata) && incrementalMetadata != "" {
			continue
		}
		if err := s.publishJSON(link+".json", data); err != nil {
			return fmt.Errorf("publish archive link metadata: %w", err)
		}
		if err := s.link(target, link); err != nil {
			return fmt.Errorf("publish archive link: %w", err)
		}
		published = append(published, link)
	}
	if incrementalMetadata != "" {
		src, err := files.GetLimitedFileReader(snapshot.TmpFile+".inc", s.rateLimit)
		if err != nil {
			return fmt.Errorf("open incremental metadata: %w", err)
		}
		defer src.Close()
		if err := s.publishFile(incrementalMetadata, src, nil, true, false); err != nil {
			return fmt.Errorf("publish incremental metadata: %w", err)
		}
		for link, target := range links {
			if path.Dir(link) == path.Dir(incrementalMetadata) {
				if err := s.link(target, link); err != nil {
					return fmt.Errorf("publish incremental metadata link: %w", err)
				}
			}
		}
	}
	if s.published == nil {
		s.published = make(map[string]publishedBackup)
	}
	s.published[ofs] = publishedBackup{files: published, metadata: metadata, samples: stream.samples}
	logCh <- logger.Log(jobName, s.name).Infof("Verified SFTP backup %q", dst)
	return nil
}

func (s *SFTP) link(target, name string) error {
	current, err := s.client.ReadLink(name)
	if err == nil && current == target {
		return nil
	}
	return s.client.Symlink(target, name)
}

func (s *SFTP) publishArchive(dst, local string, data []byte, expected backupMetadata, stream *uploadStream) error {
	_, err := s.client.Lstat(dst)
	exists := err == nil
	if exists {
		if err := s.verifyArchive(dst, expected); err != nil {
			return fmt.Errorf("check existing archive: %w", err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("check archive destination: %w", err)
	}
	if err := s.publishJSON(dst+".json", data); err != nil {
		return fmt.Errorf("publish JSON metadata: %w", err)
	}
	if exists {
		return nil
	}
	src, err := files.GetLimitedFileReader(local, s.rateLimit)
	if err != nil {
		return fmt.Errorf("open prepared archive: %w", err)
	}
	defer src.Close()
	if s.verifyMode == "sample" {
		stream.samples = samplePlan(expected.Size)
	}
	if stream.progress != nil {
		stream.progress(0)
	}
	if err := s.publishFile(dst, io.TeeReader(src, stream), func(name string) error {
		if stream.pos != expected.Size || hex.EncodeToString(stream.digest.Sum(nil)) != expected.SHA256 {
			return fmt.Errorf("local archive changed during upload")
		}
		return s.verifyUpload(name, expected, stream.samples)
	}, false, true); err != nil {
		return fmt.Errorf("upload, verify or publish archive: %w", err)
	}
	return nil
}

func (s *SFTP) publishJSON(dst string, data []byte) error {
	verify := func(name string) error {
		f, err := s.client.Open(name)
		if err != nil {
			return err
		}
		got, err := io.ReadAll(io.LimitReader(f, int64(len(data))+1))
		if err := errors.Join(err, f.Close()); err != nil {
			return err
		}
		if !bytes.Equal(data, got) {
			return fmt.Errorf("JSON differs at %q", name)
		}
		return nil
	}
	if err := verify(dst); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return s.publishFile(dst, bytes.NewReader(data), verify, false, false)
}

func (s *SFTP) publishFile(dst string, source io.Reader, verify func(string) error, replace, archive bool) (err error) {
	if err := s.client.MkdirAll(path.Dir(dst)); err != nil {
		return err
	}
	part := dst + ".part"
	f, err := s.client.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			if cleanupErr := s.client.Remove(part); !errors.Is(cleanupErr, fs.ErrNotExist) {
				err = errors.Join(err, cleanupErr)
			}
		}
	}()
	if archive {
		_, err = f.ReadFromWithConcurrency(source, 16)
		if _, ok := s.client.HasExtension("fsync@openssh.com"); ok && err == nil {
			err = f.Sync()
		}
	} else {
		_, err = io.Copy(f, source)
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if verify != nil {
		if err := verify(part); err != nil {
			return err
		}
	}
	if replace {
		if _, err := s.client.Lstat(dst); err == nil {
			return s.client.PosixRename(part, dst)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return s.client.Rename(part, dst)
}

func (s *SFTP) verifyArchive(name string, expected backupMetadata) error {
	return s.checkArchive(name, expected, "sha256", nil)
}

func (s *SFTP) verifyUpload(name string, expected backupMetadata, blocks []sample) error {
	// A reused destination has no samples from this run. Keep full verification in sample mode.
	if s.verifyMode == "sample" && len(blocks) == 0 {
		return s.verifyArchive(name, expected)
	}
	return s.checkArchive(name, expected, s.verifyMode, blocks)
}

func (s *SFTP) checkArchive(name string, expected backupMetadata, mode string, blocks []sample) error {
	info, err := s.client.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%q is not a regular archive", name)
	}
	if info.Size() != expected.Size {
		return fmt.Errorf("size mismatch for %q", name)
	}
	if mode == "size" {
		return nil
	}
	f, err := s.client.Open(name)
	if err != nil {
		return err
	}
	if mode == "sample" {
		return errors.Join(checkSamples(f, blocks), f.Close())
	}
	sum, size, err := checksum(f)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	if size != expected.Size || sum != expected.SHA256 {
		return fmt.Errorf("size or SHA-256 mismatch for %q", name)
	}
	return nil
}

func checksum(r io.Reader) (string, int64, error) {
	hash := sha256.New()
	size, err := io.Copy(hash, r)
	return hex.EncodeToString(hash.Sum(nil)), size, err
}

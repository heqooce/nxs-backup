package sftp

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"time"
)

func (s *SFTP) readBackupMetadata(archive string) (backupMetadata, error) {
	file := archive + ".json"
	var metadata backupMetadata
	info, err := s.client.Lstat(file)
	if err != nil {
		return metadata, err
	}
	if !info.Mode().IsRegular() {
		return metadata, fmt.Errorf("metadata %q is not a regular file", file)
	}
	f, err := s.client.Open(file)
	if err != nil {
		return metadata, err
	}
	const limit = 8192
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err := errors.Join(err, f.Close()); err != nil {
		return metadata, err
	}
	if len(data) > limit {
		return metadata, fmt.Errorf("metadata %q is too large", file)
	}
	if err := json.Unmarshal(data, &metadata); err != nil {
		return metadata, fmt.Errorf("invalid JSON in %q: %w", file, err)
	}
	if metadata.Name != path.Base(archive) || !validMetadata(metadata) {
		return metadata, fmt.Errorf("invalid backup metadata in %q", file)
	}
	return metadata, nil
}

func validMetadata(metadata backupMetadata) bool {
	_, err := hex.DecodeString(metadata.SHA256)
	return err == nil && len(metadata.SHA256) == 64 &&
		metadata.Size > 0 && metadata.Node != "" && metadata.CreatedTimestamp > 0
}

func (s *SFTP) resolveArchive(root, file string) (string, error) {
	root, file = path.Clean(root), path.Clean(file)
	prefix := strings.TrimSuffix(root, "/") + "/"
	seen := make(map[string]bool)
	for {
		within := strings.HasPrefix(file, prefix)
		if root == "." {
			within = !path.IsAbs(file) && file != ".." && !strings.HasPrefix(file, "../")
		}
		if !within || seen[file] {
			return "", fmt.Errorf("archive link leaves %q or contains a cycle: %q", root, file)
		}
		seen[file] = true
		info, err := s.client.Lstat(file)
		if err != nil {
			return "", err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			return file, nil
		}
		target, err := s.client.ReadLink(file)
		if err != nil {
			return "", err
		}
		if !path.IsAbs(target) {
			target = path.Join(path.Dir(file), target)
		}
		file = path.Clean(target)
	}
}

func (s *SFTP) verifyPair(root, archive string, metadata backupMetadata, cache map[string]backupMetadata, verify func(string, backupMetadata) error) error {
	file, err := s.resolveArchive(root, archive)
	if err != nil {
		return err
	}
	if previous, ok := cache[file]; ok {
		if previous.Size != metadata.Size || previous.SHA256 != metadata.SHA256 {
			return fmt.Errorf("size or SHA-256 mismatch for %q", archive)
		}
		return nil
	}
	if err := verify(file, metadata); err != nil {
		return err
	}
	cache[file] = metadata
	return nil
}

func (s *SFTP) ListBackups(filePath string) ([]string, error) {
	root := path.Join(s.backupPath, filePath)
	walker := s.client.Walk(root)
	now := time.Now()
	var files []string
	var errs error
	cache := make(map[string]backupMetadata)
	for walker.Step() {
		if err := walker.Err(); err != nil {
			return files, errors.Join(errs, err)
		}
		file, info := walker.Path(), walker.Stat()
		if info.IsDir() || strings.HasSuffix(file, ".part") ||
			strings.HasSuffix(file, ".inc") || path.Base(path.Dir(file)) == "inc_meta_info" {
			continue
		}
		if archive, ok := strings.CutSuffix(file, ".json"); ok {
			if now.Sub(info.ModTime()) >= s.uploadGrace {
				errs = errors.Join(errs, s.checkMissingArchive(archive))
			}
			continue
		}
		files = append(files, file)
		metadata, err := s.readBackupMetadata(file)
		if errors.Is(err, fs.ErrNotExist) &&
			!s.auditMetadataSince.IsZero() && info.ModTime().Before(s.auditMetadataSince) {
			continue
		}
		switch {
		case err == nil:
			err = s.verifyPair(root, file, metadata, cache, s.verifyArchive)
		case errors.Is(err, fs.ErrNotExist):
			err = fmt.Errorf("missing metadata %q: %w", file+".json", err)
		}
		if err != nil {
			if _, statErr := s.client.Lstat(file); errors.Is(statErr, fs.ErrNotExist) {
				continue
			}
			errs = errors.Join(errs, fmt.Errorf("check backup pair %q: %w", file, err))
		}
	}
	return files, errors.Join(errs, walker.Err())
}

func (s *SFTP) checkMissingArchive(archive string) error {
	if _, err := s.client.Lstat(archive); err == nil {
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("check archive %q: %w", archive, err)
	}
	_, metadataErr := s.readBackupMetadata(archive)
	if errors.Is(metadataErr, fs.ErrNotExist) {
		return nil
	}
	if _, err := s.client.Lstat(archive); err == nil {
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("check archive %q: %w", archive, err)
	}
	if metadataErr != nil {
		return fmt.Errorf("check metadata without archive %q: %w", archive+".json", metadataErr)
	}
	return fmt.Errorf("archive %q missing after %s; metadata: %q", archive, s.uploadGrace, archive+".json")
}

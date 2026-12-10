package targz

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"regexp"
	"runtime"
	"strings"

	"github.com/klauspost/pgzip"

	"github.com/nixys/nxs-backup/misc"
	"github.com/nixys/nxs-backup/modules/backend/files"
)

const (
	defaultBlockSize = 1 << 20
	regexToIgnoreErr = "^tar:.*(Removing leading|socket ignored|file changed as we read it|Удаляется начальный|сокет проигнорирован|файл изменился во время чтения)"
)

type Error struct {
	Err    error
	Stderr string
}

type TarOpts struct {
	Src         string
	Dst         string
	Incremental bool
	Gzip        bool
	SaveAbsPath bool
	RateLim     int64
	Excludes    []string
}

func (e Error) Error() string {
	return e.Err.Error()
}

type gzipFileWriter struct {
	*pgzip.Writer
	file io.Closer
}

func (w gzipFileWriter) Close() error {
	return errors.Join(w.Writer.Close(), w.file.Close())
}

func GetGZipFileWriter(filePath string, gZip bool, rateLim int64) (io.WriteCloser, error) {
	file, err := files.GetLimitedFileWriter(filePath, rateLim)
	if err != nil {
		return nil, err
	}
	if !gZip {
		return file, nil
	}
	compressed, err := pgzip.NewWriterLevel(file, pgzip.BestCompression)
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	if err := compressed.SetConcurrency(defaultBlockSize, runtime.GOMAXPROCS(misc.CPULimit)); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return gzipFileWriter{Writer: compressed, file: file}, nil
}

func finishArchive(previous, closeErr error) error {
	if closeErr == nil {
		return previous
	}
	return errors.Join(previous, fmt.Errorf("finalize archive: %w", closeErr))
}

func GZip(src, dst string, rateLim int64) (result error) {
	fileWriter, err := GetGZipFileWriter(dst, true, rateLim)
	if err != nil {
		return err
	}
	defer func() { result = finishArchive(result, fileWriter.Close()) }()

	file, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()

	_, err = io.Copy(fileWriter, file)
	return err
}

func Tar(o TarOpts) (result error) {
	tarWriter, err := GetGZipFileWriter(o.Dst, o.Gzip, o.RateLim)
	if err != nil {
		return err
	}
	defer func() { result = finishArchive(result, tarWriter.Close()) }()

	var stderr bytes.Buffer
	var args []string

	args = append(args, "--format=pax")

	if o.Incremental {
		args = append(args, "--listed-incremental="+o.Dst+".inc")
	}
	for _, ex := range o.Excludes {
		args = append(args, "--exclude="+ex)

	}
	args = append(args, "--create")
	args = append(args, "--file=-")
	if o.SaveAbsPath {
		args = append(args, o.Src)
	} else {
		args = append(args, "--directory="+path.Dir(o.Src))
		args = append(args, path.Base(o.Src))
	}

	cmd := exec.Command("tar", args...)
	cmd.Stdout = tarWriter
	cmd.Stderr = &stderr

	if err = cmd.Run(); err != nil {
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 || checkIsRealError(stderr.String()) {
			return Error{
				Err:    err,
				Stderr: stderr.String(),
			}
		}
	}

	return nil
}

func checkIsRealError(stderr string) bool {
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	warning := regexp.MustCompile(regexToIgnoreErr)
	for _, line := range lines {
		if !warning.MatchString(line) {
			return true
		}
	}
	return false
}

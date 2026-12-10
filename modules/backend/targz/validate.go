package targz

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// Validate reads recognized archive formats to check structure before delivery.
func Validate(name string) (result error) {
	gzipped := strings.HasSuffix(name, ".gz")
	tarred := strings.HasSuffix(name, ".tar") || strings.HasSuffix(name, ".tar.gz")
	if !gzipped && !tarred {
		return nil
	}

	file, err := os.Open(name)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, file.Close()) }()
	var stream io.Reader = file
	if gzipped {
		reader, err := gzip.NewReader(file)
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, reader.Close()) }()
		stream = reader
	}
	if tarred {
		archive := tar.NewReader(stream)
		count := 0
		for {
			_, err := archive.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return err
			}
			if _, err := io.Copy(io.Discard, archive); err != nil {
				return err
			}
			count++
		}
		if count == 0 {
			return fmt.Errorf("TAR archive contains no entries")
		}
	}
	if gzipped {
		// Read past TAR's end markers so the gzip trailer and checksum are checked.
		n, err := io.Copy(io.Discard, stream)
		if err != nil {
			return err
		}
		if !tarred && n == 0 {
			return fmt.Errorf("GZIP archive contains no data")
		}
	}
	return nil
}

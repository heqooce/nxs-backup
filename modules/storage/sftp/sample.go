package sftp

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"hash"
	"io"
)

const sampleBlock = 1 << 20
const sampleCount = 16

// Hash the actual upload stream. Rotation can recheck it after local cleanup.
type sample struct {
	offset, length int64
	digest         hash.Hash
}

func samplePlan(size int64) []sample {
	var blocks []sample
	for i := int64(0); i < sampleCount; i++ {
		off := i * sampleBlock
		if size > sampleCount*sampleBlock {
			span := size - sampleBlock
			off = span/(sampleCount-1)*i + span%(sampleCount-1)*i/(sampleCount-1)
		}
		if off >= size {
			break
		}
		blocks = append(blocks, sample{off, min(sampleBlock, size-off), sha256.New()})
	}
	return blocks
}

func checkSamples(r io.ReaderAt, blocks []sample) error {
	if len(blocks) == 0 {
		return fmt.Errorf("missing verification samples")
	}
	buf := make([]byte, sampleBlock)
	for _, b := range blocks {
		if _, err := r.ReadAt(buf[:b.length], b.offset); err != nil {
			return fmt.Errorf("read sample at %d: %w", b.offset, err)
		}
		sum := sha256.Sum256(buf[:b.length])
		if !bytes.Equal(sum[:], b.digest.Sum(nil)) {
			return fmt.Errorf("sample mismatch at byte %d", b.offset)
		}
	}
	return nil
}

type uploadStream struct {
	digest   hash.Hash
	samples  []sample
	pos      int64
	next     int
	progress func(int64)
}

func (u *uploadStream) Write(p []byte) (int, error) {
	u.digest.Write(p)
	end := u.pos + int64(len(p))
	for u.next < len(u.samples) {
		b := u.samples[u.next]
		if b.offset >= end {
			break
		}
		stop := min(end, b.offset+b.length)
		b.digest.Write(p[max(b.offset-u.pos, 0) : stop-u.pos])
		if stop < b.offset+b.length {
			break
		}
		u.next++
	}
	u.pos = end
	if u.progress != nil {
		u.progress(end)
	}
	return len(p), nil
}

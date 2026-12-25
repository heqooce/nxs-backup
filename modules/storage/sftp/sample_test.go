package sftp

import (
	"bytes"
	"crypto/sha256"
	"testing"
)

func TestSampleStream(t *testing.T) {
	for _, size := range []int{1, sampleBlock + 7, 16 * sampleBlock, 19*sampleBlock + 37} {
		data := make([]byte, size)
		for i := range data {
			data[i] = byte(i % 251)
		}
		blocks := samplePlan(int64(size))
		var cost int64
		for _, b := range blocks {
			cost += b.length
		}
		if cost != int64(min(size, 16*sampleBlock)) || blocks[0].offset != 0 || blocks[len(blocks)-1].offset+blocks[len(blocks)-1].length != int64(size) {
			t.Fatal("invalid sample plan", size, cost)
		}
		u := uploadStream{digest: sha256.New(), samples: blocks}
		for i := 0; i < size; i += 32761 {
			u.Write(data[i:min(size, i+32761)])
		}
		sum := sha256.Sum256(data)
		if u.pos != int64(size) || !bytes.Equal(u.digest.Sum(nil), sum[:]) {
			t.Fatal("stream digest")
		}
		if err := checkSamples(bytes.NewReader(data), blocks); err != nil {
			t.Fatal(err)
		}
		if err := checkSamples(bytes.NewReader(data[:size-1]), blocks); err == nil {
			t.Fatal("accepted truncation")
		}
		for _, idx := range []int{0, int(blocks[len(blocks)/2].offset), size - 1} {
			data[idx] ^= 1
			if err := checkSamples(bytes.NewReader(data), blocks); err == nil {
				t.Fatal("accepted corruption", idx)
			}
			data[idx] ^= 1
		}
	}
}

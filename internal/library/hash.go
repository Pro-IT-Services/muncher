package library

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"os"

	"muncher/internal/probe"
)

const hashChunk = 64 << 10 // 64 KiB from the start, middle and end

// ContentHash fingerprints a file cheaply: its size plus three 64 KiB
// samples. It recognises a file that was moved or renamed without reading the
// whole file, which matters for 50 GB remuxes on network drives.
func ContentHash(path string, size int64) (string, error) {
	// A Blu-ray folder: its largest stream stands for it.
	if st, err := os.Stat(path); err == nil && st.IsDir() {
		_, _, largest := probe.DiscFolder(path)
		if largest == "" {
			return "", fmt.Errorf("%s holds no Blu-ray streams", path)
		}
		st, err := os.Stat(largest)
		if err != nil {
			return "", err
		}
		path, size = largest, st.Size()
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	var sz [8]byte
	binary.BigEndian.PutUint64(sz[:], uint64(size))
	h.Write(sz[:])
	buf := make([]byte, hashChunk)
	offsets := []int64{0}
	if size > 3*hashChunk {
		offsets = append(offsets, size/2-hashChunk/2, size-hashChunk)
	} else if size > hashChunk {
		offsets = append(offsets, hashChunk)
	}
	for _, off := range offsets {
		n, err := f.ReadAt(buf, off)
		if err != nil && err != io.EOF {
			return "", err
		}
		h.Write(buf[:n])
	}
	return hex.EncodeToString(h.Sum(nil)[:16]), nil
}

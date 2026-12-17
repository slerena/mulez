package subtitles

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
)

// OpenSubtitlesHash computes the 64-bit OpenSubtitles file hash: the file size
// plus the sum of 64 KiB of data from the beginning and 64 KiB from the end.
func OpenSubtitlesHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	size := info.Size()
	if size <= 0 {
		return "", fmt.Errorf("empty file")
	}
	const chunk = 64 * 1024
	hash := uint64(size)
	buf := make([]byte, chunk)
	sumBlock := func(off int64, n int) error {
		if n <= 0 {
			return nil
		}
		read, err := f.ReadAt(buf[:n], off)
		if err != nil && err != io.EOF {
			return err
		}
		for i := 0; i+8 <= read; i += 8 {
			hash += binary.LittleEndian.Uint64(buf[i : i+8])
		}
		if rem := read % 8; rem > 0 {
			var tail [8]byte
			copy(tail[:], buf[read-rem:read])
			hash += binary.LittleEndian.Uint64(tail[:])
		}
		return nil
	}
	first := int64(chunk)
	if size < first {
		first = size
	}
	if err := sumBlock(0, int(first)); err != nil {
		return "", err
	}
	last := int64(chunk)
	if size < last {
		last = size
	}
	if err := sumBlock(size-last, int(last)); err != nil {
		return "", err
	}
	return fmt.Sprintf("%016x", hash), nil
}

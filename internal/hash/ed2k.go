// Package hash implements the eD2k MD4 hashing scheme.
//
// An eD2k file is split into 9,728,000-byte parts. Each part is hashed with
// MD4 and the file hash is the MD4 of the concatenated part hashes. MD4 is
// used here as a content identifier, not as a security primitive.
package hash

import (
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"

	"golang.org/x/crypto/md4"
)

const (
	// PartSize is the eD2k part size (9.28 MB).
	PartSize = 9_728_000
	// BlockSize is the eD2k block size (180 KB).
	BlockSize = 184_320
	// Size is the length of an MD4 hash.
	Size = 16
)

// Hash is an MD4 digest.
type Hash [Size]byte

var (
	ErrShortRead = errors.New("hash: short read")
	ErrBadHash   = errors.New("hash: invalid hash")
)

// Sum returns the MD4 digest of b.
func Sum(b []byte) Hash {
	h := md4.New()
	h.Write(b)
	var out Hash
	copy(out[:], h.Sum(nil))
	return out
}

// FromParts builds the file hash from the part hashes. For a single part the
// part hash is the file hash, matching eMule.
func FromParts(parts []Hash) Hash {
	if len(parts) == 0 {
		return Sum(nil)
	}
	if len(parts) == 1 {
		return parts[0]
	}
	h := md4.New()
	for _, p := range parts {
		h.Write(p[:])
	}
	var out Hash
	copy(out[:], h.Sum(nil))
	return out
}

// File hashes r (which must provide the full size) and returns the file hash
// plus the hash of every part. The reader is read sequentially from the
// current position.
func File(r io.Reader, size uint64) (Hash, []Hash, error) {
	if size == 0 {
		return Sum(nil), nil, nil
	}
	parts := (size + PartSize - 1) / PartSize
	out := make([]Hash, 0, parts)
	buf := make([]byte, 1<<20)
	for i := uint64(0); i < parts; i++ {
		remaining := uint64(PartSize)
		if left := size - i*PartSize; left < remaining {
			remaining = left
		}
		h := md4.New()
		for remaining > 0 {
			n := uint64(len(buf))
			if remaining < n {
				n = remaining
			}
			read, err := io.ReadFull(r, buf[:n])
			if err != nil {
				return Hash{}, nil, fmt.Errorf("%w: part %d: %v", ErrShortRead, i, err)
			}
			h.Write(buf[:read])
			remaining -= uint64(read)
		}
		var part Hash
		copy(part[:], h.Sum(nil))
		out = append(out, part)
	}
	return FromParts(out), out, nil
}

// FileAt hashes a file through an io.ReaderAt, without changing its offset.
func FileAt(r io.ReaderAt, size uint64) (Hash, []Hash, error) {
	if size == 0 {
		return Sum(nil), nil, nil
	}
	parts := (size + PartSize - 1) / PartSize
	out := make([]Hash, 0, parts)
	buf := make([]byte, 1<<20)
	for i := uint64(0); i < parts; i++ {
		offset := int64(i * PartSize)
		remaining := uint64(PartSize)
		if left := size - i*PartSize; left < remaining {
			remaining = left
		}
		h := md4.New()
		pos := int64(0)
		for remaining > 0 {
			n := int64(len(buf))
			if remaining < uint64(n) {
				n = int64(remaining)
			}
			read, err := r.ReadAt(buf[:n], offset+pos)
			if err != nil && err != io.EOF {
				return Hash{}, nil, fmt.Errorf("%w: part %d: %v", ErrShortRead, i, err)
			}
			if read == 0 {
				return Hash{}, nil, fmt.Errorf("%w: part %d", ErrShortRead, i)
			}
			h.Write(buf[:read])
			pos += int64(read)
			remaining -= uint64(read)
		}
		var part Hash
		copy(part[:], h.Sum(nil))
		out = append(out, part)
	}
	return FromParts(out), out, nil
}

// Set returns the part hashes to send in OP_HASHSETANSWER. eMule sends no
// part hashes for a single-part file.
func Set(parts []Hash) []Hash {
	if len(parts) <= 1 {
		return nil
	}
	return parts
}

// String returns the uppercase hexadecimal form used by ed2k links.
func (h Hash) String() string {
	return fmt.Sprintf("%X", h[:])
}

// Parse decodes a 32-character hexadecimal hash.
func Parse(s string) (Hash, error) {
	var h Hash
	if len(s) != 32 {
		return h, ErrBadHash
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		return h, ErrBadHash
	}
	copy(h[:], b)
	return h, nil
}

// Equal compares two hashes in constant time.
func (h Hash) Equal(other Hash) bool {
	return subtle.ConstantTimeCompare(h[:], other[:]) == 1
}

// IsZero reports whether the hash is all zeroes.
func (h Hash) IsZero() bool {
	var zero Hash
	return h == zero
}

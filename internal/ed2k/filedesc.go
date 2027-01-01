package ed2k

import (
	"bytes"
	"encoding/binary"
	"unicode/utf8"
)

// FileDesc is OP_FILEDESC (0x61 on the eMule protocol): a peer-supplied
// rating and optional comment for the file being downloaded.
//
// Layout used by eMule/aMule: uint8 rating, uint32 comment length, comment
// bytes (UTF-8 when the client supports it). Older references document a
// 16-bit length, so we accept both rather than rejecting valid comments.
type FileDesc struct {
	Rating  uint8
	Comment string
}

// ParseFileDesc decodes an OP_FILEDESC payload.
func ParseFileDesc(payload []byte) (*FileDesc, error) {
	if len(payload) < 3 {
		return nil, ErrShort
	}
	out := &FileDesc{Rating: payload[0]}
	var length uint32
	var offset int
	if len(payload) >= 5 && int(binary.LittleEndian.Uint32(payload[1:5])) <= len(payload)-5 {
		length = binary.LittleEndian.Uint32(payload[1:5])
		offset = 5
	} else {
		// Some clients write a 16-bit comment length.
		length = uint32(binary.LittleEndian.Uint16(payload[1:3]))
		offset = 3
	}
	const maxCommentBytes = 128 * 4
	if length > maxCommentBytes {
		length = maxCommentBytes
	}
	if int(length) > len(payload)-offset {
		length = uint32(len(payload) - offset)
	}
	raw := payload[offset : offset+int(length)]
	raw = bytes.TrimRight(raw, "\x00")
	if utf8.Valid(raw) {
		out.Comment = string(raw)
	} else {
		// Drop invalid bytes instead of failing the whole packet.
		var b bytes.Buffer
		for len(raw) > 0 {
			r, size := utf8.DecodeRune(raw)
			if r == utf8.RuneError && size == 1 {
				raw = raw[1:]
				continue
			}
			b.Write(raw[:size])
			raw = raw[size:]
		}
		out.Comment = b.String()
	}
	if len(out.Comment) > 128 {
		runes := []rune(out.Comment)
		if len(runes) > 128 {
			out.Comment = string(runes[:128])
		}
	}
	return out, nil
}

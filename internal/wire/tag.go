// Package wire implements eD2k tags and packet framing.
package wire

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// TagType is the on-wire tag type byte.
type TagType byte

const (
	TagHash16    TagType = 0x01
	TagString    TagType = 0x02
	TagUint32    TagType = 0x03
	TagFloat32   TagType = 0x04
	TagBool      TagType = 0x05
	TagBoolArray TagType = 0x06
	TagBlob      TagType = 0x07
	TagUint16    TagType = 0x08
	TagUint8     TagType = 0x09
	TagBsob      TagType = 0x0A
	TagUint64    TagType = 0x0B
	TagStr1      TagType = 0x11
	TagStr16     TagType = 0x20
)

var (
	ErrBadTag       = errors.New("wire: invalid tag")
	ErrBadTagType   = errors.New("wire: unknown tag type")
	ErrTagTooLong   = errors.New("wire: tag value too long")
	ErrShortTagData = errors.New("wire: truncated tag data")
)

// Tag is a decoded tag. Exactly one value field is used depending on Type.
type Tag struct {
	Type   TagType
	Name   string // empty means numeric name in NameID
	NameID byte

	Str   string
	Uint  uint64
	Float float32
	Hash  [16]byte
	Blob  []byte
}

func NewTagString(nameID byte, s string) Tag {
	return Tag{Type: TagString, NameID: nameID, Str: s}
}

func NewTagUint32(nameID byte, v uint32) Tag {
	return Tag{Type: TagUint32, NameID: nameID, Uint: uint64(v)}
}

func NewTagUint16(nameID byte, v uint16) Tag {
	return Tag{Type: TagUint16, NameID: nameID, Uint: uint64(v)}
}

func NewTagUint8(nameID byte, v uint8) Tag {
	return Tag{Type: TagUint8, NameID: nameID, Uint: uint64(v)}
}

func NewTagUint64(nameID byte, v uint64) Tag {
	return Tag{Type: TagUint64, NameID: nameID, Uint: v}
}

func NewTagHash(nameID byte, h [16]byte) Tag {
	return Tag{Type: TagHash16, NameID: nameID, Hash: h}
}

func NewTagBlob(nameID byte, b []byte) Tag {
	return Tag{Type: TagBlob, NameID: nameID, Blob: b}
}

func NewNamedString(name, s string) Tag {
	return Tag{Type: TagString, Name: name, Str: s}
}

func NewNamedUint32(name string, v uint32) Tag {
	return Tag{Type: TagUint32, Name: name, Uint: uint64(v)}
}

// Marshal encodes one tag. If newStyle is true it picks the smallest integer
// and short-string types, as eMule extensions do; otherwise it writes the
// classic fixed-width types.
func (t Tag) Marshal(newStyle bool) ([]byte, error) {
	return t.marshal(newStyle, false)
}

// MarshalKad encodes a tag in the classic form Kad uses: the name is always
// a uint16 length followed by the name bytes, never the compact one-byte ID
// form of eD2k. eMule's Kad reader rejects the compact form.
func (t Tag) MarshalKad() ([]byte, error) {
	return t.marshal(false, true)
}

func (t Tag) marshal(newStyle, classic bool) ([]byte, error) {
	typ := t.Type
	if newStyle {
		typ = t.compactType()
	} else if typ >= TagStr1 && typ <= TagStr16 {
		typ = TagString
	}

	var b bytes.Buffer
	if t.Name != "" {
		if len(t.Name) > 0xFFFF {
			return nil, ErrTagTooLong
		}
		b.WriteByte(byte(typ))
		writeUint16(&b, uint16(len(t.Name)))
		b.WriteString(t.Name)
	} else if classic {
		b.WriteByte(byte(typ))
		writeUint16(&b, 1)
		b.WriteByte(t.NameID)
	} else {
		b.WriteByte(byte(typ) | 0x80)
		b.WriteByte(t.NameID)
	}

	switch typ {
	case TagString:
		if len(t.Str) > 0xFFFF {
			return nil, ErrTagTooLong
		}
		writeUint16(&b, uint16(len(t.Str)))
		b.WriteString(t.Str)
	case TagUint64:
		writeUint64(&b, t.Uint)
	case TagUint32:
		writeUint32(&b, uint32(t.Uint))
	case TagUint16:
		writeUint16(&b, uint16(t.Uint))
	case TagUint8:
		b.WriteByte(byte(t.Uint))
	case TagFloat32:
		writeUint32(&b, math.Float32bits(t.Float))
	case TagHash16:
		b.Write(t.Hash[:])
	case TagBlob:
		writeUint32(&b, uint32(len(t.Blob)))
		b.Write(t.Blob)
	case TagBsob:
		if len(t.Blob) > 0xFF {
			return nil, ErrTagTooLong
		}
		b.WriteByte(byte(len(t.Blob)))
		b.Write(t.Blob)
	case TagBool:
		if t.Uint != 0 {
			b.WriteByte(1)
		} else {
			b.WriteByte(0)
		}
	default:
		if typ >= TagStr1 && typ <= TagStr16 {
			b.WriteString(t.Str)
		} else {
			return nil, fmt.Errorf("%w: %d", ErrBadTagType, typ)
		}
	}
	return b.Bytes(), nil
}

func (t Tag) compactType() TagType {
	switch t.Type {
	case TagString:
		n := len(t.Str)
		if n >= 1 && n <= 16 {
			return TagType(int(TagStr1) + n - 1)
		}
		return TagString
	case TagUint64, TagUint32, TagUint16, TagUint8:
		switch {
		case t.Uint <= 0xFF:
			return TagUint8
		case t.Uint <= 0xFFFF:
			return TagUint16
		case t.Uint <= 0xFFFFFFFF:
			return TagUint32
		default:
			return TagUint64
		}
	default:
		return t.Type
	}
}

// ReadTag decodes one tag from r.
func ReadTag(r *bytes.Reader) (Tag, error) {
	var t Tag
	typByte, err := r.ReadByte()
	if err != nil {
		return t, ErrShortTagData
	}
	typ := TagType(typByte & 0x7F)
	if typByte&0x80 != 0 {
		id, err := r.ReadByte()
		if err != nil {
			return t, ErrShortTagData
		}
		t.NameID = id
	} else {
		n, err := readUint16(r)
		if err != nil {
			return t, ErrShortTagData
		}
		if int(n) > r.Len() {
			return t, ErrShortTagData
		}
		name := make([]byte, n)
		if _, err := r.Read(name); err != nil {
			return t, ErrShortTagData
		}
		t.Name = string(name)
	}
	t.Type = typ

	switch typ {
	case TagString:
		s, err := readString16(r)
		if err != nil {
			return t, err
		}
		t.Str = s
	case TagUint64:
		v, err := readUint64(r)
		if err != nil {
			return t, err
		}
		t.Uint = v
	case TagUint32:
		v, err := readUint32(r)
		if err != nil {
			return t, err
		}
		t.Uint = uint64(v)
	case TagUint16:
		v, err := readUint16(r)
		if err != nil {
			return t, err
		}
		t.Uint = uint64(v)
	case TagUint8:
		v, err := r.ReadByte()
		if err != nil {
			return t, ErrShortTagData
		}
		t.Uint = uint64(v)
	case TagFloat32:
		v, err := readUint32(r)
		if err != nil {
			return t, err
		}
		t.Float = math.Float32frombits(v)
	case TagHash16:
		if r.Len() < 16 {
			return t, ErrShortTagData
		}
		if _, err := r.Read(t.Hash[:]); err != nil {
			return t, ErrShortTagData
		}
	case TagBlob:
		n, err := readUint32(r)
		if err != nil {
			return t, err
		}
		if uint64(n) > uint64(r.Len()) {
			return t, ErrShortTagData
		}
		t.Blob = make([]byte, n)
		if _, err := r.Read(t.Blob); err != nil {
			return t, ErrShortTagData
		}
	case TagBsob:
		n, err := r.ReadByte()
		if err != nil || int(n) > r.Len() {
			return t, ErrShortTagData
		}
		t.Blob = make([]byte, n)
		if _, err := r.Read(t.Blob); err != nil {
			return t, ErrShortTagData
		}
	case TagBool:
		v, err := r.ReadByte()
		if err != nil {
			return t, ErrShortTagData
		}
		if v != 0 {
			t.Uint = 1
		}
	case TagBoolArray:
		bits, err := readUint16(r)
		if err != nil {
			return t, err
		}
		// aMule reads (len/8)+1 bytes. Keep the same rule for compatibility.
		n := int(bits/8) + 1
		if n > r.Len() {
			return t, ErrShortTagData
		}
		b := make([]byte, n)
		if _, err := r.Read(b); err != nil {
			return t, ErrShortTagData
		}
		t.Blob = b
	default:
		if typ >= TagStr1 && typ <= TagStr16 {
			n := int(typ - TagStr1 + 1)
			if n > r.Len() {
				return t, ErrShortTagData
			}
			s := make([]byte, n)
			if _, err := r.Read(s); err != nil {
				return t, ErrShortTagData
			}
			t.Type = TagString
			t.Str = string(s)
		} else {
			return t, fmt.Errorf("%w: 0x%02x", ErrBadTagType, byte(typ))
		}
	}
	return t, nil
}

// ReadTags decodes count consecutive tags.
func ReadTags(r *bytes.Reader, count int) ([]Tag, error) {
	if count < 0 || count > 1<<16 {
		return nil, ErrBadTag
	}
	tags := make([]Tag, 0, count)
	for i := 0; i < count; i++ {
		t, err := ReadTag(r)
		if err != nil {
			return nil, err
		}
		tags = append(tags, t)
	}
	return tags, nil
}

// WriteTags encodes a tag list and its uint32 count.
func WriteTags(tags []Tag, newStyle bool) ([]byte, error) {
	var b bytes.Buffer
	writeUint32(&b, uint32(len(tags)))
	for _, t := range tags {
		raw, err := t.Marshal(newStyle)
		if err != nil {
			return nil, err
		}
		b.Write(raw)
	}
	return b.Bytes(), nil
}

func writeUint16(b *bytes.Buffer, v uint16) {
	var tmp [2]byte
	binary.LittleEndian.PutUint16(tmp[:], v)
	b.Write(tmp[:])
}

func writeUint32(b *bytes.Buffer, v uint32) {
	var tmp [4]byte
	binary.LittleEndian.PutUint32(tmp[:], v)
	b.Write(tmp[:])
}

func writeUint64(b *bytes.Buffer, v uint64) {
	var tmp [8]byte
	binary.LittleEndian.PutUint64(tmp[:], v)
	b.Write(tmp[:])
}

func readUint16(r *bytes.Reader) (uint16, error) {
	var tmp [2]byte
	if _, err := r.Read(tmp[:]); err != nil {
		return 0, ErrShortTagData
	}
	return binary.LittleEndian.Uint16(tmp[:]), nil
}

func readUint32(r *bytes.Reader) (uint32, error) {
	var tmp [4]byte
	if _, err := r.Read(tmp[:]); err != nil {
		return 0, ErrShortTagData
	}
	return binary.LittleEndian.Uint32(tmp[:]), nil
}

func readUint64(r *bytes.Reader) (uint64, error) {
	var tmp [8]byte
	if _, err := r.Read(tmp[:]); err != nil {
		return 0, ErrShortTagData
	}
	return binary.LittleEndian.Uint64(tmp[:]), nil
}

func readString16(r *bytes.Reader) (string, error) {
	n, err := readUint16(r)
	if err != nil {
		return "", err
	}
	if int(n) > r.Len() {
		return "", ErrShortTagData
	}
	b := make([]byte, n)
	if _, err := r.Read(b); err != nil {
		return "", ErrShortTagData
	}
	return string(b), nil
}

package wire

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
)

func TestTagOldStyleRoundTrip(t *testing.T) {
	cases := []Tag{
		NewTagString(0x01, "archivo.mkv"),
		NewTagUint32(0x02, 123456),
		NewTagUint64(0x3A, 1<<40),
		NewTagHash(0x27, [16]byte{1, 2, 3}),
		NewTagBlob(0x30, []byte{9, 8, 7}),
		NewNamedString("codec", "h264"),
		NewNamedUint32("bitrate", 320),
	}
	for _, want := range cases {
		raw, err := want.Marshal(false)
		if err != nil {
			t.Fatalf("%v: %v", want, err)
		}
		got, err := ReadTag(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("%v: %v", want, err)
		}
		assertTag(t, want, got)
	}
}

func TestTagNewStyleCompacts(t *testing.T) {
	raw, err := NewTagUint32(0x02, 7).Marshal(true)
	if err != nil {
		t.Fatal(err)
	}
	if raw[0] != byte(TagUint8)|0x80 {
		t.Fatalf("type = %#x", raw[0])
	}
	got, err := ReadTag(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if got.Uint != 7 {
		t.Fatalf("value = %d", got.Uint)
	}

	raw, err = NewTagString(0x01, "abc").Marshal(true)
	if err != nil {
		t.Fatal(err)
	}
	if raw[0] != byte(TagStr1)+byte(len("abc"))-1|0x80 {
		t.Fatalf("type = %#x", raw[0])
	}
	if string(raw[2:]) != "abc" {
		t.Fatalf("payload = %q", raw[2:])
	}
	got, err = ReadTag(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if got.Str != "abc" || got.Type != TagString {
		t.Fatalf("got %#v", got)
	}
}

func TestTagListRoundTrip(t *testing.T) {
	tags := []Tag{
		NewTagString(0x01, "uno"),
		NewTagUint32(0x02, 2),
		NewNamedString("x", "y"),
	}
	raw, err := WriteTags(tags, true)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadTags(bytes.NewReader(raw[4:]), int(binary.LittleEndian.Uint32(raw[:4])))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(tags) {
		t.Fatalf("len = %d", len(got))
	}
	for i := range tags {
		assertTag(t, tags[i], got[i])
	}
}

func TestTagRejectsTruncated(t *testing.T) {
	cases := [][]byte{
		{},
		{byte(TagString) | 0x80, 0x01, 0x05, 'a'},
		{byte(TagBlob) | 0x80, 0x01, 0xFF, 0xFF, 0xFF, 0xFF},
		{0x7F},
	}
	for _, raw := range cases {
		if _, err := ReadTag(bytes.NewReader(raw)); err == nil {
			t.Fatalf("expected error for %x", raw)
		}
	}
}

func TestReadTagsRejectsHugeCount(t *testing.T) {
	if _, err := ReadTags(bytes.NewReader(nil), 1<<17); !errors.Is(err, ErrBadTag) {
		t.Fatalf("err = %v", err)
	}
}

func assertTag(t *testing.T, want, got Tag) {
	t.Helper()
	if want.Name != got.Name || want.NameID != got.NameID {
		t.Fatalf("name: want %q/%d got %q/%d", want.Name, want.NameID, got.Name, got.NameID)
	}
	switch want.Type {
	case TagString:
		if got.Str != want.Str {
			t.Fatalf("str: want %q got %q", want.Str, got.Str)
		}
	case TagUint8, TagUint16, TagUint32, TagUint64:
		if got.Uint != want.Uint {
			t.Fatalf("uint: want %d got %d", want.Uint, got.Uint)
		}
	case TagHash16:
		if got.Hash != want.Hash {
			t.Fatalf("hash: want %x got %x", want.Hash, got.Hash)
		}
	case TagBlob, TagBsob:
		if !bytes.Equal(got.Blob, want.Blob) {
			t.Fatalf("blob: want %x got %x", want.Blob, got.Blob)
		}
	case TagFloat32:
		if got.Float != want.Float {
			t.Fatalf("float: want %f got %f", want.Float, got.Float)
		}
	}
}

func FuzzReadTag(f *testing.F) {
	f.Add([]byte{byte(TagString) | 0x80, 0x01, 0x03, 0x00, 'a', 'b', 'c'})
	f.Add([]byte{byte(TagUint32) | 0x80, 0x02, 0x07, 0x00, 0x00, 0x00})
	f.Fuzz(func(t *testing.T, b []byte) {
		tag, err := ReadTag(bytes.NewReader(b))
		if err != nil {
			return
		}
		if _, err := tag.Marshal(false); err != nil {
			return
		}
	})
}

func TestKadTagUsesClassicName(t *testing.T) {
	raw, err := NewTagUint8(0xFF, 1).MarshalKad()
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{0x09, 0x01, 0x00, 0xFF, 0x01}
	if !bytes.Equal(raw, want) {
		t.Fatalf("kad tag = %x, want %x", raw, want)
	}
}

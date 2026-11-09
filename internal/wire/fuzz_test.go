package wire

import (
	"bytes"
	"testing"
)

func FuzzReadTags(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{0x82, 0x01, 2, 'h', 'i'})
	f.Fuzz(func(t *testing.T, b []byte) {
		_, _ = ReadTags(bytes.NewReader(b), 64)
	})
}

func FuzzParseUDP(f *testing.F) {
	f.Add([]byte{0xE4, 0x01})
	f.Add([]byte{0xE4, 0x01, 1, 2, 3})
	f.Fuzz(func(t *testing.T, b []byte) {
		_, _ = ParseUDP(b)
	})
}

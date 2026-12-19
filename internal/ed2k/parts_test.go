package ed2k

import (
	"bytes"
	"testing"

	"mulez/internal/hash"
)

func TestRequestPartsUnusedSlotsAreZero(t *testing.T) {
	h := hash.Sum([]byte("parts"))
	req := RequestParts{Hash: h}
	req.Starts[0] = 0
	req.Ends[0] = 99
	raw := req.Marshal()
	if len(raw) != 16+24 {
		t.Fatalf("len = %d", len(raw))
	}
	// starts: 0,0,0; ends exclusive: 100,0,0
	ends := raw[16+12:]
	if !bytes.Equal(ends, []byte{100, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}) {
		t.Fatalf("ends = %v", ends)
	}
	parsed, err := ParseRequestParts(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !parsed.Has(0) || parsed.Has(1) || parsed.Has(2) {
		t.Fatalf("valid = %v", parsed.Valid)
	}
	if parsed.Starts[0] != 0 || parsed.Ends[0] != 99 {
		t.Fatalf("range = %d-%d", parsed.Starts[0], parsed.Ends[0])
	}
	// Literals without Valid keep working via non-zero start/end.
	legacy := RequestParts{Hash: h, Starts: [3]uint32{0, 0, 0}, Ends: [3]uint32{99, 0, 0}}
	if !legacy.Has(0) || legacy.Has(1) {
		t.Fatalf("legacy Has = %v", legacy.Valid)
	}
}

func TestCompressedPartRoundTrip(t *testing.T) {
	h := hash.Sum([]byte("compressed"))
	compressed := []byte{0x78, 0x9c, 0x03, 0x00, 0x00, 0x00, 0x00, 0x01}
	cp := CompressedPart{Hash: h, Start: 4096, Size: uint32(len(compressed)), Data: compressed}
	raw, err := cp.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseCompressedPart(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.Hash != h || got.Start != 4096 || got.Size != uint32(len(compressed)) || !bytes.Equal(got.Data, compressed) {
		t.Fatalf("parsed = %+v", got)
	}
	cp64 := CompressedPart64{Hash: h, Start: 1<<33 + 5, Size: uint32(len(compressed)), Data: compressed}
	raw, err = cp64.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	got64, err := ParseCompressedPart64(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got64.Start != cp64.Start || !bytes.Equal(got64.Data, compressed) {
		t.Fatalf("parsed64 = %+v", got64)
	}
}

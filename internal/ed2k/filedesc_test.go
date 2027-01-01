package ed2k

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestParseFileDesc32(t *testing.T) {
	var b bytes.Buffer
	b.WriteByte(1)
	_ = binary.Write(&b, binary.LittleEndian, uint32(len("es un fake")))
	b.WriteString("es un fake")
	fd, err := ParseFileDesc(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if fd.Rating != 1 || fd.Comment != "es un fake" {
		t.Fatalf("got %+v", fd)
	}
}

func TestParseFileDesc16(t *testing.T) {
	var b bytes.Buffer
	b.WriteByte(5)
	_ = binary.Write(&b, binary.LittleEndian, uint16(len("excelente")))
	b.WriteString("excelente")
	fd, err := ParseFileDesc(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if fd.Rating != 5 || fd.Comment != "excelente" {
		t.Fatalf("got %+v", fd)
	}
}

package ed2k

import (
	"bytes"
	"fmt"
	"io"
	"net"

	"mulez/internal/wire"
)

// ServerMetEntry is one server in a server.met file.
type ServerMetEntry struct {
	IP   net.IP
	Port uint16
	Name string
	Tags []wire.Tag
}

// ParseServerMet reads the eD2k server.met format:
//
//	uint8 version (0xE0 for eMule, 0x0E for old eDonkey), uint32 count,
//	then IP4, port2, tagcount4, tags.
func ParseServerMet(r io.Reader) ([]ServerMetEntry, error) {
	data, err := io.ReadAll(io.LimitReader(r, 32<<20))
	if err != nil {
		return nil, err
	}
	br := bytes.NewReader(data)
	version, err := br.ReadByte()
	if err != nil {
		return nil, err
	}
	if version != 0xE0 && version != 0x0E {
		return nil, fmt.Errorf("ed2k: invalid server.met version 0x%02X", version)
	}
	count, err := readU32(br)
	if err != nil {
		return nil, err
	}
	if count > 100_000 {
		return nil, fmt.Errorf("%w: server count %d", ErrRange, count)
	}
	out := make([]ServerMetEntry, 0, count)
	for i := uint32(0); i < count; i++ {
		ip := make(net.IP, 4)
		if _, err := io.ReadFull(br, ip); err != nil {
			return nil, err
		}
		port, err := readU16(br)
		if err != nil {
			return nil, err
		}
		tagCount, err := readU32(br)
		if err != nil {
			return nil, err
		}
		if tagCount > 256 {
			return nil, fmt.Errorf("%w: tag count %d", ErrRange, tagCount)
		}
		tags, err := wire.ReadTags(br, int(tagCount))
		if err != nil {
			return nil, err
		}
		name := ""
		for _, t := range tags {
			nameID := t.Name == "" && t.NameID == TagServerName
			compactNameID := len(t.Name) == 1 && t.Name[0] == TagServerName
			if (nameID || compactNameID) && t.Type == wire.TagString {
				name = t.Str
				break
			}
		}
		out = append(out, ServerMetEntry{IP: ip, Port: port, Name: name, Tags: tags})
	}
	return out, nil
}

// MarshalServerMet builds a server.met file from entries (used by tests and
// by future server-list export).
func MarshalServerMet(entries []ServerMetEntry) ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte(0xE0)
	writeU32(&b, uint32(len(entries)))
	for _, e := range entries {
		writeIP(&b, e.IP)
		writeU16(&b, e.Port)
		tags := e.Tags
		if e.Name != "" && !hasTag(tags, TagServerName) {
			tags = append(tags, wire.NewTagString(TagServerName, e.Name))
		}
		raw, err := wire.WriteTags(tags, false)
		if err != nil {
			return nil, err
		}
		b.Write(raw)
	}
	return b.Bytes(), nil
}

func hasTag(tags []wire.Tag, id byte) bool {
	for _, t := range tags {
		if t.Name == "" && t.NameID == id {
			return true
		}
	}
	return false
}

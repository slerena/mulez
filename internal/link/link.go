// Package link parses ed2k:// links.
package link

import (
	"errors"
	"fmt"
	"html"
	"net"
	"strconv"
	"strings"
	"unicode"

	ed2khash "mulez/internal/hash"
)

type Kind int

const (
	KindFile Kind = iota
	KindServer
	KindServerList
)

var (
	ErrInvalidLink = errors.New("link: invalid ed2k link")
	ErrInvalidSize = errors.New("link: invalid file size")
	ErrInvalidHash = errors.New("link: invalid hash")
)

// Link is any ed2k:// link.
type Link interface {
	Kind() Kind
	String() string
}

// Source is a peer announced in a file link.
type Source struct {
	Addr         string
	Port         uint16
	CryptOptions byte
	UserHash     string
}

// FileLink is an ed2k://|file|... link.
type FileLink struct {
	Name       string
	Size       uint64
	Hash       ed2khash.Hash
	Sources    []Source
	PartHashes []ed2khash.Hash
	AICHHash   string
}

func (l *FileLink) Kind() Kind { return KindFile }

// String returns the canonical link. Optional fields are preserved.
func (l *FileLink) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "ed2k://|file|%s|%d|%s|", l.Name, l.Size, l.Hash)
	if len(l.Sources) > 0 {
		b.WriteString("sources,")
		for i, s := range l.Sources {
			if i > 0 {
				b.WriteByte(',')
			}
			fmt.Fprintf(&b, "%s:%d", s.Addr, s.Port)
			if s.CryptOptions != 0 || s.UserHash != "" {
				fmt.Fprintf(&b, ":%d", s.CryptOptions)
			}
			if s.UserHash != "" {
				b.WriteByte(':')
				b.WriteString(s.UserHash)
			}
		}
		b.WriteByte('|')
	}
	if len(l.PartHashes) > 0 {
		b.WriteString("p=")
		for i, h := range l.PartHashes {
			if i > 0 {
				b.WriteByte(':')
			}
			b.WriteString(h.String())
		}
		b.WriteByte('|')
	}
	if l.AICHHash != "" {
		b.WriteString("h=")
		b.WriteString(l.AICHHash)
		b.WriteByte('|')
	}
	b.WriteByte('/')
	return b.String()
}

// ServerLink is an ed2k://|server|IP|PORT|/ link.
type ServerLink struct {
	IP   string
	Port uint16
}

func (l *ServerLink) Kind() Kind { return KindServer }
func (l *ServerLink) String() string {
	return fmt.Sprintf("ed2k://|server|%s|%d|/", l.IP, l.Port)
}

// ServerListLink is an ed2k://|serverlist|URL|/ link.
type ServerListLink struct {
	URL string
}

func (l *ServerListLink) Kind() Kind { return KindServerList }
func (l *ServerListLink) String() string {
	return "ed2k://|serverlist|" + l.URL + "|/"
}

// Parse parses any ed2k link. It retries with percent-encoded pipes decoded,
// which is how browsers publish links containing '|'.
func Parse(raw string) (Link, error) {
	raw = strings.TrimSpace(raw)
	l, err := parseOnce(raw)
	if err == nil {
		return l, nil
	}
	decoded := strings.ReplaceAll(strings.ReplaceAll(raw, "%7C", "|"), "%7c", "|")
	if decoded == raw {
		return nil, err
	}
	return parseOnce(decoded)
}

// ParseFile parses a file link and rejects other kinds.
func ParseFile(raw string) (*FileLink, error) {
	l, err := Parse(raw)
	if err != nil {
		return nil, err
	}
	f, ok := l.(*FileLink)
	if !ok {
		return nil, fmt.Errorf("%w: not a file link", ErrInvalidLink)
	}
	return f, nil
}

func parseOnce(raw string) (Link, error) {
	if !strings.HasPrefix(strings.ToLower(raw), "ed2k://|") {
		return nil, ErrInvalidLink
	}
	parts := strings.Split(raw, "|")
	if len(parts) < 4 {
		return nil, ErrInvalidLink
	}
	kind := strings.ToLower(parts[1])
	switch kind {
	case "file":
		return parseFileParts(parts)
	case "server":
		return parseServerParts(parts)
	case "serverlist":
		return parseServerListParts(parts)
	default:
		return nil, fmt.Errorf("%w: unknown kind %q", ErrInvalidLink, kind)
	}
}

func parseFileParts(parts []string) (*FileLink, error) {
	if len(parts) < 6 {
		return nil, ErrInvalidLink
	}
	name := SanitizeName(html.UnescapeString(parts[2]))
	size, err := strconv.ParseUint(strings.TrimSpace(parts[3]), 10, 64)
	if err != nil || size == 0 {
		return nil, ErrInvalidSize
	}
	h, err := ed2khash.Parse(strings.TrimSpace(parts[4]))
	if err != nil {
		return nil, ErrInvalidHash
	}
	l := &FileLink{Name: name, Size: size, Hash: h}

	for _, field := range parts[5:] {
		field = strings.TrimSpace(field)
		if field == "" || field == "/" {
			continue
		}
		lower := strings.ToLower(field)
		switch {
		case strings.HasPrefix(lower, "sources,"):
			srcs, err := parseSources(field[len("sources,"):])
			if err != nil {
				return nil, err
			}
			l.Sources = append(l.Sources, srcs...)
		case strings.HasPrefix(lower, "p="):
			hashes, err := parsePartHashes(field[2:])
			if err != nil {
				return nil, err
			}
			l.PartHashes = hashes
		case strings.HasPrefix(lower, "h="):
			l.AICHHash = strings.ToUpper(strings.TrimSpace(field[2:]))
		}
	}
	return l, nil
}

func parseSources(s string) ([]Source, error) {
	var out []Source
	for _, tok := range strings.Split(s, ",") {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		fields := strings.Split(tok, ":")
		if len(fields) < 2 {
			return nil, fmt.Errorf("%w: bad source %q", ErrInvalidLink, tok)
		}
		addr := strings.TrimSpace(fields[0])
		if addr == "" {
			return nil, fmt.Errorf("%w: empty source address", ErrInvalidLink)
		}
		port, err := strconv.ParseUint(strings.TrimSpace(fields[1]), 10, 16)
		if err != nil || port == 0 {
			return nil, fmt.Errorf("%w: bad source port %q", ErrInvalidLink, fields[1])
		}
		src := Source{Addr: addr, Port: uint16(port)}
		if len(fields) >= 3 && fields[2] != "" {
			opt, err := strconv.ParseUint(strings.TrimSpace(fields[2]), 10, 8)
			if err != nil {
				return nil, fmt.Errorf("%w: bad crypt options", ErrInvalidLink)
			}
			src.CryptOptions = byte(opt)
			if src.CryptOptions&0x80 != 0 {
				if len(fields) < 4 || fields[3] == "" {
					return nil, fmt.Errorf("%w: missing source hash", ErrInvalidLink)
				}
				src.UserHash = strings.ToUpper(strings.TrimSpace(fields[3]))
				if _, err := ed2khash.Parse(src.UserHash); err != nil {
					return nil, fmt.Errorf("%w: bad source hash", ErrInvalidLink)
				}
			}
		}
		out = append(out, src)
	}
	return out, nil
}

func parsePartHashes(s string) ([]ed2khash.Hash, error) {
	var out []ed2khash.Hash
	for _, tok := range strings.Split(s, ":") {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		h, err := ed2khash.Parse(tok)
		if err != nil {
			return nil, fmt.Errorf("%w: bad part hash", ErrInvalidHash)
		}
		out = append(out, h)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: empty part hash list", ErrInvalidHash)
	}
	return out, nil
}

func parseServerParts(parts []string) (*ServerLink, error) {
	if len(parts) < 5 {
		return nil, ErrInvalidLink
	}
	ip := strings.TrimSpace(parts[2])
	if net.ParseIP(ip) == nil {
		return nil, fmt.Errorf("%w: bad server IP %q", ErrInvalidLink, ip)
	}
	port, err := strconv.ParseUint(strings.TrimSpace(parts[3]), 10, 16)
	if err != nil || port == 0 {
		return nil, fmt.Errorf("%w: bad server port", ErrInvalidLink)
	}
	return &ServerLink{IP: ip, Port: uint16(port)}, nil
}

func parseServerListParts(parts []string) (*ServerListLink, error) {
	if len(parts) < 4 {
		return nil, ErrInvalidLink
	}
	url := strings.TrimSpace(parts[2])
	if url == "" {
		return nil, fmt.Errorf("%w: empty server list URL", ErrInvalidLink)
	}
	return &ServerListLink{URL: html.UnescapeString(url)}, nil
}

// SanitizeName makes a peer-provided filename safe to use as a single path
// component. It does not decide the final directory; callers must still join
// it below a trusted root.
func SanitizeName(name string) string {
	name = strings.TrimSpace(name)
	name = strings.ReplaceAll(name, "/", "_")
	name = strings.ReplaceAll(name, "\\", "_")
	name = strings.ReplaceAll(name, "|", "_")
	var b strings.Builder
	for _, r := range name {
		if r < 0x20 || r == 0x7F {
			continue
		}
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	if out == "." || out == ".." {
		return ""
	}
	// Windows device names are not valid file names.
	upper := strings.ToUpper(out)
	base := upper
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	switch base {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		out = "_" + out
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, out)
}

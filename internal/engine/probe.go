package engine

import (
	"errors"
	"fmt"
	"net"
	"sort"
	"sync"
	"time"

	"mulez/internal/ed2k"
	"mulez/internal/hash"
	"mulez/internal/wire"
)

// PeerProbe is the result of asking one source whether it serves a file.
type PeerProbe struct {
	Addr           string `json:"addr"`
	TCP            bool   `json:"tcp"`
	Hello          bool   `json:"hello"`
	HasFile        bool   `json:"has_file"`
	Complete       bool   `json:"complete"`
	Parts          uint16 `json:"parts"`
	AvailableParts int    `json:"available_parts"`
	LatencyMS      int    `json:"latency_ms"`
	Error          string `json:"error,omitempty"`
}

// PeerProbeStatus is the public state of a download's peer probe.
type PeerProbeStatus struct {
	Probing    bool        `json:"probing"`
	StartedAt  time.Time   `json:"started_at,omitempty"`
	FinishedAt time.Time   `json:"finished_at,omitempty"`
	Results    []PeerProbe `json:"results"`
}

// ProbePeers starts an asynchronous TCP/eD2k availability probe for every
// known source of a download. The result can be read with PeerProbes.
func (e *Engine) ProbePeers(h hash.Hash) (PeerProbeStatus, error) {
	d := e.findDownload(h)
	if d == nil {
		return PeerProbeStatus{}, errors.New("download not found")
	}
	d.mu.Lock()
	if d.probing {
		status := d.probeStatusLocked()
		d.mu.Unlock()
		return status, nil
	}
	sources := append([]string(nil), d.Sources...)
	d.probing = true
	d.probeStarted = time.Now()
	d.probeFinished = time.Time{}
	d.probes = make(map[string]PeerProbe)
	d.mu.Unlock()
	if len(sources) == 0 {
		d.mu.Lock()
		d.probing = false
		d.probeFinished = time.Now()
		d.mu.Unlock()
		return PeerProbeStatus{FinishedAt: time.Now(), Results: []PeerProbe{}}, nil
	}

	go func() {
		sem := make(chan struct{}, 16)
		var wg sync.WaitGroup
		for _, addr := range sources {
			addr := addr
			wg.Add(1)
			go func() {
				defer wg.Done()
				sem <- struct{}{}
				res := e.probePeer(h, addr)
				<-sem
				d.mu.Lock()
				if d.probes == nil {
					d.probes = make(map[string]PeerProbe)
				}
				d.probes[addr] = res
				d.mu.Unlock()
			}()
		}
		wg.Wait()
		d.mu.Lock()
		d.probing = false
		d.probeFinished = time.Now()
		d.mu.Unlock()
	}()

	d.mu.Lock()
	status := d.probeStatusLocked()
	d.mu.Unlock()
	return status, nil
}

// PeerProbes returns the last probe result for a download.
func (e *Engine) PeerProbes(h hash.Hash) (PeerProbeStatus, error) {
	d := e.findDownload(h)
	if d == nil {
		return PeerProbeStatus{}, errors.New("download not found")
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.probeStatusLocked(), nil
}

func (d *Download) probeStatusLocked() PeerProbeStatus {
	out := PeerProbeStatus{
		Probing:    d.probing,
		StartedAt:  d.probeStarted,
		FinishedAt: d.probeFinished,
		Results:    make([]PeerProbe, 0, len(d.probes)),
	}
	for _, p := range d.probes {
		out.Results = append(out.Results, p)
	}
	sort.Slice(out.Results, func(i, j int) bool {
		a, b := out.Results[i], out.Results[j]
		if a.Complete != b.Complete {
			return a.Complete
		}
		if a.HasFile != b.HasFile {
			return a.HasFile
		}
		if a.TCP != b.TCP {
			return a.TCP
		}
		return a.Addr < b.Addr
	})
	return out
}

func (e *Engine) probePeer(h hash.Hash, addr string) PeerProbe {
	res := PeerProbe{Addr: addr}
	started := time.Now()
	conn, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer conn.Close()
	res.TCP = true
	if err := e.sendHello(conn); err != nil {
		res.Error = "hello: " + err.Error()
		res.LatencyMS = int(time.Since(started).Milliseconds())
		return res
	}
	if _, err := readProbePacket(conn, ed2k.OpHelloAnswer, 4*time.Second); err != nil {
		res.Error = "hello answer: " + err.Error()
		res.LatencyMS = int(time.Since(started).Milliseconds())
		return res
	}
	res.Hello = true
	_ = e.sendEmuleInfo(conn)

	if err := sendPeer(conn, wire.ProtocolED2K, ed2k.OpRequestFilename, hashBytes(h)); err != nil {
		res.Error = "request filename: " + err.Error()
		res.LatencyMS = int(time.Since(started).Milliseconds())
		return res
	}
	if _, err := readProbePacket(conn, ed2k.OpReqFilenameAnswer, 4*time.Second); err != nil {
		res.Error = "filename answer: " + err.Error()
		res.LatencyMS = int(time.Since(started).Milliseconds())
		return res
	}

	if err := sendPeer(conn, wire.ProtocolED2K, ed2k.OpSetReqFileID, hashBytes(h)); err != nil {
		res.Error = "request file status: " + err.Error()
		res.LatencyMS = int(time.Since(started).Milliseconds())
		return res
	}
	p, err := readProbePacket(conn, ed2k.OpFileStatus, 4*time.Second)
	if err != nil {
		res.Error = "file status: " + err.Error()
		res.LatencyMS = int(time.Since(started).Milliseconds())
		return res
	}
	fs, err := ed2k.ParseFileStatus(p.Payload)
	if err != nil {
		res.Error = "parse file status: " + err.Error()
		res.LatencyMS = int(time.Since(started).Milliseconds())
		return res
	}
	res.HasFile = true
	res.Parts = fs.Parts
	res.AvailableParts = countParts(fs)
	res.Complete = fs.Parts == 0 || res.AvailableParts >= int(fs.Parts)
	res.LatencyMS = int(time.Since(started).Milliseconds())
	return res
}

func countParts(fs *ed2k.FileStatus) int {
	if fs.Parts == 0 {
		return 1
	}
	n := 0
	for i := 0; i < int(fs.Parts); i++ {
		if i/8 < len(fs.Bits) && fs.Bits[i/8]&(1<<(uint(i)%8)) != 0 {
			n++
		}
	}
	return n
}

func readProbePacket(conn net.Conn, opcode byte, timeout time.Duration) (*wire.Packet, error) {
	deadline := time.Now().Add(timeout)
	for {
		_ = conn.SetReadDeadline(deadline)
		p, err := wire.ReadTCP(conn)
		if err != nil {
			return nil, err
		}
		if p.IsPacked() {
			u, err := p.Unpack(wire.MaxDecompressed, wire.ProtocolED2K)
			if err != nil {
				return nil, err
			}
			p = u
		}
		if p.Opcode == opcode {
			return p, nil
		}
		switch p.Opcode {
		case ed2k.OpFileReqAnsNoFil, ed2k.OpFileNotFound:
			return nil, fmt.Errorf("peer does not have the file (opcode 0x%02X)", p.Opcode)
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("timeout waiting for opcode 0x%02X", opcode)
		}
	}
}

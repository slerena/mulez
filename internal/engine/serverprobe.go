package engine

import (
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"mulez/internal/ed2k"
	"mulez/internal/store"
	"mulez/internal/wire"
)

const (
	serverProbeTimeout  = 6 * time.Second
	serverProbeWorkers  = 3
	serverProbeCooldown = 6 * time.Hour
	serverProbeBatch    = 40
)

type probedServer struct {
	name        string
	description string
	version     string
	users       uint32
	files       uint32
}

// EnrichUnknownServers identifies servers discovered through OP_SERVERLIST,
// which only carries IP and port. Each one is probed with a short login so the
// UI can show its name, description and user/file counters.
func (e *Engine) EnrichUnknownServers() {
	e.serverProbeMu.Lock()
	if e.serverProbeActive {
		e.serverProbeMu.Unlock()
		return
	}
	e.serverProbeActive = true
	e.serverProbeMu.Unlock()
	defer func() {
		e.serverProbeMu.Lock()
		e.serverProbeActive = false
		e.serverProbeMu.Unlock()
	}()

	e.mu.RLock()
	current := e.status.ServerAddr
	pending := make([]string, 0, serverProbeBatch)
	for _, srv := range e.knownServers {
		if len(pending) >= serverProbeBatch {
			break
		}
		if srv.Name != "" || srv.Addr == "" || srv.Addr == current {
			continue
		}
		if e.serverProbeCoolingDown(srv.Addr) {
			continue
		}
		pending = append(pending, srv.Addr)
	}
	e.mu.RUnlock()
	if len(pending) == 0 {
		return
	}

	jobs := make(chan string)
	var wg sync.WaitGroup
	for i := 0; i < serverProbeWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for addr := range jobs {
				info, err := e.probeServer(addr)
				if err != nil {
					e.serverProbeMu.Lock()
					e.serverProbeAt[addr] = time.Now()
					e.serverProbeMu.Unlock()
					e.log.Debug("server probe failed", "addr", addr, "err", err)
					continue
				}
				e.log.Info("server identified", "addr", addr, "name", info.name, "users", info.users, "files", info.files)
				e.rememberServerState(store.ServerState{
					Addr: addr, Name: info.name, Description: info.description,
					Version: info.version, Users: info.users, Files: info.files,
					LastSeen: time.Now(),
				})
			}
		}()
	}
	for _, addr := range pending {
		jobs <- addr
	}
	close(jobs)
	wg.Wait()
}

func (e *Engine) serverProbeCoolingDown(addr string) bool {
	e.serverProbeMu.Lock()
	defer e.serverProbeMu.Unlock()
	at, ok := e.serverProbeAt[addr]
	return ok && time.Since(at) < serverProbeCooldown
}

func (e *Engine) probeServer(addr string) (probedServer, error) {
	d := net.Dialer{Timeout: 5 * time.Second}
	conn, err := d.Dial("tcp", addr)
	if err != nil {
		return probedServer{}, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(serverProbeTimeout))

	flags := ed2k.CapZlib | ed2k.CapNewTags | ed2k.CapUnicode | ed2k.CapLargeFile
	version := (uint32(ed2k.SoftwareAMule) << 24) | 0x00010000
	login := ed2k.LoginRequest{
		UserHash: randomHash(),
		ClientID: 0,
		Port:     e.cfg.ListenPort,
		Tags: []wire.Tag{
			wire.NewTagString(ed2k.TagClientName, e.cfg.ClientName),
			wire.NewTagUint32(ed2k.TagClientVersion, 0x3C),
			wire.NewTagUint32(ed2k.TagClientFlags, flags),
			wire.NewTagUint32(ed2k.TagClientEMuleVer, version),
		},
	}
	payload, err := login.Marshal()
	if err != nil {
		return probedServer{}, err
	}
	if err := sendProbePacket(conn, ed2k.OpLoginRequest, payload); err != nil {
		return probedServer{}, err
	}

	var info probedServer
	for {
		p, err := wire.ReadTCP(conn)
		if err != nil {
			break
		}
		if p.IsPacked() {
			u, err := p.Unpack(wire.MaxDecompressed, wire.ProtocolED2K)
			if err == nil {
				p = u
			}
		}
		switch p.Opcode {
		case ed2k.OpServerIdent:
			v, err := ed2k.ParseServerIdent(p.Payload)
			if err == nil {
				info.name = tagString(v.Tags, ed2k.TagServerName)
				info.description = tagString(v.Tags, ed2k.TagServerDesc)
				info.version = tagString(v.Tags, ed2k.TagServerVer)
			}
		case ed2k.OpServerStatus:
			v, err := ed2k.ParseServerStatus(p.Payload)
			if err == nil {
				info.users = v.Users
				info.files = v.Files
			}
		case ed2k.OpIDChange:
			// Login accepted; ident and status usually follow immediately.
		}
		if info.name != "" && info.users != 0 {
			break
		}
	}
	_ = sendProbePacket(conn, ed2k.OpDisconnect, nil)
	if info.name == "" {
		return probedServer{}, errors.New("el servidor no envió identificación")
	}
	return info, nil
}

func sendProbePacket(conn net.Conn, opcode byte, payload []byte) error {
	p := &wire.Packet{Protocol: wire.ProtocolED2K, Opcode: opcode, Payload: payload}
	raw, err := p.MarshalTCP()
	if err != nil {
		return err
	}
	_, err = conn.Write(raw)
	if err != nil {
		return fmt.Errorf("write probe packet: %w", err)
	}
	return nil
}

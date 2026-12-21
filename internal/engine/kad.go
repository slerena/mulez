package engine

import (
	"bytes"
	"crypto/md5"
	"crypto/rand"
	"crypto/rc4"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mulez/internal/ed2k"
	"mulez/internal/hash"
	"mulez/internal/store"
	"mulez/internal/wire"
)

const (
	kadBootstrapReq = 0x01
	kadBootstrapRes = 0x09
	kadHelloReq     = 0x11
	kadHelloRes     = 0x19
	kadReq          = 0x21
	kadHelloResAck  = 0x22
	kadRes          = 0x29
	kadSearchSource = 0x34
	kadSearchRes    = 0x3B
	kadPublishKey   = 0x43
	kadPublishSrc   = 0x44
	kadPublishRes   = 0x4B
	kadPing         = 0x60
	kadPong         = 0x61
	kadVersion      = 8
	kadBucketSize   = 80
	kadContactTTL   = 2 * time.Hour

	kadTagSourceIP   = 0xFE
	kadTagSourcePort = 0xFD
	kadTagSourceUDP  = 0xFC
	kadSearchKey     = 0x33

	kadTagSourceType = 0xFF

	defaultNodesURL    = "https://upd.emule-security.org/nodes.dat"
	nodesRefreshMaxAge = 24 * time.Hour
	nodesRefreshEvery  = 12 * time.Hour
)

// defaultNodesURL is a variable so tests can point it at a local server.
var nodesURL = defaultNodesURL

// KadStatus is the public state of the Kad node.
type KadStatus struct {
	Enabled         bool      `json:"enabled"`
	Running         bool      `json:"running"`
	Bootstrapped    bool      `json:"bootstrapped"`
	Contacts        int       `json:"contacts"`
	NodeID          string    `json:"node_id,omitempty"`
	UDPPort         uint16    `json:"udp_port"`
	LastError       string    `json:"last_error,omitempty"`
	Searches        int       `json:"searches"`
	Verified        int       `json:"verified"`
	Pending         int       `json:"pending"`
	Buckets         []int     `json:"buckets"`
	Requests        uint64    `json:"requests"`
	Responses       uint64    `json:"responses"`
	Results         uint64    `json:"results"`
	PublishAcks     uint64    `json:"publish_acks"`
	UDPVerified     bool      `json:"udp_verified"`
	TCPFirewalled   bool      `json:"tcp_firewalled"`
	UDPFirewalled   bool      `json:"udp_firewalled"`
	LastSearchQuery string    `json:"last_search_query,omitempty"`
	LastSearchAt    time.Time `json:"last_search_at,omitempty"`
}

type kadSearchKind int

const (
	kadKindSource kadSearchKind = iota
	kadKindKeyword
)

type kadSearch struct {
	kind     kadSearchKind
	query    string
	size     uint64
	searchID string
	started  time.Time
	sent     map[string]bool
}

type kadContact struct {
	ID       hash.Hash
	IP       net.IP
	UDPPort  uint16
	TCPPort  uint16
	Version  uint8
	LastSeen time.Time
	Verified bool
	UDPKey   uint32
}

type kadNode struct {
	e         *Engine
	id        hash.Hash
	udpSecret uint32
	tcpPort   uint16
	udpPort   uint16
	nodesPath string
	stop      chan struct{}

	mu              sync.RWMutex
	contacts        map[string]kadContact
	udpKeys         map[string]uint32
	lookupHits      map[hash.Hash]map[string]time.Time
	bootstrapped    bool
	lastErr         string
	searches        map[hash.Hash]kadSearch
	seed            []store.KadContactState
	published       map[hash.Hash]time.Time
	requests        uint64
	responses       uint64
	results         uint64
	publishAcks     uint64
	udpVerified     bool
	lastSearchQuery string
	lastSearchAt    time.Time
	publishing      bool
	publishSem      chan struct{}
}

func (e *Engine) startKad() {
	e.mu.RLock()
	udp := e.udpConn
	e.mu.RUnlock()
	if udp == nil || e.cfg.KadNodesPath == "" {
		return
	}
	e.mu.RLock()
	id := e.kadID
	seed := append([]store.KadContactState(nil), e.kadSeed...)
	e.mu.RUnlock()
	if id.IsZero() {
		id = randomKadID()
		e.mu.Lock()
		e.kadID = id
		e.mu.Unlock()
	}
	e.mu.RLock()
	secret := e.kadUDPSecret
	e.mu.RUnlock()
	if secret == 0 {
		var secretBuf [4]byte
		_, _ = rand.Read(secretBuf[:])
		secret = binary.LittleEndian.Uint32(secretBuf[:])
		if secret == 0 {
			secret = 1
		}
		e.mu.Lock()
		e.kadUDPSecret = secret
		e.mu.Unlock()
	}
	k := &kadNode{
		e:          e,
		id:         id,
		udpSecret:  secret,
		tcpPort:    e.cfg.ListenPort,
		udpPort:    e.cfg.UDPPort,
		nodesPath:  e.cfg.KadNodesPath,
		stop:       make(chan struct{}),
		contacts:   make(map[string]kadContact),
		udpKeys:    make(map[string]uint32),
		lookupHits: make(map[hash.Hash]map[string]time.Time),
		searches:   make(map[hash.Hash]kadSearch),
		published:  make(map[hash.Hash]time.Time),
		seed:       seed,
		publishSem: make(chan struct{}, 4),
	}
	e.mu.Lock()
	e.kad = k
	e.mu.Unlock()
	e.log.Info("Kad starting", "node_id", id.String(), "udp_port", k.udpPort)
	go k.run()
}

func (e *Engine) stopKad() {
	e.mu.Lock()
	k := e.kad
	e.kad = nil
	e.mu.Unlock()
	if k != nil {
		close(k.stop)
	}
}

func (e *Engine) KadStatus() KadStatus {
	e.mu.RLock()
	k := e.kad
	e.mu.RUnlock()
	if k == nil {
		return KadStatus{Enabled: false}
	}
	return k.status()
}

func (k *kadNode) status() KadStatus {
	k.mu.RLock()
	defer k.mu.RUnlock()
	buckets := make([]int, 32)
	verified := 0
	for _, c := range k.contacts {
		buckets[kadBucket(c.ID, k.id)]++
		if c.Verified {
			verified++
		}
	}
	return KadStatus{
		Enabled:         true,
		Running:         true,
		Bootstrapped:    k.bootstrapped,
		Contacts:        len(k.contacts),
		NodeID:          k.id.String(),
		UDPPort:         k.udpPort,
		LastError:       k.lastErr,
		Searches:        len(k.searches),
		Verified:        verified,
		Pending:         len(k.contacts) - verified,
		Buckets:         buckets,
		Requests:        k.requests,
		Responses:       k.responses,
		Results:         k.results,
		PublishAcks:     k.publishAcks,
		UDPVerified:     k.udpVerified,
		LastSearchQuery: k.lastSearchQuery,
		LastSearchAt:    k.lastSearchAt,
	}
}

func randomKadID() hash.Hash {
	var h hash.Hash
	if _, err := rand.Read(h[:]); err != nil {
		panic("kad: cannot generate node ID: " + err.Error())
	}
	return h
}

func (k *kadNode) run() {
	for _, sc := range k.seed {
		// Contacts saved without a timestamp come from older versions and
		// cannot be trusted; fresh nodes.dat entries replace them.
		if sc.LastSeen.IsZero() || time.Since(sc.LastSeen) > nodesRefreshMaxAge {
			continue
		}
		if id, err := hash.Parse(sc.ID); err == nil {
			if ip := net.ParseIP(sc.IP); ip != nil {
				k.addContact(kadContact{ID: id, IP: ip, UDPPort: sc.UDPPort, TCPPort: sc.TCPPort, Version: sc.Version, LastSeen: sc.LastSeen})
			}
		}
	}
	// Load nodes.dat after persisted contacts: the bootstrap file wins over
	// stale state, and is refreshed automatically when it is old.
	if err := k.loadNodes(false); err != nil {
		k.setError(err)
		k.e.log.Warn("Kad nodes.dat unavailable", "path", k.nodesPath, "err", err)
	}
	k.bootstrap()
	time.AfterFunc(8*time.Second, k.publishExisting)
	ticker := time.NewTicker(45 * time.Second)
	nodesTicker := time.NewTicker(nodesRefreshEvery)
	defer ticker.Stop()
	defer nodesTicker.Stop()
	for {
		select {
		case <-k.stop:
			return
		case <-nodesTicker.C:
			go func() {
				if err := k.loadNodes(true); err != nil {
					k.e.log.Debug("Kad nodes.dat refresh failed", "err", err)
					return
				}
				k.bootstrap()
			}()
		case <-ticker.C:
			k.mu.Lock()
			empty := len(k.contacts) == 0
			for h, search := range k.searches {
				if time.Since(search.started) > 2*time.Minute {
					delete(k.searches, h)
				}
			}
			k.mu.Unlock()
			if empty {
				k.bootstrap()
			}
			k.refresh()
			go k.publishExisting()
		}
	}
}

func (k *kadNode) setError(err error) {
	k.mu.Lock()
	if err == nil {
		k.lastErr = ""
	} else {
		k.lastErr = err.Error()
	}
	k.mu.Unlock()
}

// loadNodes reads nodes.dat. With force, or when the file is missing or older
// than nodesRefreshMaxAge, it downloads a fresh copy first. If the download
// fails but a local copy exists, the local copy is still used.
func (k *kadNode) loadNodes(force bool) error {
	stale := true
	if info, err := os.Stat(k.nodesPath); err == nil {
		stale = time.Since(info.ModTime()) > nodesRefreshMaxAge
	}
	data, err := os.ReadFile(k.nodesPath)
	refreshed := false
	if force || err != nil || stale {
		if remote, ferr := fetchNodes(nodesURL); ferr == nil {
			data, err = remote, nil
			refreshed = true
			tmp := k.nodesPath + ".tmp"
			if werr := os.WriteFile(tmp, data, 0o644); werr == nil {
				werr = os.Rename(tmp, k.nodesPath)
			} else {
				k.e.log.Warn("cannot save nodes.dat", "path", k.nodesPath, "err", werr)
			}
		} else if err != nil {
			return ferr
		}
	}
	if err != nil {
		return err
	}
	contacts, err := parseNodes(data)
	if err != nil {
		return err
	}
	for _, c := range contacts {
		k.addContact(c)
	}
	k.e.log.Info("Kad nodes loaded", "count", len(contacts), "path", k.nodesPath, "refreshed", refreshed)
	return nil
}

func fetchNodes(url string) ([]byte, error) {
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("nodes.dat: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if len(data) < 12 {
		return nil, errors.New("nodes.dat: empty response")
	}
	return data, nil
}

func parseNodes(data []byte) ([]kadContact, error) {
	if len(data) < 4 {
		return nil, errors.New("nodes.dat: short header")
	}
	count := binary.LittleEndian.Uint32(data[:4])
	offset := 4
	entrySize := 25
	version := uint32(0)
	if count == 0 {
		if len(data) < 12 {
			return nil, errors.New("nodes.dat: short v2 header")
		}
		version = binary.LittleEndian.Uint32(data[4:8])
		count = binary.LittleEndian.Uint32(data[8:12])
		offset = 12
		entrySize = 34
		if version < 2 {
			return nil, fmt.Errorf("nodes.dat: unsupported version %d", version)
		}
	}
	if count > 10000 {
		return nil, errors.New("nodes.dat: too many contacts")
	}
	if len(data) < offset+int(count)*entrySize {
		return nil, errors.New("nodes.dat: truncated contacts")
	}
	out := make([]kadContact, 0, count)
	for i := uint32(0); i < count; i++ {
		p := data[offset+int(i)*entrySize:]
		var c kadContact
		copy(c.ID[:], p[:16])
		// nodes.dat stores IPv4 in little-endian order.
		c.IP = net.IPv4(p[19], p[18], p[17], p[16])
		c.UDPPort = binary.LittleEndian.Uint16(p[20:22])
		c.TCPPort = binary.LittleEndian.Uint16(p[22:24])
		c.Version = p[24]
		if version >= 2 {
			// KadUDPKey (8) + verified (1)
			c.Version = p[24]
		}
		c.LastSeen = time.Now()
		if c.UDPPort == 0 || c.IP.IsUnspecified() || c.Version == 0 {
			continue
		}
		out = append(out, c)
	}
	return out, nil
}

func (k *kadNode) addContact(c kadContact) {
	if c.UDPPort == 0 || c.IP == nil || c.ID == k.id || c.Version == 0 {
		return
	}
	if c.IP.To4() == nil || c.IP.IsUnspecified() || c.IP.IsMulticast() {
		return
	}
	if c.LastSeen.IsZero() {
		c.LastSeen = time.Now()
	}
	key := net.JoinHostPort(c.IP.String(), strconv.Itoa(int(c.UDPPort)))
	k.mu.Lock()
	if udpKey := k.udpKeys[key]; udpKey != 0 {
		c.UDPKey = udpKey
	}
	if old, ok := k.contacts[key]; ok {
		c.Verified = c.Verified || old.Verified
		if old.LastSeen.After(c.LastSeen) {
			c.LastSeen = old.LastSeen
		}
	}
	k.contacts[key] = c
	// Enforce a bounded k-bucket. If the bucket is full, replace the
	// oldest unverified contact; never evict a verified one for an
	// unverified newcomer.
	bucket := kadBin(c.ID, k.id)
	var oldestKey string
	var oldest kadContact
	count := 0
	for key, old := range k.contacts {
		if kadBin(old.ID, k.id) != bucket || key == keyOf(c) {
			continue
		}
		count++
		if oldestKey == "" || old.LastSeen.Before(oldest.LastSeen) {
			oldestKey, oldest = key, old
		}
	}
	if count >= kadBucketSize {
		if !c.Verified && oldest.Verified {
			k.mu.Unlock()
			return
		}
		if oldestKey != "" {
			delete(k.contacts, oldestKey)
		}
	}
	if len(k.contacts) > 4096 {
		// Absolute safety cap; bucket limits should normally hit first.
		type pair struct {
			key string
			at  time.Time
		}
		all := make([]pair, 0, len(k.contacts))
		for key, c := range k.contacts {
			all = append(all, pair{key, c.LastSeen})
		}
		sort.Slice(all, func(i, j int) bool { return all[i].at.Before(all[j].at) })
		for i := 0; i < len(all)-3600; i++ {
			delete(k.contacts, all[i].key)
		}
	}
	k.mu.Unlock()
}

func keyOf(c kadContact) string {
	return net.JoinHostPort(c.IP.String(), strconv.Itoa(int(c.UDPPort)))
}

func (k *kadNode) closest(target hash.Hash, n int) []kadContact {
	k.mu.RLock()
	all := make([]kadContact, 0, len(k.contacts))
	for _, c := range k.contacts {
		all = append(all, c)
	}
	k.mu.RUnlock()
	sort.Slice(all, func(i, j int) bool {
		return kadDistanceLess(all[i].ID, all[j].ID, target)
	})
	if n > 0 && len(all) > n {
		all = all[:n]
	}
	return all
}

func kadDistanceLess(a, b, target hash.Hash) bool {
	// Contact IDs arrive in Kad wire form (each 32-bit word reversed) and
	// targets are kept in the same form. Kademlia's XOR distance is defined
	// on the internal hash form, so normalize both before comparing.
	a = kadWireHash(a)
	b = kadWireHash(b)
	target = kadWireHash(target)
	for i := 0; i < 16; i++ {
		da := a[i] ^ target[i]
		db := b[i] ^ target[i]
		if da != db {
			return da < db
		}
	}
	return false
}

// kadBin is the real Kademlia routing bin: the number of leading zero bits
// in the XOR distance. There are 160 possible bins.
func kadBin(id, self hash.Hash) int {
	id = kadWireHash(id)
	self = kadWireHash(self)
	for i := 0; i < 16; i++ {
		d := id[i] ^ self[i]
		for bit := 0; bit < 8; bit++ {
			if d&(1<<uint(7-bit)) != 0 {
				return i*8 + bit
			}
		}
	}
	return 159
}

// kadBucket is the 32-bucket aggregate exposed by the web UI.
func kadBucket(id, self hash.Hash) int {
	return kadBin(kadWireHash(id), kadWireHash(self)) / 5
}

func (k *kadNode) markSeen(ip net.IP, port int) {
	key := net.JoinHostPort(ip.String(), strconv.Itoa(port))
	k.mu.Lock()
	if c, ok := k.contacts[key]; ok {
		c.LastSeen = time.Now()
		c.Verified = true
		k.contacts[key] = c
	}
	k.mu.Unlock()
}

func (k *kadNode) refresh() {
	now := time.Now()
	var ping []kadContact
	k.mu.Lock()
	for key, c := range k.contacts {
		ttl := kadContactTTL
		if c.Verified {
			ttl = 6 * time.Hour
		}
		if now.Sub(c.LastSeen) > ttl {
			delete(k.contacts, key)
			continue
		}
		if now.Sub(c.LastSeen) > 2*time.Minute && len(ping) < 8 {
			ping = append(ping, c)
		}
	}
	k.mu.Unlock()
	for _, c := range ping {
		k.send(c, kadPing, nil)
	}
}

func (k *kadNode) bootstrap() {
	contacts := k.closest(k.id, 12)
	if len(contacts) == 0 {
		return
	}
	for _, c := range contacts {
		k.send(c, kadBootstrapReq, nil)
		k.send(c, kadHelloReq, k.helloPayload())
	}
	k.e.log.Info("Kad bootstrap started", "contacts", len(contacts))
}

func (k *kadNode) helloPayload() []byte {
	b := make([]byte, 0, 19)
	b = append(b, k.id[:]...)
	var tmp [2]byte
	binary.LittleEndian.PutUint16(tmp[:], k.tcpPort)
	b = append(b, tmp[:]...)
	b = append(b, kadVersion, 0) // version, tag count
	return b
}

func (k *kadNode) selfContact() kadContact {
	return kadContact{ID: k.id, TCPPort: k.tcpPort, UDPPort: k.udpPort, Version: kadVersion}
}

func (k *kadNode) send(c kadContact, opcode byte, payload []byte) {
	if c.IP == nil || c.UDPPort == 0 {
		return
	}
	addr := &net.UDPAddr{IP: c.IP.To4(), Port: int(c.UDPPort)}
	if err := k.e.sendUDP(addr, wire.ProtocolKad, opcode, payload); err != nil {
		k.e.log.Debug("Kad send failed", "addr", addr, "opcode", fmt.Sprintf("0x%02X", opcode), "err", err)
	}
}

// sendKadObfuscated sends a Kad2 packet encrypted with the target node ID,
// matching the obfuscation modern eMule/aMule peers use for v6+ contacts.
// kadVerifyKey is aMule's CPrefs::GetUDPVerifyKey: a stable per-peer key
// derived from our secret and the peer address.
func kadVerifyKey(secret uint32, ip net.IP) uint32 {
	ip4 := ip.To4()
	if ip4 == nil {
		ip4 = net.IPv4zero.To4()
	}
	clientID := binary.LittleEndian.Uint32(ip4)
	buf := make([]byte, 8)
	binary.LittleEndian.PutUint32(buf[0:4], clientID)
	binary.LittleEndian.PutUint32(buf[4:8], secret)
	sum := md5.Sum(buf)
	x := binary.LittleEndian.Uint32(sum[0:4]) ^ binary.LittleEndian.Uint32(sum[4:8]) ^
		binary.LittleEndian.Uint32(sum[8:12]) ^ binary.LittleEndian.Uint32(sum[12:16])
	return x%0xFFFFFFFE + 1
}

func buildKadObfuscated(target hash.Hash, opcode byte, payload []byte, receiverKey, senderKey uint32) ([]byte, error) {
	var randomPart [2]byte
	if _, err := rand.Read(randomPart[:]); err != nil {
		return nil, err
	}
	keyData := make([]byte, 18)
	copy(keyData[:16], target[:])
	copy(keyData[16:], randomPart[:])
	sum := md5.Sum(keyData)
	cipher, err := rc4.NewCipher(sum[:])
	if err != nil {
		return nil, err
	}

	header := make([]byte, 16)
	header[0] = 0x04 // Kad marker: node-ID key, not a reserved protocol byte
	copy(header[1:3], randomPart[:])
	var magic [4]byte
	binary.LittleEndian.PutUint32(magic[:], 0x395F2EC1)
	cipher.XORKeyStream(header[3:7], magic[:])
	cipher.XORKeyStream(header[7:8], []byte{0}) // no padding
	var keys [8]byte
	binary.LittleEndian.PutUint32(keys[0:4], receiverKey)
	binary.LittleEndian.PutUint32(keys[4:8], senderKey)
	cipher.XORKeyStream(header[8:16], keys[:])

	plain := make([]byte, 2+len(payload))
	plain[0] = wire.ProtocolKad
	plain[1] = opcode
	copy(plain[2:], payload)
	raw := make([]byte, len(header)+len(plain))
	copy(raw, header)
	cipher.XORKeyStream(raw[16:], plain)
	return raw, nil
}

func (k *kadNode) sendKadObfuscated(c kadContact, opcode byte, payload []byte) error {
	if c.IP == nil || c.UDPPort == 0 || c.ID.IsZero() {
		return nil
	}
	addr := &net.UDPAddr{IP: c.IP.To4(), Port: int(c.UDPPort)}
	key := k.udpKey(c.IP, c.UDPPort)
	var senderKey uint32
	if opcode == kadPublishKey || opcode == kadPublishSrc {
		senderKey = kadVerifyKey(k.udpSecret, c.IP)
	}
	raw, err := buildKadObfuscated(c.ID, opcode, payload, key, senderKey)
	if err != nil {
		return err
	}
	if err := k.e.sendUDPRaw(addr, raw); err != nil {
		k.e.log.Debug("Kad obfuscated send failed", "addr", addr, "opcode", fmt.Sprintf("0x%02X", opcode), "err", err)
		return err
	}
	return nil
}

func (k *kadNode) udpKey(ip net.IP, port uint16) uint32 {
	key := net.JoinHostPort(ip.String(), strconv.Itoa(int(port)))
	k.mu.RLock()
	v := k.udpKeys[key]
	k.mu.RUnlock()
	return v
}

func (k *kadNode) rememberUDPKey(ip net.IP, port uint16, key uint32) {
	if key == 0 {
		return
	}
	name := net.JoinHostPort(ip.String(), strconv.Itoa(int(port)))
	k.mu.Lock()
	if len(k.udpKeys) > 4096 {
		k.udpKeys = make(map[string]uint32)
	}
	k.udpKeys[name] = key
	if c, ok := k.contacts[name]; ok {
		c.UDPKey = key
		k.contacts[name] = c
	}
	k.mu.Unlock()
}

// decryptKadObfuscated opens a node-ID-keyed Kad datagram and returns the
// inner packet plus the peer's sender verify key.
func decryptKadObfuscated(raw []byte, id hash.Hash, receiverKey uint32) (*wire.Packet, uint32, bool, bool) {
	if len(raw) < 18 || raw[0]&0x01 != 0 {
		return nil, 0, false, false
	}
	var keyParts [][]byte
	if raw[0]&0x02 == 0 {
		keyParts = append(keyParts, id[:])
	}
	if receiverKey != 0 {
		var kb [4]byte
		binary.LittleEndian.PutUint32(kb[:], receiverKey)
		keyParts = append(keyParts, kb[:])
	}
	for _, part := range keyParts {
		keyData := make([]byte, len(part)+2)
		copy(keyData, part)
		copy(keyData[len(part):], raw[1:3])
		sum := md5.Sum(keyData)
		cipher, err := rc4.NewCipher(sum[:])
		if err != nil {
			continue
		}
		stream := make([]byte, len(raw)-3)
		cipher.XORKeyStream(stream, raw[3:])
		if len(stream) < 15 || binary.LittleEndian.Uint32(stream[:4]) != 0x395F2EC1 {
			continue
		}
		pad := int(stream[4])
		if len(stream) < 13+pad+2 {
			continue
		}
		receiverGot := binary.LittleEndian.Uint32(stream[5+pad : 9+pad])
		senderKey := binary.LittleEndian.Uint32(stream[9+pad : 13+pad])
		body := stream[13+pad:]
		if body[0] != wire.ProtocolKad || len(body) < 2 {
			continue
		}
		validKey := receiverKey != 0 && receiverGot == receiverKey
		return &wire.Packet{Protocol: wire.ProtocolKad, Opcode: body[1], Payload: body[2:]}, senderKey, validKey, true
	}
	return nil, 0, false, false
}

func (k *kadNode) handle(p *wire.Packet, addr *net.UDPAddr) {
	k.handleWithKey(p, addr, false)
}

func (k *kadNode) handleWithKey(p *wire.Packet, addr *net.UDPAddr, validKey bool) {
	if p.Protocol != wire.ProtocolKad && p.Protocol != wire.ProtocolKadPacked {
		return
	}
	ip := addr.IP.To4()
	if ip == nil {
		return
	}
	k.mu.Lock()
	k.udpVerified = true
	k.mu.Unlock()
	k.e.log.Debug("Kad packet", "opcode", fmt.Sprintf("0x%02X", p.Opcode), "from", addr.String(), "bytes", len(p.Payload))
	switch p.Opcode {
	case kadBootstrapReq:
		k.sendBootstrapRes(ip, addr.Port)
	case kadBootstrapRes:
		k.handleBootstrapRes(p.Payload, ip, addr.Port)
	case kadHelloReq:
		c := k.parseHello(p.Payload, ip, addr.Port)
		k.addContact(c)
		k.e.log.Debug("Kad hello request", "from", addr.String())
		k.send(c, kadHelloRes, k.helloPayload())
	case kadHelloRes:
		c := k.parseHello(p.Payload, ip, addr.Port)
		k.addContact(c)
		k.e.log.Debug("Kad hello response", "from", addr.String())
	case kadHelloResAck:
		// contact acknowledgement; nothing to do
	case kadReq:
		k.handleReq(p.Payload, ip, addr.Port)
	case kadRes:
		k.handleRes(p.Payload, ip, addr.Port)
	case kadSearchRes:
		k.handleSearchRes(p.Payload, validKey)
	case kadSearchSource, kadSearchKey:
		// We are a consumer, not a Kad indexer. Still answer with an empty result.
		k.sendSearchRes(ip, addr.Port, p.Payload)
	case kadPublishRes:
		k.mu.Lock()
		k.publishAcks++
		k.mu.Unlock()
		k.e.log.Debug("Kad publish response", "from", addr.String())
	case kadPing:
		c := kadContact{IP: ip, UDPPort: uint16(addr.Port)}
		k.markSeen(addr.IP, addr.Port)
		k.send(c, kadPong, nil)
	case kadPong:
		k.markSeen(addr.IP, addr.Port)
	}
}

func (k *kadNode) parseHello(payload []byte, ip net.IP, port int) kadContact {
	c := kadContact{IP: ip, UDPPort: uint16(port), Version: kadVersion, LastSeen: time.Now(), Verified: true}
	if len(payload) >= 16 {
		copy(c.ID[:], payload[:16])
	}
	if len(payload) >= 19 {
		c.TCPPort = binary.LittleEndian.Uint16(payload[16:18])
		c.Version = payload[18]
	}
	return c
}

func (k *kadNode) sendBootstrapRes(ip net.IP, port int) {
	contacts := k.closest(k.id, 20)
	var b bytes.Buffer
	b.Write(k.id[:])
	var tmp [2]byte
	binary.LittleEndian.PutUint16(tmp[:], k.tcpPort)
	b.Write(tmp[:])
	b.WriteByte(kadVersion)
	binary.LittleEndian.PutUint16(tmp[:], uint16(len(contacts)))
	b.Write(tmp[:])
	for _, c := range contacts {
		b.Write(contactBytes(c))
	}
	k.send(kadContact{IP: ip, UDPPort: uint16(port)}, kadBootstrapRes, b.Bytes())
}

func (k *kadNode) handleBootstrapRes(payload []byte, ip net.IP, port int) {
	if len(payload) < 19 {
		return
	}
	self := kadContact{IP: ip, UDPPort: uint16(port), TCPPort: binary.LittleEndian.Uint16(payload[16:18]), Version: payload[18], LastSeen: time.Now()}
	copy(self.ID[:], payload[:16])
	k.addContact(self)
	k.send(self, kadHelloReq, k.helloPayload())
	if len(payload) < 21 {
		return
	}
	count := int(binary.LittleEndian.Uint16(payload[19:21]))
	k.e.log.Debug("Kad bootstrap response", "from", ip.String(), "contacts", count)
	off := 21
	for i := 0; i < count && off+25 <= len(payload); i++ {
		if c, ok := contactFromBytes(payload[off : off+25]); ok {
			c.Verified = true // bootstrap contacts are treated as verified like eMule does
			k.addContact(c)
			k.send(c, kadHelloReq, k.helloPayload())
			if off == 21 {
				k.e.log.Debug("Kad first bootstrap contact", "ip", c.IP.String(), "udp", c.UDPPort, "tcp", c.TCPPort, "version", c.Version)
			}
		}
		off += 25
	}
	k.mu.Lock()
	wasBootstrapped := k.bootstrapped
	k.bootstrapped = len(k.contacts) > 0
	contacts := len(k.contacts)
	k.mu.Unlock()
	k.setError(nil)
	if !wasBootstrapped && contacts > 0 {
		k.e.RecordEvent("kad", "ok", "Kad conectado y bootstrapped", fmt.Sprintf("Contactos: %d\nUDP: %d", contacts, k.udpPort))
	}
}

func (k *kadNode) handleReq(payload []byte, ip net.IP, port int) {
	if len(payload) < 33 {
		return
	}
	typ := payload[0] & 0x1F
	if typ == 0 {
		return
	}
	var target hash.Hash
	copy(target[:], payload[1:17])
	var receiver hash.Hash
	copy(receiver[:], payload[17:33])
	if receiver != k.id {
		return
	}
	contacts := k.closest(target, 20)
	var b bytes.Buffer
	b.Write(target[:])
	b.WriteByte(byte(len(contacts)))
	for _, c := range contacts {
		b.Write(contactBytes(c))
	}
	k.send(kadContact{IP: ip, UDPPort: uint16(port)}, kadRes, b.Bytes())
}

func (k *kadNode) handleRes(payload []byte, ip net.IP, port int) {
	if len(payload) < 17 {
		return
	}
	var target hash.Hash
	copy(target[:], payload[:16])
	key := net.JoinHostPort(ip.String(), strconv.Itoa(port))
	k.mu.Lock()
	if k.lookupHits == nil {
		k.lookupHits = make(map[hash.Hash]map[string]time.Time)
	}
	hits := k.lookupHits[target]
	if hits == nil {
		if len(k.lookupHits) > 128 {
			k.lookupHits = make(map[hash.Hash]map[string]time.Time)
		}
		hits = make(map[string]time.Time)
		k.lookupHits[target] = hits
	}
	hits[key] = time.Now()
	search, hasSourceSearch := k.searches[target]
	lateSource := hasSourceSearch && search.kind == kadKindSource && !search.sent[key]
	if lateSource {
		if search.sent == nil {
			search.sent = make(map[string]bool)
		}
		search.sent[key] = true
		k.searches[target] = search
	}
	responder := k.contacts[key]
	k.mu.Unlock()
	if lateSource {
		if responder.IP == nil {
			responder = kadContact{IP: ip, UDPPort: uint16(port)}
		}
		k.mu.Lock()
		k.requests++
		k.mu.Unlock()
		k.sendSearchRequest(responder, target, kadKindSource, search.size)
	}
	count := int(payload[16])
	k.e.log.Debug("Kad find-node response", "from", net.JoinHostPort(ip.String(), strconv.Itoa(port)), "contacts", count)
	off := 17
	for i := 0; i < count && off+25 <= len(payload); i++ {
		if c, ok := contactFromBytes(payload[off : off+25]); ok {
			c.Verified = true // bootstrap contacts are treated as verified like eMule does
			k.addContact(c)
		}
		off += 25
	}
	k.mu.Lock()
	k.bootstrapped = len(k.contacts) > 0
	k.mu.Unlock()
}

func (k *kadNode) handleSearchRes(payload []byte, validKey bool) {
	if len(payload) < 34 {
		return
	}
	var target hash.Hash
	copy(target[:], payload[16:32])
	k.mu.RLock()
	search, known := k.searches[target]
	k.mu.RUnlock()
	if !known {
		k.e.log.Debug("Kad search response for unknown target", "target", target.String(), "bytes", len(payload))
		return
	}
	count := int(binary.LittleEndian.Uint16(payload[32:34]))
	k.mu.Lock()
	k.responses++
	k.results += uint64(count)
	k.mu.Unlock()
	k.e.log.Debug("Kad search response", "hash", target.String(), "results", count, "kind", search.kind)
	r := bytes.NewReader(payload[34:])
	var sources []ed2k.Source
	var files []SearchResult
	for i := 0; i < count; i++ {
		var answer hash.Hash
		if _, err := io.ReadFull(r, answer[:]); err != nil {
			break
		}
		tagCount, err := r.ReadByte()
		if err != nil {
			break
		}
		tags, err := wire.ReadTags(r, int(tagCount))
		if err != nil {
			break
		}
		if search.kind == kadKindSource {
			var ip net.IP
			var port uint16
			for _, t := range tags {
				switch kadTagByte(t) {
				case kadTagSourceIP:
					if ip == nil {
						ip = ipFromKadTag(t)
					}
				case kadTagSourcePort:
					port = uint16(t.Uint)
				case kadTagSourceUDP:
					if port == 0 {
						port = uint16(t.Uint)
					}
				}
			}
			if ip != nil && port != 0 {
				sources = append(sources, ed2k.Source{ClientID: ed2k.HighIDFromIP(ip), Port: port})
			}
			continue
		}
		name, size, typ, sourceCount := kadFileTags(tags)
		if name == "" && size == 0 {
			continue
		}
		files = append(files, SearchResult{
			Hash:    kadWireHash(answer).String(),
			Name:    name,
			Size:    size,
			Type:    normalizeFileType(typ, name),
			Network: "Kad",
			Sources: sourceCount,
		})
	}
	if len(sources) > 0 {
		fileHash := kadWireHash(target)
		k.e.log.Debug("Kad sources received", "hash", fileHash.String(), "count", len(sources))
		k.e.onFoundSources(fileHash, sources)
	}
	if len(files) > 0 {
		k.e.log.Info("Kad search results", "query", search.query, "count", len(files))
		k.e.onSearchResultsFor(search.searchID, files)
	}
}

func kadFileTags(tags []wire.Tag) (name string, size uint64, typ string, sources int) {
	for _, t := range tags {
		switch kadTagByte(t) {
		case 0x01:
			if name == "" && (t.Type == wire.TagString || (t.Type >= wire.TagStr1 && t.Type <= wire.TagStr16)) {
				name = t.Str
			}
		case 0x02:
			size = uint64(t.Uint)
		case 0x3A:
			size |= uint64(t.Uint) << 32
		case 0x03:
			if t.Type == wire.TagString || (t.Type >= wire.TagStr1 && t.Type <= wire.TagStr16) {
				typ = t.Str
			}
		case 0x15:
			sources = int(t.Uint)
		}
	}
	return
}

func (k *kadNode) sendSearchRes(ip net.IP, port int, request []byte) {
	if len(request) < 16 {
		return
	}
	var target hash.Hash
	copy(target[:], request[:16])
	var b bytes.Buffer
	b.Write(k.id[:])
	b.Write(target[:])
	b.Write([]byte{0, 0}) // zero results
	k.send(kadContact{IP: ip, UDPPort: uint16(port)}, kadSearchRes, b.Bytes())
}

// kadWireHash converts an eD2k MD4 value to the 128-bit Kad wire order.
// Kad stores four little-endian 32-bit chunks, so the bytes of each chunk are
// reversed relative to the eD2k/file-hash representation.
func kadWireHash(h hash.Hash) hash.Hash {
	var out hash.Hash
	for i := 0; i < 16; i += 4 {
		out[i], out[i+1], out[i+2], out[i+3] = h[i+3], h[i+2], h[i+1], h[i]
	}
	return out
}

func (k *kadNode) sendSearchRequest(c kadContact, target hash.Hash, kind kadSearchKind, size uint64) {
	var payload bytes.Buffer
	payload.Write(target[:])
	var start [2]byte
	payload.Write(start[:])
	var opcode byte = kadSearchKey
	if kind == kadKindSource {
		opcode = kadSearchSource
		var sizeBuf [8]byte
		binary.LittleEndian.PutUint64(sizeBuf[:], size)
		payload.Write(sizeBuf[:])
	}
	if kind == kadKindSource {
		// Kad2 nodes get the obfuscated form too; plaintext is sent as well
		// because older/legacy nodes only answer the clear request.
		if c.Version >= 6 && !c.ID.IsZero() {
			if err := k.sendKadObfuscated(c, opcode, payload.Bytes()); err == nil {
				k.e.log.Debug("Kad source request sent obfuscated", "addr", c.IP.String(), "port", c.UDPPort)
			}
		}
		k.send(c, opcode, payload.Bytes())
		k.e.log.Debug("Kad source request sent plain", "addr", c.IP.String(), "port", c.UDPPort)
		return
	}
	if c.Version >= 6 && !c.ID.IsZero() {
		if err := k.sendKadObfuscated(c, opcode, payload.Bytes()); err == nil {
			return
		}
	}
	k.send(c, opcode, payload.Bytes())
}

func (k *kadNode) markSearchSent(target hash.Hash, key string) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	search, ok := k.searches[target]
	if !ok {
		return false
	}
	if search.sent == nil {
		search.sent = make(map[string]bool)
	}
	if search.sent[key] {
		return false
	}
	search.sent[key] = true
	k.searches[target] = search
	return true
}

func (k *kadNode) startSearch(target hash.Hash, kind kadSearchKind, query string, size uint64, searchID ...string) {
	k.mu.Lock()
	if search, ok := k.searches[target]; ok && time.Since(search.started) < 30*time.Second {
		k.mu.Unlock()
		return
	}
	id := ""
	if len(searchID) > 0 {
		id = searchID[0]
	}
	k.searches[target] = kadSearch{kind: kind, query: query, size: size, searchID: id, started: time.Now(), sent: make(map[string]bool)}
	k.lastSearchQuery = query
	k.lastSearchAt = time.Now()
	k.mu.Unlock()

	k.e.log.Info("Kad search started", "target", target.String(), "query", query, "kind", kind)
	go func() {
		// Iterative node lookup: ask the closest untried contacts, add the
		// contacts they return, and repeat until the frontier stops moving.
		tried := make(map[string]bool)
		for round := 0; round < 12; round++ {
			contacts := k.closest(target, 24)
			sent := 0
			for _, c := range contacts {
				key := net.JoinHostPort(c.IP.String(), strconv.Itoa(int(c.UDPPort)))
				if tried[key] {
					continue
				}
				tried[key] = true
				k.mu.Lock()
				k.requests++
				k.mu.Unlock()
				var payload bytes.Buffer
				payload.WriteByte(0x0B)
				payload.Write(target[:])
				payload.Write(c.ID[:])
				k.sendLookup(c, payload.Bytes())
				sent++
				if sent >= 8 {
					break
				}
			}
			if sent == 0 && round > 0 {
				break
			}
			time.Sleep(400 * time.Millisecond)
		}
		time.Sleep(300 * time.Millisecond)
		contacts := k.lookupResponders(target)
		// Always include the closest table nodes as storage-point candidates;
		// responders alone can miss the node that actually holds the index.
		for _, c := range k.closest(target, 16) {
			key := net.JoinHostPort(c.IP.String(), strconv.Itoa(int(c.UDPPort)))
			seen := false
			for _, existing := range contacts {
				if net.JoinHostPort(existing.IP.String(), strconv.Itoa(int(existing.UDPPort))) == key {
					seen = true
					break
				}
			}
			if !seen {
				contacts = append(contacts, c)
			}
		}
		if len(contacts) == 0 {
			contacts = k.closest(target, 1000)
		}
		for _, c := range contacts {
			key := net.JoinHostPort(c.IP.String(), strconv.Itoa(int(c.UDPPort)))
			if !k.markSearchSent(target, key) {
				continue
			}
			k.mu.Lock()
			k.requests++
			k.mu.Unlock()
			k.sendSearchRequest(c, target, kind, size)
		}
		k.e.log.Debug("Kad search request sent", "target", target.String(), "nodes", len(contacts), "kind", kind)
	}()
}

// SearchKeyword asks Kad for keyword results (one token at a time).
func (e *Engine) SearchKeyword(query string) {
	e.SearchKeywordFor(query, "")
}

// SearchKeywordFor tags Kad results with the UI search session that started
// them.
func (e *Engine) SearchKeywordFor(query, searchID string) {
	e.mu.RLock()
	k := e.kad
	e.mu.RUnlock()
	if k == nil {
		return
	}
	seen := map[string]bool{}
	for _, token := range strings.Fields(strings.ToLower(query)) {
		token = strings.Trim(token, ".,;:!?()[]{}<>\"'`")
		if len(token) < 2 || seen[token] {
			continue
		}
		seen[token] = true
		k.startSearch(kadWireHash(hash.Sum([]byte(token))), kadKindKeyword, token, 0, searchID)
		if len(seen) >= 4 {
			break
		}
	}
}

// SearchSources asks Kad for sources of a file. It is safe to call repeatedly.
func (e *Engine) SearchSources(h hash.Hash, size uint64) {
	e.mu.RLock()
	k := e.kad
	e.mu.RUnlock()
	if k != nil {
		k.startSearch(kadWireHash(h), kadKindSource, "", size)
	}
}

func kadTagByte(t wire.Tag) byte {
	if len(t.Name) == 1 {
		return t.Name[0]
	}
	if t.Name == "" {
		return t.NameID
	}
	return 0
}

func ipFromKadTag(t wire.Tag) net.IP {
	v := uint32(t.Uint)
	// Kad tags carry the IPv4 value in network byte order. On the wire
	// the integer is little-endian, so decode those four bytes directly.
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], v)
	ip := net.IP(b[:])
	if !ip.IsUnspecified() && !ip.IsMulticast() {
		return ip
	}
	return ed2k.IPFromHighID(v)
}

func contactBytes(c kadContact) []byte {
	b := make([]byte, 25)
	copy(b[:16], c.ID[:])
	if ip4 := c.IP.To4(); ip4 != nil {
		b[16], b[17], b[18], b[19] = ip4[3], ip4[2], ip4[1], ip4[0]
	}
	binary.LittleEndian.PutUint16(b[20:22], c.UDPPort)
	binary.LittleEndian.PutUint16(b[22:24], c.TCPPort)
	b[24] = c.Version
	return b
}

func contactFromBytes(b []byte) (kadContact, bool) {
	if len(b) < 25 {
		return kadContact{}, false
	}
	var c kadContact
	copy(c.ID[:], b[:16])
	c.IP = net.IPv4(b[19], b[18], b[17], b[16])
	c.UDPPort = binary.LittleEndian.Uint16(b[20:22])
	c.TCPPort = binary.LittleEndian.Uint16(b[22:24])
	c.Version = b[24]
	c.LastSeen = time.Now()
	return c, c.UDPPort != 0 && c.Version != 0 && c.IP.To4() != nil
}

func (k *kadNode) snapshotContacts() []store.KadContactState {
	k.mu.RLock()
	defer k.mu.RUnlock()
	out := make([]store.KadContactState, 0, len(k.contacts))
	for _, c := range k.contacts {
		if time.Since(c.LastSeen) > nodesRefreshMaxAge {
			continue
		}
		out = append(out, store.KadContactState{
			ID:       c.ID.String(),
			IP:       c.IP.String(),
			UDPPort:  c.UDPPort,
			TCPPort:  c.TCPPort,
			Version:  c.Version,
			LastSeen: c.LastSeen,
		})
	}
	return out
}

// KadNodeSnapshot is one entry exposed in the Servers/Kad view.
type KadNodeSnapshot struct {
	ID       string    `json:"id"`
	IP       string    `json:"ip"`
	UDPPort  uint16    `json:"udp_port"`
	TCPPort  uint16    `json:"tcp_port"`
	Version  uint8     `json:"version"`
	Verified bool      `json:"verified"`
	Bucket   int       `json:"bucket"`
	LastSeen time.Time `json:"last_seen"`
}

func (k *kadNode) snapshots() []KadNodeSnapshot {
	k.mu.RLock()
	out := make([]KadNodeSnapshot, 0, len(k.contacts))
	for _, c := range k.contacts {
		out = append(out, KadNodeSnapshot{
			ID: c.ID.String(), IP: c.IP.String(), UDPPort: c.UDPPort, TCPPort: c.TCPPort,
			Version: c.Version, Verified: c.Verified, Bucket: kadBucket(c.ID, k.id), LastSeen: c.LastSeen,
		})
	}
	k.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Bucket != out[j].Bucket {
			return out[i].Bucket < out[j].Bucket
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (e *Engine) KadNodes() []KadNodeSnapshot {
	e.mu.RLock()
	k := e.kad
	e.mu.RUnlock()
	if k == nil {
		return []KadNodeSnapshot{}
	}
	return k.snapshots()
}

func (e *Engine) BootstrapKad() {
	e.mu.RLock()
	k := e.kad
	e.mu.RUnlock()
	if k != nil {
		k.bootstrap()
	}
}

func (e *Engine) ReloadKadNodes() {
	e.mu.RLock()
	k := e.kad
	e.mu.RUnlock()
	if k != nil {
		go func() {
			if err := k.loadNodes(true); err != nil {
				k.setError(err)
			}
			k.bootstrap()
		}()
	}
}

func (k *kadNode) publishExisting() {
	if k.e == nil {
		return
	}
	k.mu.Lock()
	if k.publishing {
		k.mu.Unlock()
		return
	}
	k.publishing = true
	k.mu.Unlock()
	defer func() {
		k.mu.Lock()
		k.publishing = false
		k.mu.Unlock()
	}()
	files := k.e.Sharing().Files
	for i, f := range files {
		if f.Paused {
			continue
		}
		h, err := hash.Parse(f.Hash)
		if err != nil {
			continue
		}
		k.publishFile(h, f.Name, f.Size)
		if i+1 < len(files) {
			// Stagger publications so a large share list does not flood the
			// local UDP socket and the closest Kad nodes all at once.
			select {
			case <-k.stop:
				return
			case <-time.After(1500 * time.Millisecond):
			}
		}
	}
}

// PublishKad publishes a completed file to Kad. It is safe to call from the
// engine after a download completes.
func (e *Engine) PublishKad(h hash.Hash) {
	e.mu.RLock()
	k := e.kad
	e.mu.RUnlock()
	if k == nil {
		return
	}
	d := e.findSharedFile(h)
	if d == nil {
		return
	}
	d.mu.RLock()
	if d.State != DownloadComplete || d.Path == "" {
		d.mu.RUnlock()
		return
	}
	name, size := d.Name, d.Size
	d.mu.RUnlock()
	k.publishFile(h, name, size)
}

func (k *kadNode) publishFile(h hash.Hash, name string, size uint64) {
	if h.IsZero() || name == "" {
		return
	}
	k.mu.Lock()
	if last := k.published[h]; !last.IsZero() && time.Since(last) < time.Hour {
		k.mu.Unlock()
		return
	}
	k.published[h] = time.Now()
	k.mu.Unlock()

	k.e.mu.RLock()
	cfg := k.e.cfg
	status := k.e.status
	k.e.mu.RUnlock()
	if cfg.DisableSharing {
		return
	}
	var sourceIP net.IP
	if !status.LowID && status.ClientID != 0 {
		sourceIP = ed2k.IPFromHighID(status.ClientID)
	}
	if sourceIP == nil {
		// Without a public HighID we cannot publish a dialable source.
		return
	}

	sizeTag := wire.NewTagUint32(0x02, uint32(size))
	if size > 0xFFFFFFFF {
		sizeTag = wire.NewTagUint64(0x02, size)
	}
	sourceTags := []wire.Tag{
		wire.NewTagUint8(0xFF, 1), // high-ID ed2k source
		wire.NewTagUint16(0xFD, cfg.ListenPort),
		sizeTag,
		wire.NewTagUint8(0xF3, 3), // crypt supported + requested
	}
	var sourceBody bytes.Buffer
	wireFileHash := kadWireHash(h)
	sourceBody.Write(wireFileHash[:])
	wireUserHash := kadWireHash(k.e.cfg.UserHash)
	sourceBody.Write(wireUserHash[:])
	sourceBody.WriteByte(byte(len(sourceTags)))
	for _, t := range sourceTags {
		raw, err := t.MarshalKad()
		if err != nil {
			return
		}
		sourceBody.Write(raw)
	}
	k.startPublish(kadWireHash(h), kadPublishSrc, sourceBody.Bytes())

	// Publish the file under its meaningful name keywords.
	keyTags := []wire.Tag{
		wire.NewTagString(0x01, name),
		wire.NewTagUint64(0x02, size),
		wire.NewTagUint32(0x15, 1),
		wire.NewTagString(0x03, kadFileType(name)),
	}
	seen := map[string]bool{}
	for _, token := range kadKeywords(name) {
		if seen[token] {
			continue
		}
		seen[token] = true
		key := kadWireHash(hash.Sum([]byte(token)))
		var body bytes.Buffer
		body.Write(key[:])
		var count [2]byte
		binary.LittleEndian.PutUint16(count[:], 1)
		body.Write(count[:])
		body.Write(wireFileHash[:])
		body.WriteByte(byte(len(keyTags)))
		for _, t := range keyTags {
			raw, err := t.MarshalKad()
			if err != nil {
				return
			}
			body.Write(raw)
		}
		k.startPublish(key, kadPublishKey, body.Bytes())
		if len(seen) >= 8 {
			break
		}
	}
	k.e.log.Info("Kad publishing file", "hash", h.String(), "name", name, "keywords", len(seen))
	k.e.log.Debug("Kad file published", "hash", h.String(), "name", name, "keywords", len(seen))
}

func kadKeywords(name string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r >= 0x80)
	}) {
		if len(f) >= 3 {
			out = append(out, f)
		}
	}
	return out
}

func kadFileType(name string) string {
	t := normalizeFileType("", name)
	switch t {
	case "Vídeo":
		return "Video"
	case "Audio":
		return "Audio"
	case "Imagen":
		return "Image"
	case "Documento":
		return "Doc"
	case "Archivo comprimido", "Imagen de disco":
		return "Pro"
	default:
		return "Pro"
	}
}

func (k *kadNode) lookupResponders(target hash.Hash) []kadContact {
	k.mu.RLock()
	hits := k.lookupHits[target]
	out := make([]kadContact, 0, len(hits))
	for key := range hits {
		if c, ok := k.contacts[key]; ok {
			out = append(out, c)
		}
	}
	k.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return kadDistanceLess(out[i].ID, out[j].ID, target) })
	return out
}

func (k *kadNode) sendLookup(c kadContact, payload []byte) {
	if c.Version >= 6 {
		if err := k.sendKadObfuscated(c, kadReq, payload); err == nil {
			return
		}
	}
	k.send(c, kadReq, payload)
}

func (k *kadNode) startPublish(target hash.Hash, opcode byte, payload []byte) {
	go func() {
		if k.publishSem != nil {
			k.publishSem <- struct{}{}
			defer func() { <-k.publishSem }()
		}
		// Publish only to nodes close enough to the target. A plain
		// "closest in our table" is often outside the receiver's
		// SEARCHTOLERANCE, so do the same iterative lookup as a search.
		tried := make(map[string]bool)
		for round := 0; round < 12; round++ {
			contacts := k.closest(target, 24)
			sent := 0
			for _, c := range contacts {
				key := net.JoinHostPort(c.IP.String(), strconv.Itoa(int(c.UDPPort)))
				if tried[key] {
					continue
				}
				tried[key] = true
				var req bytes.Buffer
				req.WriteByte(11) // request 11 closest contacts
				req.Write(target[:])
				req.Write(c.ID[:])
				k.sendLookup(c, req.Bytes())
				sent++
				if sent >= 8 {
					break
				}
			}
			if sent == 0 && round > 0 {
				break
			}
			time.Sleep(400 * time.Millisecond)
		}
		candidates := k.lookupResponders(target)
		closest := make([]kadContact, 0, 64)
		for _, c := range candidates {
			ci := kadWireHash(c.ID)
			ti := kadWireHash(target)
			d := binary.BigEndian.Uint32(ci[:4]) ^ binary.BigEndian.Uint32(ti[:4])
			if uint64(d) <= 16777216 {
				closest = append(closest, c)
				if len(closest) >= 64 {
					break
				}
			}
		}
		if len(closest) == 0 {
			k.e.log.Debug("Kad publish skipped: no node within tolerance", "target", target.String())
			return
		}
		for _, c := range closest {
			// Plaintext publishing is accepted by eMule/aMule and avoids
			// depending on a per-peer UDP key for the first publish.
			k.send(c, opcode, payload)
		}
		k.e.log.Debug("Kad publish sent", "target", target.String(), "opcode", opcode, "nodes", len(closest))
	}()
}

func (k *kadNode) debugContacts() string {
	contacts := k.closest(k.id, 5)
	var b bytes.Buffer
	for _, c := range contacts {
		b.WriteString(hex.EncodeToString(c.ID[:4]))
		b.WriteString(" ")
		b.WriteString(c.IP.String())
		b.WriteString("\n")
	}
	return b.String()
}

func (e *Engine) handleKadEncrypted(raw []byte, addr *net.UDPAddr) bool {
	e.mu.RLock()
	k := e.kad
	e.mu.RUnlock()
	if k == nil {
		return false
	}
	receiverKey := kadVerifyKey(k.udpSecret, addr.IP)
	p, senderKey, validKey, ok := decryptKadObfuscated(raw, k.id, receiverKey)
	if !ok {
		return false
	}
	if senderKey != 0 {
		k.rememberUDPKey(addr.IP, uint16(addr.Port), senderKey)
	}
	k.handleWithKey(p, addr, validKey)
	return true
}

func (e *Engine) handleKadDatagram(p *wire.Packet, addr *net.UDPAddr) {
	if p.IsPacked() {
		u, err := p.Unpack(wire.MaxDecompressed, wire.ProtocolKad)
		if err != nil {
			return
		}
		p = u
	}
	e.mu.RLock()
	k := e.kad
	e.mu.RUnlock()
	if k != nil {
		k.handle(p, addr)
	}
}

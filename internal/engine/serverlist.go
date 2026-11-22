package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"mulez/internal/ed2k"
	"mulez/internal/store"
)

// ServerListUpdate summarizes one attempt to refresh the eD2k server list.
type ServerListUpdate struct {
	Source  string `json:"source"`
	Servers int    `json:"servers"`
	Added   int    `json:"added"`
	Total   int    `json:"total"`
	Unknown int    `json:"unknown"`
}

type serverListResult struct {
	source  string
	servers int
	added   int
	total   int
	err     error
}

// serverMetURLs are public server.met mirrors, tried in order when the
// connected server does not answer OP_GETSERVERLIST.
var serverMetURLs = []string{
	"https://upd.emule-security.org/server.met",
	"http://upd.emule-security.org/server.met",
}

// RequestServerList asks the connected server for its list of servers. The
// response is merged asynchronously when it arrives.
func (e *Engine) RequestServerList() {
	e.mu.RLock()
	c := e.server
	e.mu.RUnlock()
	if c == nil {
		return
	}
	if err := c.Send(ed2k.OpGetServerList, nil); err != nil {
		e.log.Debug("server list request failed", "err", err)
		return
	}
	e.log.Debug("server list requested", "addr", c.addr)
}

// UpdateServerList refreshes the known servers from the connected eD2k server
// and, if it does not answer, from the public server.met mirrors.
func (e *Engine) UpdateServerList(ctx context.Context) (ServerListUpdate, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var lastErr error
	if st := e.Status(); st.ClientID != 0 {
		e.serverListMu.Lock()
		unsupported := e.serverListUnsupported[st.ServerAddr]
		e.serverListMu.Unlock()
		if time.Since(unsupported) > 30*time.Minute {
			res, err := e.requestServerListFromServer(ctx)
			if err == nil {
				return ServerListUpdate{Source: "servidor", Servers: res.servers, Added: res.added, Total: res.total}, nil
			}
			lastErr = err
		}
	}
	for _, url := range serverMetURLs {
		entries, err := downloadServerMet(ctx, url)
		if err != nil {
			lastErr = err
			continue
		}
		added, total := e.mergeServerMet(entries)
		return ServerListUpdate{
			Source: "server.met (" + serverMetHost(url) + ")", Servers: len(entries),
			Added: added, Total: total,
		}, nil
	}
	if lastErr == nil {
		lastErr = errors.New("la red no ha devuelto servidores nuevos")
	}
	return ServerListUpdate{}, lastErr
}

func (e *Engine) requestServerListFromServer(ctx context.Context) (serverListResult, error) {
	e.mu.RLock()
	c := e.server
	e.mu.RUnlock()
	if c == nil {
		return serverListResult{}, errors.New("no hay servidor conectado")
	}
	ch := make(chan serverListResult, 1)
	e.serverListMu.Lock()
	e.serverListWait = ch
	e.serverListMu.Unlock()
	defer func() {
		e.serverListMu.Lock()
		if e.serverListWait == ch {
			e.serverListWait = nil
		}
		e.serverListMu.Unlock()
	}()
	if err := c.Send(ed2k.OpGetServerList, nil); err != nil {
		return serverListResult{}, err
	}
	runCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	select {
	case <-runCtx.Done():
		e.serverListMu.Lock()
		e.serverListUnsupported[c.addr] = time.Now()
		e.serverListMu.Unlock()
		return serverListResult{}, errors.New("el servidor no respondió a la petición de lista")
	case res := <-ch:
		if res.err != nil {
			return serverListResult{}, res.err
		}
		e.serverListMu.Lock()
		delete(e.serverListUnsupported, c.addr)
		e.serverListMu.Unlock()
		return res, nil
	}
}

func (e *Engine) handleServerList(list *ed2k.ServerList) {
	if list == nil {
		return
	}
	added, total := e.mergeServerList(list.Servers)
	e.serverListMu.Lock()
	ch := e.serverListWait
	e.serverListWait = nil
	e.serverListMu.Unlock()
	if ch != nil {
		ch <- serverListResult{source: "servidor", servers: len(list.Servers), added: added, total: total}
	}
	if added > 0 {
		e.RecordEvent("connection", "ok", "Lista de servidores actualizada",
			fmt.Sprintf("Servidores recibidos: %d\nNuevos: %d\nTotal conocido: %d", len(list.Servers), added, total))
		go e.EnrichUnknownServers()
	}
}

func (e *Engine) mergeServerMet(entries []ed2k.ServerMetEntry) (added, total int) {
	addrs := make([]ed2k.ServerAddr, 0, len(entries))
	for _, entry := range entries {
		addrs = append(addrs, ed2k.ServerAddr{IP: entry.IP, Port: entry.Port})
	}
	added, total = e.mergeServerList(addrs)
	// server.met carries names, descriptions and user counts: enrich the new
	// entries without touching existing pings or usage data.
	if added == 0 {
		return added, total
	}
	e.mu.Lock()
	for _, entry := range entries {
		addr := net.JoinHostPort(entry.IP.String(), fmt.Sprintf("%d", entry.Port))
		for i := range e.knownServers {
			if e.knownServers[i].Addr != addr {
				continue
			}
			if e.knownServers[i].Name == "" {
				e.knownServers[i].Name = entry.Name
			}
			if e.knownServers[i].Description == "" {
				e.knownServers[i].Description = tagString(entry.Tags, ed2k.TagServerDesc)
			}
			break
		}
	}
	e.mu.Unlock()
	e.persist()
	return added, total
}

// mergeServerList adds unknown servers, keeping the existing entries (with
// their names, pings and counters) untouched.
func (e *Engine) mergeServerList(addrs []ed2k.ServerAddr) (added, total int) {
	e.mu.Lock()
	existing := make(map[string]bool, len(e.knownServers))
	for _, s := range e.knownServers {
		existing[s.Addr] = true
	}
	for _, a := range addrs {
		if len(e.knownServers) >= 500 {
			break
		}
		if !validServerAddr(a) {
			continue
		}
		addr := net.JoinHostPort(a.IP.String(), fmt.Sprintf("%d", a.Port))
		if existing[addr] {
			continue
		}
		existing[addr] = true
		e.knownServers = append(e.knownServers, store.ServerState{Addr: addr, LastSeen: time.Now()})
		added++
	}
	total = len(e.knownServers)
	e.mu.Unlock()
	if added > 0 {
		e.persist()
	}
	return added, total
}

// UnknownServerCount returns how many known servers still lack identification.
func (e *Engine) UnknownServerCount() int {
	e.mu.RLock()
	defer e.mu.RUnlock()
	count := 0
	for _, srv := range e.knownServers {
		if srv.Name == "" {
			count++
		}
	}
	return count
}

func validServerAddr(a ed2k.ServerAddr) bool {
	ip := a.IP.To4()
	if ip == nil || a.Port == 0 {
		return false
	}
	if ip.IsUnspecified() || ip.IsLoopback() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
		return false
	}
	return true
}

func downloadServerMet(ctx context.Context, url string) ([]ed2k.ServerMetEntry, error) {
	runCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(runCtx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "MuleZ server.met updater")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	entries, err := ed2k.ParseServerMet(io.LimitReader(resp.Body, 5<<20))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", url, err)
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("%s: lista vacía", url)
	}
	return entries, nil
}

// serverMetHost is used in logs and reports to avoid leaking full URLs with
// query strings.
func serverMetHost(url string) string {
	if i := strings.Index(url, "://"); i >= 0 {
		url = url[i+3:]
	}
	if i := strings.IndexByte(url, '/'); i >= 0 {
		url = url[:i]
	}
	return url
}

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
	"https://edk.peerates.net/servers.met",
	"https://shortypower.org/server.met",
	"https://ed2k.sharing-devils.to/server.met",
	"https://www.gypes.com/api/emule-lists/server.met",
	"https://telemacore.github.io/ed2k-server-list/server.met",
	"https://www.gruk.org/server.met",
}

// Plain HTTP is only used when every HTTPS mirror failed.
var serverMetFallbackURLs = []string{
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

// StartServerListRefresh refreshes the server list after boot and then twice a
// day, so new servers and names appear without pressing the button.
func (e *Engine) StartServerListRefresh() {
	e.serverListMu.Lock()
	if e.serverListRefreshStop != nil {
		e.serverListMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.serverListRefreshStop = cancel
	e.serverListMu.Unlock()

	e.serverListRefreshWG.Add(1)
	go func() {
		defer e.serverListRefreshWG.Done()
		timer := time.NewTimer(30 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				runCtx, runCancel := context.WithTimeout(ctx, 40*time.Second)
				update, err := e.UpdateServerList(runCtx)
				runCancel()
				if err != nil {
					e.log.Debug("automatic server list refresh failed", "err", err)
				} else {
					e.log.Info("server list refreshed", "source", update.Source, "added", update.Added, "total", update.Total)
					go e.EnrichUnknownServers()
				}
				timer.Reset(12 * time.Hour)
			}
		}
	}()
}

func (e *Engine) stopServerListRefresh() {
	e.serverListMu.Lock()
	cancel := e.serverListRefreshStop
	e.serverListRefreshStop = nil
	e.serverListMu.Unlock()
	if cancel != nil {
		cancel()
		e.serverListRefreshWG.Wait()
	}
}

// UpdateServerList refreshes the known servers from the connected eD2k server
// and from the public server.met mirrors. OP_SERVERLIST only carries bare
// addresses, so the mirrors are always consulted to name them.
func (e *Engine) UpdateServerList(ctx context.Context) (ServerListUpdate, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var lastErr error
	update := ServerListUpdate{}
	serverOK := false
	if st := e.Status(); st.ClientID != 0 {
		e.serverListMu.Lock()
		unsupported := e.serverListUnsupported[st.ServerAddr]
		e.serverListMu.Unlock()
		if time.Since(unsupported) > 30*time.Minute {
			res, err := e.requestServerListFromServer(ctx)
			if err == nil {
				serverOK = true
				update.Servers += res.servers
				update.Added += res.added
			} else {
				lastErr = err
			}
		}
	}
	mirrorsOK := 0
	fetch := func(urls []string) {
		for _, url := range urls {
			entries, err := downloadServerMet(ctx, url)
			if err != nil {
				lastErr = err
				continue
			}
			added, total := e.mergeServerMet(entries)
			update.Servers += len(entries)
			update.Added += added
			update.Total = total
			mirrorsOK++
		}
	}
	fetch(serverMetURLs)
	if mirrorsOK == 0 {
		fetch(serverMetFallbackURLs)
	}
	if !serverOK && mirrorsOK == 0 {
		if lastErr == nil {
			lastErr = errors.New("la red no ha devuelto servidores")
		}
		return ServerListUpdate{}, lastErr
	}
	sources := make([]string, 0, 2)
	if serverOK {
		sources = append(sources, "servidor")
	}
	if mirrorsOK > 0 {
		sources = append(sources, fmt.Sprintf("server.met (%d fuentes)", mirrorsOK))
	}
	update.Source = strings.Join(sources, " + ")
	e.mu.RLock()
	update.Total = len(e.knownServers)
	e.mu.RUnlock()
	return update, nil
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
	// server.met carries names and descriptions: enrich entries that are still
	// unidentified without touching existing pings or usage data.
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

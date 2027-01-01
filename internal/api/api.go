// Package api exposes the daemon over HTTP and serves the web UI.
package api

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"mulez/internal/auth"
	"mulez/internal/dlna"
	"mulez/internal/engine"
	"mulez/internal/fileman"
	"mulez/internal/hash"
	"mulez/internal/hostmetrics"
	"mulez/internal/player"
	"mulez/internal/safety"
	"mulez/internal/settings"
	"mulez/internal/subtitles"
	"mulez/internal/torrent"
)

//go:embed web/*
var webFS embed.FS

type API struct {
	e         *engine.Engine
	log       *slog.Logger
	auth      *auth.Store
	sessions  *auth.Manager
	limiter   *auth.Limiter
	secure    bool
	settings  *settings.Store
	torrents  *torrent.Manager
	safety    *safety.Service
	dlna      *dlna.Server
	subtitles *subtitles.Service
	player    *player.Manager
	hostStats *hostmetrics.Service

	overviewMu      sync.Mutex
	overviewSamples []OverviewSample
	overviewUpdated time.Time
}

func New(e *engine.Engine, log *slog.Logger, authStore *auth.Store, sessions *auth.Manager, secure bool, settingsStore *settings.Store, torrents *torrent.Manager, dlnaServer *dlna.Server, subtitlesService *subtitles.Service, playerManager *player.Manager, hostStats *hostmetrics.Service) http.Handler {
	if log == nil {
		log = slog.Default()
	}
	if authStore == nil || sessions == nil {
		panic("api: auth store and session manager are required")
	}
	safetySvc := safety.NewService()
	if torrents != nil {
		torrents.SetSafety(safetySvc)
	}
	a := &API{
		e:         e,
		log:       log,
		auth:      authStore,
		sessions:  sessions,
		limiter:   auth.NewLimiter(5, 10*time.Minute, 5*time.Minute),
		secure:    secure,
		settings:  settingsStore,
		torrents:  torrents,
		safety:    safetySvc,
		dlna:      dlnaServer,
		subtitles: subtitlesService,
		player:    playerManager,
		hostStats: hostStats,
	}

	public := http.NewServeMux()
	public.HandleFunc("GET /login", a.loginPage)
	public.HandleFunc("POST /api/login", a.login)
	public.HandleFunc("GET /api/health", a.health)
	public.HandleFunc("GET /login.css", a.staticFile("login.css"))
	public.HandleFunc("GET /login.js", a.staticFile("login.js"))
	public.HandleFunc("GET /style.css", a.staticFile("style.css"))
	public.HandleFunc("GET /app.js", a.staticFile("app.js"))
	public.HandleFunc("GET /i18n.js", a.staticFile("i18n.js"))
	public.HandleFunc("GET /hls.min.js", a.staticFile("hls.min.js"))
	public.HandleFunc("GET /logo.svg", a.staticFile("logo.svg"))

	protected := http.NewServeMux()
	protected.HandleFunc("GET /{$}", a.index)
	protected.HandleFunc("GET /index.html", a.index)
	protected.HandleFunc("GET /api/me", a.me)
	protected.HandleFunc("POST /api/logout", a.logout)
	protected.HandleFunc("POST /api/auth/password", a.changePassword)
	protected.HandleFunc("GET /api/status", a.status)
	protected.HandleFunc("GET /api/host-metrics", a.hostMetrics)
	protected.HandleFunc("GET /api/overview-history", a.overviewHistory)
	protected.HandleFunc("GET /api/credits", a.credits)
	protected.HandleFunc("POST /api/credits/friend", a.adminOnly(a.setCreditFriend))
	protected.HandleFunc("GET /api/servers", a.servers)
	protected.HandleFunc("POST /api/servers/update", a.adminOnly(a.updateServers))
	protected.HandleFunc("POST /api/connect", a.adminOnly(a.connect))
	protected.HandleFunc("POST /api/disconnect", a.adminOnly(a.disconnect))
	protected.HandleFunc("POST /api/search", a.search)
	protected.HandleFunc("GET /api/results", a.results)
	protected.HandleFunc("GET /api/downloads", a.downloads)
	protected.HandleFunc("GET /api/files", a.listFiles)
	protected.HandleFunc("GET /api/files/search", a.searchFiles)
	protected.HandleFunc("GET /api/files/overview", a.filesOverview)
	protected.HandleFunc("POST /api/files/mkdir", a.adminOnly(a.mkdirFile))
	protected.HandleFunc("POST /api/files/move", a.adminOnly(a.moveFile))
	protected.HandleFunc("POST /api/files/delete", a.adminOnly(a.deleteFile))
	protected.HandleFunc("GET /api/files/download", a.downloadFile)
	protected.HandleFunc("GET /api/dlna", a.dlnaStatus)
	protected.HandleFunc("POST /api/dlna/rescan", a.adminOnly(a.dlnaRescan))
	protected.HandleFunc("GET /api/torrents", a.listTorrents)
	protected.HandleFunc("GET /api/torrents/status", a.torrentStatus)
	protected.HandleFunc("GET /api/torrents/search", a.searchTorrents)
	protected.HandleFunc("POST /api/torrents", a.addTorrent)
	protected.HandleFunc("POST /api/torrents/file", a.addTorrentFile)
	protected.HandleFunc("GET /api/torrents/{id}", a.getTorrent)
	protected.HandleFunc("GET /api/torrents/{id}/files", a.torrentFiles)
	protected.HandleFunc("GET /api/torrents/{id}/peers", a.torrentPeers)
	protected.HandleFunc("GET /api/torrents/{id}/trackers", a.torrentTrackers)
	protected.HandleFunc("POST /api/torrents/{id}/trackers", a.addTorrentTrackers)
	protected.HandleFunc("POST /api/torrents/{id}/peers", a.addTorrentPeers)
	protected.HandleFunc("POST /api/torrents/{id}/sources", a.findTorrentSources)
	protected.HandleFunc("PUT /api/torrents/{id}/files", a.setTorrentFiles)
	protected.HandleFunc("POST /api/torrents/{id}/seed", a.adminOnly(a.setTorrentSeed))
	protected.HandleFunc("DELETE /api/downloads/{hash}", a.removeDownload)
	protected.HandleFunc("POST /api/downloads/{hash}/pause", a.pauseDownload)
	protected.HandleFunc("POST /api/downloads/{hash}/resume", a.resumeDownload)
	protected.HandleFunc("POST /api/downloads/{hash}/retry", a.retryDownload)
	protected.HandleFunc("POST /api/downloads/{hash}/priority", a.setDownloadPriority)
	protected.HandleFunc("POST /api/downloads/{hash}/probe", a.probePeers)
	protected.HandleFunc("POST /api/downloads/{hash}/alternatives", a.checkAlternatives)
	protected.HandleFunc("GET /api/downloads/{hash}/peers", a.peerProbes)
	protected.HandleFunc("POST /api/downloads", a.addDownload)
	protected.HandleFunc("POST /api/safety/check", a.checkSafety)
	protected.HandleFunc("GET /api/events", a.events)
	protected.HandleFunc("GET /api/events/history", a.eventHistory)
	protected.HandleFunc("GET /api/shared", a.shared)
	protected.HandleFunc("POST /api/sharing", a.adminOnly(a.setSharing))
	protected.HandleFunc("POST /api/shared/refresh", a.adminOnly(a.refreshShared))
	protected.HandleFunc("POST /api/shared/{hash}/pause", a.adminOnly(a.pauseSharedFile))
	protected.HandleFunc("POST /api/shared/{hash}/resume", a.adminOnly(a.resumeSharedFile))
	protected.HandleFunc("GET /api/users", a.adminOnly(a.users))
	protected.HandleFunc("POST /api/users", a.adminOnly(a.createUser))
	protected.HandleFunc("PUT /api/users/{username}", a.adminOnly(a.updateUser))
	protected.HandleFunc("DELETE /api/users/{username}", a.adminOnly(a.deleteUser))
	protected.HandleFunc("GET /api/kad/nodes", a.kadNodes)
	protected.HandleFunc("POST /api/kad/bootstrap", a.adminOnly(a.kadBootstrap))
	protected.HandleFunc("POST /api/kad/reload", a.adminOnly(a.kadReload))
	protected.HandleFunc("POST /api/kad/sources", a.adminOnly(a.kadSources))
	protected.HandleFunc("GET /api/subtitles/library", a.subtitlesLibrary)
	protected.HandleFunc("POST /api/subtitles/search", a.searchSubtitles)
	protected.HandleFunc("POST /api/subtitles/download", a.downloadSubtitle)
	protected.HandleFunc("GET /api/player/open", a.openPlayer)
	protected.HandleFunc("POST /api/player/subtitles/ensure", a.ensurePlayerSubtitles)
	protected.HandleFunc("GET /api/player/subtitle", a.playerSubtitle)
	protected.HandleFunc("GET /api/player/hls/{id}/{name}", a.playerHLS)
	protected.HandleFunc("GET /api/settings", a.adminOnly(a.getSettings))
	protected.HandleFunc("PUT /api/settings", a.adminOnly(a.putSettings))

	a.startOverviewHistory()
	public.Handle("/", a.requireAuth(protected))
	return a.securityHeaders(public)
}

func (a *API) getSettings(w http.ResponseWriter, r *http.Request) {
	if a.settings == nil {
		writeError(w, http.StatusServiceUnavailable, "settings are not available")
		return
	}
	writeJSON(w, http.StatusOK, a.settings.Get())
}

func (a *API) putSettings(w http.ResponseWriter, r *http.Request) {
	if a.settings == nil {
		writeError(w, http.StatusServiceUnavailable, "settings are not available")
		return
	}
	var next settings.Settings
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&next); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if next.Version == 0 {
		next.Version = settings.CurrentVersion
	}
	if err := settings.Validate(next); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	old := a.settings.Get()
	a.e.SetDebugEvents(next.DebugEvents)
	restart := a.e.ApplySettings(next)
	if next.APIAddr != old.APIAddr {
		restart = append(restart, "api_addr")
	}
	if next.TLSCert != old.TLSCert || next.TLSKey != old.TLSKey {
		restart = append(restart, "tls")
	}
	if next.TorrentEnabled != old.TorrentEnabled {
		restart = append(restart, "torrent_enabled")
	}
	if next.TorrentListenPort != old.TorrentListenPort {
		restart = append(restart, "torrent_listen_port")
	}
	if next.TorrentDownloadDir != old.TorrentDownloadDir || next.TorrentMaxPeers != old.TorrentMaxPeers ||
		next.TorrentDHT != old.TorrentDHT || next.TorrentPEX != old.TorrentPEX || next.TorrentUTP != old.TorrentUTP ||
		next.TorrentSeed != old.TorrentSeed || next.TorrentIPFilterPath != old.TorrentIPFilterPath {
		restart = append(restart, "torrent")
	}
	if a.torrents != nil {
		a.torrents.SetRateLimits(next.DownloadLimitKBps, next.UploadLimitKBps)
	}
	if next.DLNAEnabled != old.DLNAEnabled || next.DLNAPort != old.DLNAPort || next.DLNAFriendlyName != old.DLNAFriendlyName {
		restart = append(restart, "dlna")
	}
	if err := a.settings.Set(next); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": next, "restart_required": restart})
}

func (a *API) servers(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.e.Servers())
}

func (a *API) updateServers(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	update, err := a.e.UpdateServerList(ctx)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	go a.e.EnrichUnknownServers()
	update.Unknown = a.e.UnknownServerCount()
	writeJSON(w, http.StatusOK, update)
}

func (a *API) status(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.e.Status())
}

func (a *API) hostMetrics(w http.ResponseWriter, r *http.Request) {
	if a.hostStats == nil {
		writeJSON(w, http.StatusOK, hostmetrics.Snapshot{})
		return
	}
	writeJSON(w, http.StatusOK, a.hostStats.Snapshot())
}

func (a *API) credits(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.e.Credits())
}

func (a *API) setCreditFriend(w http.ResponseWriter, r *http.Request) {
	var req struct {
		User   string `json:"user"`
		Friend bool   `json:"friend"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	user, err := hash.Parse(req.User)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid user hash")
		return
	}
	if err := a.e.SetCreditFriend(user, req.Friend); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, a.e.Credits())
}

type connectRequest struct {
	Addr string `json:"addr"`
}

func (a *API) connect(w http.ResponseWriter, r *http.Request) {
	var req connectRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.Addr == "" {
		writeError(w, http.StatusBadRequest, "addr is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := a.e.Connect(ctx, req.Addr); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, a.e.Status())
}

func (a *API) disconnect(w http.ResponseWriter, r *http.Request) {
	a.e.Disconnect()
	writeJSON(w, http.StatusOK, a.e.Status())
}

type searchRequest struct {
	Query   string `json:"query"`
	Network string `json:"network"`
}

func (a *API) search(w http.ResponseWriter, r *http.Request) {
	var req searchRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.Query == "" {
		writeError(w, http.StatusBadRequest, "query is required")
		return
	}
	if req.Network == "" {
		req.Network = "all"
	}
	switch req.Network {
	case "all", "ed2k", "kad":
	default:
		writeError(w, http.StatusBadRequest, "network must be all, ed2k or kad")
		return
	}
	id, err := a.e.SearchNetworkSession(req.Query, req.Network)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "search started", "search_id": id})
}

func (a *API) downloads(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.downloadSnapshots())
}

func (a *API) downloadSnapshots() []engine.DownloadSnapshot {
	out := a.e.Downloads()
	for i := range out {
		if out[i].ID == "" {
			out[i].ID = "ed2k:" + out[i].Hash
		}
	}
	if a.torrents != nil {
		for _, t := range a.torrents.List() {
			history := make([]engine.SpeedPoint, 0, len(t.SpeedHistory))
			for _, p := range t.SpeedHistory {
				history = append(history, engine.SpeedPoint{At: p.At, Download: p.Download, Upload: p.Upload})
			}
			out = append(out, engine.DownloadSnapshot{
				ID: t.ID, Hash: t.Hash, Network: torrent.Network, Name: t.Name, Size: t.Size,
				Done: t.Done, State: t.State, Error: t.Error, Parts: t.Parts, PartsDone: t.PartsDone,
				Sources: t.Sources, Active: t.Peers, Path: t.Path, Dir: t.Dir, AddedAt: t.AddedAt,
				PartMap: t.PartsMap, Uploaded: t.Uploaded, Speed: t.Speed, UploadSpeed: t.UploadSpeed, Ratio: t.Ratio,
				Peers: t.Peers, Seeds: t.Seeds, Files: t.Files, Seeding: t.Seeding, SpeedHistory: history,
				Safety: t.Safety,
			})
		}
	}
	return out
}

func torrentID(id string) bool {
	id = strings.TrimSpace(id)
	if strings.HasPrefix(strings.ToLower(id), "torrent:") {
		return true
	}
	return len(id) == 40 && !strings.Contains(id, ":")
}

func (a *API) torrentManager(w http.ResponseWriter) *torrent.Manager {
	if a.torrents == nil || !a.torrents.Enabled() {
		writeError(w, http.StatusServiceUnavailable, "torrent está desactivado; actívalo en Ajustes y reinicia el daemon")
		return nil
	}
	return a.torrents
}

type addTorrentRequest struct {
	Magnet string `json:"magnet"`
	Dir    string `json:"dir"`
}

func (a *API) addTorrent(w http.ResponseWriter, r *http.Request) {
	tm := a.torrentManager(w)
	if tm == nil {
		return
	}
	var req addTorrentRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if strings.TrimSpace(req.Magnet) == "" {
		writeError(w, http.StatusBadRequest, "magnet is required")
		return
	}
	snap, err := tm.AddMagnet(r.Context(), req.Magnet, req.Dir)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, snap)
}

func (a *API) addTorrentFile(w http.ResponseWriter, r *http.Request) {
	tm := a.torrentManager(w)
	if tm == nil {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 12<<20)
	if err := r.ParseMultipartForm(12 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "multipart inválido")
		return
	}
	defer r.MultipartForm.RemoveAll()
	f, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "falta el archivo .torrent")
		return
	}
	defer f.Close()
	if header.Size > 10<<20 {
		writeError(w, http.StatusBadRequest, "el .torrent supera 10 MB")
		return
	}
	tmp, err := os.CreateTemp("", "mulez-*.torrent")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	name := tmp.Name()
	defer os.Remove(name)
	data, err := io.ReadAll(io.LimitReader(f, 10<<20+1))
	if err != nil {
		tmp.Close()
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(data) > 10<<20 {
		tmp.Close()
		writeError(w, http.StatusBadRequest, "el .torrent supera 10 MB")
		return
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := tmp.Close(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	snap, err := tm.AddTorrentFile(r.Context(), name, r.FormValue("dir"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, snap)
}

func (a *API) fileManager() (*fileman.Manager, error) {
	return fileman.New(a.e.Config().DownloadDir)
}

func (a *API) filesOverview(w http.ResponseWriter, r *http.Request) {
	m, err := a.fileManager()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	overview, err := m.Overview()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, overview)
}

func (a *API) listFiles(w http.ResponseWriter, r *http.Request) {
	m, err := a.fileManager()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	clean, entries, err := m.List(r.URL.Query().Get("path"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": clean, "entries": entries})
}

func (a *API) searchFiles(w http.ResponseWriter, r *http.Request) {
	m, err := a.fileManager()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	entries, truncated, err := m.Search(query, 1000)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"query": query, "entries": entries, "truncated": truncated})
}

func (a *API) mkdirFile(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	m, err := a.fileManager()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := m.Mkdir(req.Path); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) moveFile(w http.ResponseWriter, r *http.Request) {
	var req struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	m, err := a.fileManager()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	root := a.e.Config().DownloadDir
	fromAbs := filepath.Join(root, filepath.FromSlash(req.From))
	toAbs := filepath.Join(root, filepath.FromSlash(req.To))
	if info, err := os.Stat(toAbs); err == nil && info.IsDir() {
		toAbs = filepath.Join(toAbs, filepath.Base(fromAbs))
	}
	if err := m.Move(req.From, req.To); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	a.e.MoveDownloadPath(fromAbs, toAbs)
	a.afterFileChange()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) deleteFile(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	m, err := a.fileManager()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := m.Delete(req.Path); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	abs := filepath.Join(a.e.Config().DownloadDir, filepath.FromSlash(req.Path))
	a.e.ForgetPath(abs)
	a.afterFileChange()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// afterFileChange reconciles the download/share views and DLNA after the file
// manager deletes or moves something.
func (a *API) afterFileChange() {
	if a.e != nil {
		a.e.RefreshShares()
	}
	if a.dlna != nil {
		go func() { _, _ = a.dlna.Rescan() }()
	}
}

func (a *API) downloadFile(w http.ResponseWriter, r *http.Request) {
	m, err := a.fileManager()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	f, info, name, err := m.OpenFile(r.URL.Query().Get("path"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	defer f.Close()
	ct := mime.TypeByExtension(filepath.Ext(name))
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Disposition", `inline; filename="`+strings.ReplaceAll(name, `"`, `"`)+`"`)
	http.ServeContent(w, r, name, info.ModTime(), f)
}

func (a *API) dlnaStatus(w http.ResponseWriter, r *http.Request) {
	if a.dlna == nil {
		writeJSON(w, http.StatusOK, dlna.Status{Enabled: false})
		return
	}
	writeJSON(w, http.StatusOK, a.dlna.Status())
}

func (a *API) dlnaRescan(w http.ResponseWriter, r *http.Request) {
	if a.dlna == nil {
		writeError(w, http.StatusServiceUnavailable, "DLNA is not available")
		return
	}
	status, err := a.dlna.Rescan()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (a *API) torrentStatus(w http.ResponseWriter, r *http.Request) {
	if a.torrents == nil {
		writeJSON(w, http.StatusOK, torrent.NodeStatus{})
		return
	}
	writeJSON(w, http.StatusOK, a.torrents.Status())
}

func (a *API) listTorrents(w http.ResponseWriter, r *http.Request) {
	tm := a.torrentManager(w)
	if tm == nil {
		return
	}
	writeJSON(w, http.StatusOK, tm.List())
}

func (a *API) getTorrent(w http.ResponseWriter, r *http.Request) {
	tm := a.torrentManager(w)
	if tm == nil {
		return
	}
	snap, err := tm.Get(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (a *API) addTorrentTrackers(w http.ResponseWriter, r *http.Request) {
	tm := a.torrentManager(w)
	if tm == nil {
		return
	}
	var req struct {
		Trackers []string `json:"trackers"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	n, err := tm.AddTrackers(r.PathValue("id"), req.Trackers)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"added": n})
}

func (a *API) addTorrentPeers(w http.ResponseWriter, r *http.Request) {
	tm := a.torrentManager(w)
	if tm == nil {
		return
	}
	var req struct {
		Peers []string `json:"peers"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	n, err := tm.AddPeers(r.PathValue("id"), req.Peers)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"added": n})
}

func (a *API) findTorrentSources(w http.ResponseWriter, r *http.Request) {
	tm := a.torrentManager(w)
	if tm == nil {
		return
	}
	report, err := tm.FindSources(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (a *API) setTorrentFiles(w http.ResponseWriter, r *http.Request) {
	tm := a.torrentManager(w)
	if tm == nil {
		return
	}
	var req struct {
		Selected []string `json:"selected"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	snap, err := tm.SetFiles(r.PathValue("id"), req.Selected)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (a *API) setTorrentSeed(w http.ResponseWriter, r *http.Request) {
	tm := a.torrentManager(w)
	if tm == nil {
		return
	}
	var req struct {
		Seed bool `json:"seed"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	snap, err := tm.SetSeed(r.PathValue("id"), req.Seed)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (a *API) torrentFiles(w http.ResponseWriter, r *http.Request) {
	tm := a.torrentManager(w)
	if tm == nil {
		return
	}
	files, err := tm.Files(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, files)
}

func (a *API) torrentPeers(w http.ResponseWriter, r *http.Request) {
	tm := a.torrentManager(w)
	if tm == nil {
		return
	}
	peers, err := tm.Peers(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, peers)
}

func (a *API) torrentTrackers(w http.ResponseWriter, r *http.Request) {
	tm := a.torrentManager(w)
	if tm == nil {
		return
	}
	trackers, err := tm.Trackers(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, trackers)
}

type downloadRequest struct {
	Link     string `json:"link"`
	Hash     string `json:"hash"`
	Size     uint64 `json:"size"`
	Name     string `json:"name"`
	Dir      string `json:"dir"`
	ClientID uint32 `json:"client_id"`
	Port     uint16 `json:"port"`
	Network  string `json:"network"`
	Priority string `json:"priority"`
}

func (a *API) addDownload(w http.ResponseWriter, r *http.Request) {
	var req downloadRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	if req.Link != "" {
		d, err := a.e.AddLink(ctx, req.Link, req.Dir)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if req.Priority != "" {
			if h, err := hash.Parse(d.Hash); err == nil {
				if updated, err := a.e.SetDownloadPriority(h, req.Priority); err == nil {
					d = updated
				}
			}
		}
		writeJSON(w, http.StatusAccepted, d)
		return
	}
	h, err := hash.Parse(req.Hash)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid hash")
		return
	}
	d, err := a.e.AddDownloadFromPeer(ctx, h, req.Size, req.Name, req.Dir, req.ClientID, req.Port, req.Network)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Priority != "" {
		if updated, err := a.e.SetDownloadPriority(h, req.Priority); err == nil {
			d = updated
		}
	}
	writeJSON(w, http.StatusAccepted, d)
}

func (a *API) setDownloadPriority(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("hash")
	if torrentID(id) {
		writeError(w, http.StatusBadRequest, "priority is only supported for eD2k downloads")
		return
	}
	h, err := hash.Parse(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid hash")
		return
	}
	var req struct {
		Priority string `json:"priority"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	snap, err := a.e.SetDownloadPriority(h, req.Priority)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (a *API) removeDownload(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("hash")
	deleteFiles := r.URL.Query().Get("delete_files") != "0"
	if torrentID(id) {
		tm := a.torrentManager(w)
		if tm == nil {
			return
		}
		if err := tm.Remove(id, deleteFiles); err != nil {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	h, err := hash.Parse(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid hash")
		return
	}
	if err := a.e.RemoveDownload(h, deleteFiles); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) pauseDownload(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("hash")
	if torrentID(id) {
		tm := a.torrentManager(w)
		if tm == nil {
			return
		}
		if err := tm.Pause(id); err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	h, err := hash.Parse(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid hash")
		return
	}
	if err := a.e.PauseDownload(h); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) resumeDownload(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("hash")
	if torrentID(id) {
		tm := a.torrentManager(w)
		if tm == nil {
			return
		}
		if err := tm.Resume(id); err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	h, err := hash.Parse(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid hash")
		return
	}
	if err := a.e.ResumeDownload(h); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) retryDownload(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("hash")
	if torrentID(id) {
		tm := a.torrentManager(w)
		if tm == nil {
			return
		}
		if err := tm.Resume(id); err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	h, err := hash.Parse(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid hash")
		return
	}
	a.e.ResetSourceCooldowns()
	if err := a.e.RetryDownload(h); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) checkAlternatives(w http.ResponseWriter, r *http.Request) {
	h, err := hash.Parse(r.PathValue("hash"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid hash")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	report, err := a.e.CheckAlternativeSources(ctx, h)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (a *API) probePeers(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("hash")
	if torrentID(id) {
		writeJSON(w, http.StatusAccepted, engine.PeerProbeStatus{Results: []engine.PeerProbe{}})
		return
	}
	h, err := hash.Parse(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid hash")
		return
	}
	status, err := a.e.ProbePeers(h)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, status)
}

func (a *API) peerProbes(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("hash")
	if torrentID(id) {
		writeJSON(w, http.StatusOK, engine.PeerProbeStatus{Results: []engine.PeerProbe{}})
		return
	}
	h, err := hash.Parse(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid hash")
		return
	}
	status, err := a.e.PeerProbes(h)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (a *API) eventHistory(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	from := parseEventTime(q.Get("from"), false)
	to := parseEventTime(q.Get("to"), true)
	page := a.e.Events(engine.EventQuery{
		Offset: offset, Limit: limit, Text: q.Get("q"), Type: q.Get("type"), Severity: q.Get("severity"),
		From: from, To: to,
	})
	writeJSON(w, http.StatusOK, page)
}

func parseEventTime(value string, end bool) time.Time {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return t
	}
	if t, err := time.ParseInLocation("2006-01-02", value, time.Local); err == nil {
		if end {
			return t.Add(24*time.Hour - time.Nanosecond)
		}
		return t
	}
	return time.Time{}
}

func (a *API) kadNodes(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.e.KadNodes())
}

func (a *API) kadBootstrap(w http.ResponseWriter, r *http.Request) {
	a.e.BootstrapKad()
	writeJSON(w, http.StatusAccepted, a.e.KadStatus())
}

type kadSourcesRequest struct {
	Hash string `json:"hash"`
	Size uint64 `json:"size"`
}

func (a *API) kadSources(w http.ResponseWriter, r *http.Request) {
	var req kadSourcesRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	h, err := hash.Parse(req.Hash)
	if err != nil || req.Size == 0 {
		writeError(w, http.StatusBadRequest, "hash and size are required")
		return
	}
	a.e.SearchSources(h, req.Size)
	writeJSON(w, http.StatusAccepted, map[string]bool{"searching": true})
}

func (a *API) kadReload(w http.ResponseWriter, r *http.Request) {
	a.e.ReloadKadNodes()
	writeJSON(w, http.StatusAccepted, map[string]bool{"reloading": true})
}

func (a *API) sharedSnapshot() engine.SharingSnapshot {
	snap := a.e.Sharing()
	seeded := map[string]bool{}
	if a.torrents != nil {
		for _, p := range a.torrents.SeededPaths() {
			seeded[filepath.Clean(p)] = true
		}
	}
	for i := range snap.Files {
		f := &snap.Files[i]
		if !f.Paused && len(f.Networks) > 0 && seeded[filepath.Clean(f.Path)] {
			f.Networks = append(f.Networks, "Torrent")
		}
	}
	return snap
}

func (a *API) shared(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.sharedSnapshot())
}

type sharingRequest struct {
	Enabled bool `json:"enabled"`
}

func (a *API) setSharing(w http.ResponseWriter, r *http.Request) {
	var req sharingRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	a.e.SetSharing(req.Enabled)
	if a.settings != nil {
		st := a.settings.Get()
		st.ShareCompleted = req.Enabled
		if err := a.settings.Set(st); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, a.sharedSnapshot())
}

func (a *API) refreshShared(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusAccepted, a.e.RefreshShares())
}

func (a *API) pauseSharedFile(w http.ResponseWriter, r *http.Request) {
	a.setSharedFile(w, r, false)
}

func (a *API) resumeSharedFile(w http.ResponseWriter, r *http.Request) {
	a.setSharedFile(w, r, true)
}

func (a *API) setSharedFile(w http.ResponseWriter, r *http.Request, enabled bool) {
	h, err := hash.Parse(r.PathValue("hash"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid hash")
		return
	}
	if err := a.e.SetFileSharing(h, enabled); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, a.sharedSnapshot())
}

func (a *API) results(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.decorateResults(a.e.ResultsFor(r.URL.Query().Get("search_id"))))
}

func (a *API) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	ch, cancel := a.e.Subscribe()
	defer cancel()

	send := func(ev engine.Event) bool {
		data, err := json.Marshal(ev)
		if err != nil {
			return true
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	if !send(engine.Event{Type: "status", Status: ptr(a.e.Status())}) {
		return
	}
	if !send(engine.Event{Type: "results", Results: a.decorateResults(a.e.Results())}) {
		return
	}
	if !send(engine.Event{Type: "downloads", Downloads: a.downloadSnapshots()}) {
		return
	}

	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()
	downloadTicker := time.NewTicker(2 * time.Second)
	defer downloadTicker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			if ev.Type == "downloads" {
				ev.Downloads = a.downloadSnapshots()
			}
			if ev.Type == "results" {
				ev.Results = a.decorateResults(ev.Results)
			}
			if !send(ev) {
				return
			}
		case <-downloadTicker.C:
			if !send(engine.Event{Type: "downloads", Downloads: a.downloadSnapshots()}) {
				return
			}
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func ptr[T any](v T) *T { return &v }

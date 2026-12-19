// Package dlna implements a small UPnP/DLNA MediaServer for MuleZ.
package dlna

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/ipv4"

	"mulez/internal/subtitles"
)

const (
	defaultPort = 8200
	ssdpAddr    = "239.255.255.250:1900"
	maxAge      = 1800
)

// Config configures the built-in DLNA server.
type Config struct {
	Enabled         bool
	Root            string
	Port            int
	FriendlyName    string
	Logger          *slog.Logger
	DisableSSDP     bool // used by tests
	TranscodeVideos bool // serve videos as H.264/AAC MPEG-TS with burned subtitles
	FFmpeg          string
	TranscodeDir    string
	MaxTranscodes   int
	Subtitles       *subtitles.Service
}

// Status is the public state of the DLNA server.
type Status struct {
	Enabled      bool      `json:"enabled"`
	Running      bool      `json:"running"`
	URL          string    `json:"url,omitempty"`
	FriendlyName string    `json:"friendly_name"`
	Port         int       `json:"port"`
	Files        int       `json:"files"`
	Folders      int       `json:"folders"`
	LastScan     time.Time `json:"last_scan,omitempty"`
	Error        string    `json:"error,omitempty"`
}

// Server owns the HTTP MediaServer, its index and the SSDP responder.
type Server struct {
	cfg Config
	log *slog.Logger

	mu       sync.RWMutex
	index    *mediaIndex
	running  bool
	lastErr  string
	lastScan time.Time
	baseURL  string
	port     int

	ln     net.Listener
	http   *http.Server
	udp    *net.UDPConn
	packet *ipv4.PacketConn
	cancel context.CancelFunc
	wg     sync.WaitGroup

	transcodeMu       sync.Mutex
	transcodeProcs    map[*os.Process]struct{}
	transcodeSem      chan struct{}
	hasSubtitleFilter bool
}

// New creates a DLNA server. Start must be called before use.
func New(cfg Config) *Server {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Port == 0 {
		cfg.Port = defaultPort
	}
	if cfg.FriendlyName == "" {
		cfg.FriendlyName = "MuleZ"
	}
	if cfg.Root == "" {
		cfg.Root = "./downloads"
	}
	if cfg.FFmpeg == "" {
		cfg.FFmpeg = "ffmpeg"
	}
	if cfg.TranscodeDir == "" {
		cfg.TranscodeDir = filepath.Join(os.TempDir(), "mulez-dlna")
	}
	if cfg.MaxTranscodes <= 0 {
		cfg.MaxTranscodes = 2
	}
	if cfg.TranscodeVideos {
		if resolved, err := exec.LookPath(cfg.FFmpeg); err != nil {
			cfg.Logger.Warn("ffmpeg not found; DLNA transcoding disabled, serving original files", "ffmpeg", cfg.FFmpeg, "err", err)
			cfg.TranscodeVideos = false
		} else {
			cfg.FFmpeg = resolved
		}
	}
	s := &Server{
		cfg: cfg, log: cfg.Logger,
		transcodeProcs: make(map[*os.Process]struct{}),
		transcodeSem:   make(chan struct{}, cfg.MaxTranscodes),
	}
	if cfg.TranscodeVideos {
		s.hasSubtitleFilter = ffmpegSupportsSubtitles(cfg.FFmpeg)
		if !s.hasSubtitleFilter {
			cfg.Logger.Warn("ffmpeg has no subtitles filter; DLNA videos will be transcoded without burned-in subtitles", "ffmpeg", cfg.FFmpeg)
		}
	}
	return s
}

// Start binds the HTTP server and SSDP socket, performs the first scan and
// begins periodic rescans.
func (s *Server) Start(ctx context.Context) error {
	if s == nil || !s.cfg.Enabled {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()

	root, err := filepath.Abs(s.cfg.Root)
	if err != nil {
		return fmt.Errorf("dlna: root: %w", err)
	}
	if fi, err := os.Stat(root); err != nil {
		return fmt.Errorf("dlna: root %s: %w", root, err)
	} else if !fi.IsDir() {
		return fmt.Errorf("dlna: root %s is not a directory", root)
	}
	s.cfg.Root = root
	if err := s.rescan(); err != nil {
		return err
	}

	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", s.cfg.Port))
	if err != nil {
		return fmt.Errorf("dlna: listen: %w", err)
	}
	s.ln = ln
	s.port = ln.Addr().(*net.TCPAddr).Port
	host := localIPv4()
	if host == "" {
		host = "127.0.0.1"
	}
	s.baseURL = fmt.Sprintf("http://%s:%d", host, s.port)
	s.http = &http.Server{
		Handler:           s.handler(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	runCtx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		if err := s.http.Serve(ln); err != nil && err != http.ErrServerClosed {
			s.setError(err)
			s.log.Error("dlna HTTP server failed", "err", err)
		}
	}()

	if !s.cfg.DisableSSDP {
		if err := s.startSSDP(runCtx); err != nil {
			_ = s.http.Close()
			cancel()
			s.wg.Wait()
			s.mu.Lock()
			s.ln = nil
			s.http = nil
			s.cancel = nil
			s.mu.Unlock()
			return fmt.Errorf("dlna: SSDP: %w", err)
		}
	}

	s.mu.Lock()
	s.running = true
	s.lastErr = ""
	s.mu.Unlock()
	s.log.Info("DLNA server started", "url", s.baseURL+"/rootDesc.xml", "root", root, "port", s.port)

	s.wg.Add(1)
	go s.scanLoop(runCtx)
	return nil
}

// Close stops the HTTP server, SSDP responder and background scanner.
func (s *Server) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return nil
	}
	s.running = false
	cancel := s.cancel
	s.cancel = nil
	udp := s.udp
	s.udp = nil
	packet := s.packet
	s.packet = nil
	s.mu.Unlock()

	if udp != nil {
		s.sendByeBye()
	}
	if cancel != nil {
		cancel()
	}
	s.killTranscodes()
	if s.http != nil {
		ctx, cancelHTTP := context.WithTimeout(context.Background(), 3*time.Second)
		_ = s.http.Shutdown(ctx)
		cancelHTTP()
	}
	if udp != nil {
		_ = udp.Close()
	}
	if packet != nil {
		_ = packet.Close()
	}
	s.wg.Wait()
	return nil
}

// Rescan rebuilds the media index synchronously.
func (s *Server) Rescan() (Status, error) {
	if s == nil {
		return Status{Enabled: false}, nil
	}
	if !s.cfg.Enabled {
		return s.Status(), nil
	}
	err := s.rescan()
	return s.Status(), err
}

// Status returns a copy of the current server state.
func (s *Server) Status() Status {
	if s == nil {
		return Status{Enabled: false, Running: false}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	st := Status{
		Enabled: s.cfg.Enabled, Running: s.running, FriendlyName: s.cfg.FriendlyName,
		Port: s.port, LastScan: s.lastScan, Error: s.lastErr,
	}
	if s.baseURL != "" {
		st.URL = s.baseURL + "/rootDesc.xml"
	}
	if s.index != nil {
		st.Files = s.index.files
		st.Folders = s.index.folders
	}
	return st
}

func (s *Server) rescan() error {
	idx, err := scanMedia(s.cfg.Root)
	if err != nil {
		s.setError(err)
		return err
	}
	s.mu.Lock()
	s.index = idx
	s.lastScan = time.Now()
	s.lastErr = ""
	s.mu.Unlock()
	return nil
}

func (s *Server) setError(err error) {
	if err == nil {
		return
	}
	s.mu.Lock()
	s.lastErr = err.Error()
	s.mu.Unlock()
}

func (s *Server) scanLoop(ctx context.Context) {
	defer s.wg.Done()
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.rescan(); err != nil {
				s.log.Warn("DLNA rescan failed", "err", err)
			}
		}
	}
}

func (s *Server) node(id string) *mediaNode {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.index == nil {
		return nil
	}
	return s.index.nodes[id]
}

func (s *Server) base() (string, int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.baseURL, s.port
}

func (s *Server) mediaURL(n *mediaNode) string {
	base, _ := s.base()
	return base + "/MediaItems/" + n.id + "/" + urlPathEscape(n.name)
}

func (s *Server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/rootDesc.xml", s.handleDescription)
	mux.HandleFunc("/ContentDir.xml", s.handleContentDirSCPD)
	mux.HandleFunc("/ConnectionMgr.xml", s.handleConnectionMgrSCPD)
	mux.HandleFunc("/ctl/ContentDir", s.handleContentDir)
	mux.HandleFunc("/ctl/ConnectionMgr", s.handleConnectionMgr)
	mux.HandleFunc("/MediaItems/", s.handleMedia)
	mux.HandleFunc("/Transcode/", s.handleTranscode)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	return mux
}

func (s *Server) handleMedia(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	raw := strings.TrimPrefix(r.URL.Path, "/MediaItems/")
	id := strings.SplitN(raw, "/", 2)[0]
	n := s.node(id)
	if n == nil || n.isDir {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(n.path)
	if err != nil {
		s.log.Warn("DLNA media open failed", "path", n.path, "err", err)
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", n.mime)
	w.Header().Set("Content-Disposition", "inline; filename="+quoteHeader(n.name))
	http.ServeContent(w, r, n.name, n.modTime, f)
}

func quoteHeader(s string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`) + `"`
}

func localIPv4() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, ifi := range ifaces {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifi.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipnet, ok := addr.(*net.IPNet)
			if !ok || ipnet.IP.IsLoopback() || ipnet.IP.To4() == nil {
				continue
			}
			return ipnet.IP.String()
		}
	}
	return ""
}

func urlPathEscape(s string) string {
	return url.PathEscape(s)
}

func idFor(rel string, dir bool) string {
	sum := sha1.Sum([]byte(filepath.ToSlash(rel)))
	prefix := "f:"
	if dir {
		prefix = "d:"
	}
	return prefix + hex.EncodeToString(sum[:])
}

func sortNodes(nodes []*mediaNode) {
	sort.Slice(nodes, func(i, j int) bool {
		if nodes[i].isDir != nodes[j].isDir {
			return nodes[i].isDir
		}
		return strings.ToLower(nodes[i].name) < strings.ToLower(nodes[j].name)
	})
}

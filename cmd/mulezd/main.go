// Command mulezd runs the MuleZ eD2k daemon and its HTTP API/web UI.
package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	stdlog "log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"mulez/internal/api"
	"mulez/internal/auth"
	"mulez/internal/dlna"
	"mulez/internal/ed2k"
	"mulez/internal/engine"
	"mulez/internal/hostmetrics"
	"mulez/internal/player"
	"mulez/internal/settings"
	"mulez/internal/subtitles"
	"mulez/internal/tlsutil"
	"mulez/internal/torrent"
	"mulez/internal/version"
)

type eventLogWriter struct{ e *engine.Engine }

func (w eventLogWriter) Write(p []byte) (int, error) {
	msg := strings.TrimSpace(string(p))
	// Self-signed certificate warnings from browsers are not server faults.
	if strings.Contains(msg, "TLS handshake error") {
		return len(p), nil
	}
	w.e.RecordEvent("security", "warn", "Error TLS/HTTP del servidor web", msg)
	return len(p), nil
}

func main() {
	var (
		listenAddr  = flag.String("listen", "0.0.0.0:12000", "eD2k TCP listen address (advertised to peers)")
		apiAddr     = flag.String("api", "0.0.0.0:8080", "initial web UI listen address (only seeds a new settings.json)")
		server      = flag.String("server", "", "initial eD2k server (only seeds a new settings.json)")
		serverMet   = flag.String("server-met", "", "initial server.met (only seeds a new settings.json)")
		udpPort     = flag.Uint("udp", 0, "initial UDP port (only seeds a new settings.json)")
		name        = flag.String("name", "MuleZ", "initial client name (only seeds a new settings.json)")
		dataDir     = flag.String("data", "./data", "data directory")
		logLevel    = flag.String("log-level", "info", "log level: debug, info, warn, error")
		forceID     = flag.Uint("force-client-id", 0, "override the client ID sent in peer hellos (debug)")
		showVersion = flag.Bool("version", false, "print build version and exit")
		setPass     = flag.Bool("set-password", false, "set web credentials and exit")
		passStdin   = flag.Bool("password-stdin", false, "read the new password from stdin (with -set-password)")
		authUser    = flag.String("user", "", "username for -set-password (default: current/admin)")
		tlsCert     = flag.String("tls-cert", "", "initial TLS certificate (only seeds a new settings.json)")
		tlsKey      = flag.String("tls-key", "", "initial TLS private key (only seeds a new settings.json)")
	)
	flag.Parse()
	if *showVersion {
		fmt.Println(version.Version)
		return
	}

	log := newLogger(*logLevel)
	if err := os.MkdirAll(*dataDir, 0o755); err != nil {
		log.Error("cannot create data directory", "dir", *dataDir, "err", err)
		os.Exit(1)
	}
	authPath := filepath.Join(*dataDir, "auth.json")
	if *setPass {
		if err := setPasswordCLI(authPath, *authUser, *passStdin); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		fmt.Println("Credenciales actualizadas. El daemon las aplicará en el siguiente login.")
		return
	}
	authStore, generated, created, err := auth.Ensure(authPath)
	if err != nil {
		log.Error("cannot load web credentials", "path", authPath, "err", err)
		os.Exit(1)
	}
	if created {
		fmt.Fprintf(os.Stderr, "\n============================================================\n")
		fmt.Fprintf(os.Stderr, " MuleZ: credenciales web generadas\n")
		fmt.Fprintf(os.Stderr, "   usuario:  %s\n", authStore.Username())
		fmt.Fprintf(os.Stderr, "   password: %s\n", generated)
		fmt.Fprintf(os.Stderr, "   cambia:   mulezd -set-password -data %s\n", *dataDir)
		fmt.Fprintf(os.Stderr, "============================================================\n\n")
	}

	defaults := settings.Defaults()
	defaults.ClientName = *name
	defaults.ListenAddr = *listenAddr
	defaults.APIAddr = *apiAddr
	defaults.DownloadDir = filepath.Join(*dataDir, "downloads")
	defaults.TempDir = filepath.Join(*dataDir, "temporal")
	defaults.TorrentDownloadDir = filepath.Join(*dataDir, "downloads", "torrents")

	defaults.Server = *server
	defaults.ServerMet = *serverMet
	defaults.TLSCert = *tlsCert
	defaults.TLSKey = *tlsKey
	if *udpPort != 0 {
		defaults.UDPPort = uint16(*udpPort)
	}
	settingsPath := filepath.Join(*dataDir, "settings.json")
	st, err := settings.Open(settingsPath, defaults)
	if err != nil {
		log.Error("cannot load settings", "path", settingsPath, "err", err)
		os.Exit(1)
	}
	cfg := st.Get()
	apiListen := cfg.APIAddr

	host, portStr, err := net.SplitHostPort(cfg.ListenAddr)
	if err != nil {
		log.Error("invalid listen address in settings", "addr", cfg.ListenAddr, "err", err)
		os.Exit(2)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 {
		log.Error("invalid port in settings", "port", portStr)
		os.Exit(2)
	}
	_ = host
	if cfg.UDPPort == 0 {
		cfg.UDPPort = uint16(port + 3)
	}

	serverAddr := cfg.Server
	serverMetPath := cfg.ServerMet

	e := engine.New(engine.Config{
		ClientName:        cfg.ClientName,
		ListenAddr:        cfg.ListenAddr,
		ListenPort:        uint16(port),
		UDPPort:           cfg.UDPPort,
		ReaskInterval:     time.Duration(cfg.ReaskIntervalSeconds) * time.Second,
		MaxPeersPerFile:   cfg.MaxPeersPerFile,
		MaxIncomingConns:  cfg.MaxIncomingConns,
		MaxIncomingPerIP:  cfg.MaxIncomingPerIP,
		MaxUploadSlots:    cfg.MaxUploadSlots,
		MaxUploadsPerIP:   cfg.MaxUploadsPerIP,
		DownloadLimitKBps: cfg.DownloadLimitKBps,
		UploadLimitKBps:   cfg.UploadLimitKBps,
		DisableSharing:    !cfg.ShareCompleted,
		PowerShare:        cfg.PowerShare,
		CreditsRequireSUI: cfg.CreditsRequireSUI,
		DownloadDir:       cfg.DownloadDir,
		TempDir:           cfg.TempDir,
		ShareDirs:         []string{cfg.TorrentDownloadDir},
		ShareCachePath:    filepath.Join(*dataDir, "shares.json"),
		StatePath:         filepath.Join(*dataDir, "state.json"),
		KadNodesPath:      filepath.Join(*dataDir, "nodes.dat"),
		ForceClientID:     uint32(*forceID),
		Logger:            log,
	})
	e.SetDebugEvents(cfg.DebugEvents)
	e.StartPersistence()
	if _, err := e.Start(); err != nil {
		log.Error("cannot start peer listener", "addr", cfg.ListenAddr, "err", err)
		os.Exit(1)
	}
	defer e.Close()

	tm := torrent.New(torrent.Config{
		Enabled:       cfg.TorrentEnabled,
		DataDir:       *dataDir,
		DownloadDir:   cfg.TorrentDownloadDir,
		StatePath:     filepath.Join(*dataDir, "torrents.json"),
		ListenPort:    cfg.TorrentListenPort,
		DHT:           cfg.TorrentDHT,
		PEX:           cfg.TorrentPEX,
		UTP:           cfg.TorrentUTP,
		Seed:          cfg.TorrentSeed,
		MaxPeers:      cfg.TorrentMaxPeers,
		DownloadKBps:  cfg.DownloadLimitKBps,
		UploadKBps:    cfg.UploadLimitKBps,
		IPFilterPath:  cfg.TorrentIPFilterPath,
		ClientVersion: "MuleZ/" + version.Version,
		Logger:        log,
	})
	if err := tm.Start(context.Background()); err != nil {
		log.Error("cannot start torrent client", "err", err)
		tm = nil
	} else if tm.Enabled() {
		defer tm.Close()
	}
	// Share completed files found anywhere under the download folders, but
	// never the ones a torrent is still writing.
	if tm != nil {
		e.SetShareExcluder(tm.IncompletePaths)
	}
	e.StartShares()
	e.StartServerListRefresh()

	hostStats := hostmetrics.New(cfg.DownloadDir, 5*time.Second, time.Hour, log)
	hostStats.Start(context.Background())
	defer hostStats.Close()

	subsService := subtitles.New(cfg.DownloadDir, st, log)
	subsService.StartAuto(context.Background())
	defer subsService.Close()

	playerManager := player.New(player.Config{
		Root:     cfg.DownloadDir,
		CacheDir: filepath.Join(*dataDir, "player-cache"),
		Logger:   log,
	})
	defer playerManager.Close()

	dlnaServer := dlna.New(dlna.Config{
		Enabled:         cfg.DLNAEnabled,
		Root:            cfg.DownloadDir,
		Port:            cfg.DLNAPort,
		FriendlyName:    cfg.DLNAFriendlyName,
		Logger:          log,
		TranscodeVideos: true,
		FFmpeg:          "ffmpeg",
		TranscodeDir:    filepath.Join(*dataDir, "dlna-transcode"),
		MaxTranscodes:   2,
		Subtitles:       subsService,
	})
	if err := dlnaServer.Start(context.Background()); err != nil {
		log.Error("cannot start DLNA server", "err", err)
		dlnaServer = nil
	} else if cfg.DLNAEnabled {
		defer dlnaServer.Close()
	}

	if serverMetPath != "" {
		entries, err := loadServerMet(serverMetPath)
		if err != nil {
			log.Warn("cannot load server.met", "path", serverMetPath, "err", err)
		} else if len(entries) == 0 {
			log.Warn("server.met is empty", "path", serverMetPath)
		} else {
			e.RememberServers(entries)
			if serverAddr == "" {
				serverAddr = net.JoinHostPort(entries[0].IP.String(), strconv.Itoa(int(entries[0].Port)))
				log.Info("using server from server.met", "name", entries[0].Name, "addr", serverAddr)
			}
		}
	}

	if serverAddr != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		if err := e.Connect(ctx, serverAddr); err != nil {
			log.Warn("startup connection failed", "server", serverAddr, "err", err)
		}
		cancel()
	}

	tlsCertPath := cfg.TLSCert
	tlsKeyPath := cfg.TLSKey
	if tlsCertPath == "" && tlsKeyPath == "" {
		certPath, keyPath, err := tlsutil.Ensure(filepath.Join(*dataDir, "tls"), tlsutil.HostsForListen(apiListen))
		if err != nil {
			log.Error("cannot create self-signed TLS certificate", "err", err)
			os.Exit(1)
		}
		tlsCertPath, tlsKeyPath = certPath, keyPath
		cfg.TLSCert, cfg.TLSKey = certPath, keyPath
		if err := st.Set(cfg); err != nil {
			log.Error("cannot persist generated TLS certificate paths", "err", err)
			os.Exit(1)
		}
		log.Info("using self-signed TLS certificate", "cert", certPath, "key", keyPath)
	}
	if tlsCertPath == "" || tlsKeyPath == "" {
		log.Error("both TLS certificate and key are required")
		os.Exit(2)
	}
	sessions := auth.NewManager(12 * time.Hour)
	if persisted, err := auth.NewManagerWithStore(12*time.Hour, filepath.Join(*dataDir, "sessions.json")); err != nil {
		log.Warn("cannot load saved web sessions; starting with an empty session store", "err", err)
	} else {
		sessions = persisted
	}
	srv := &http.Server{
		Addr:              apiListen,
		ErrorLog:          stdlog.New(eventLogWriter{e: e}, "", 0),
		Handler:           api.New(e, log, authStore, sessions, true, st, tm, dlnaServer, subsService, playerManager, hostStats),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    1 << 20,
		TLSConfig:         &tls.Config{MinVersion: tls.VersionTLS12},
	}
	go func() {
		log.Info("web UI listening", "addr", apiListen, "url", "https://"+apiListen+"/")
		if err := srv.ListenAndServeTLS(tlsCertPath, tlsKeyPath); err != nil && err != http.ErrServerClosed {
			log.Error("HTTPS server failed", "err", err)
			os.Exit(1)
		}
	}()

	log.Info("MuleZ daemon started",
		"name", cfg.ClientName,
		"ed2k_port", port,
		"data", filepath.Clean(*dataDir),
		"server", serverAddr,
	)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig

	log.Info("shutting down")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
	fmt.Println("bye")
}

func setPasswordCLI(path, user string, stdinFlag bool) error {
	if user == "" {
		if s, err := auth.Open(path); err == nil {
			user = s.Username()
		} else {
			user = auth.DefaultUser
		}
	}
	var password string
	if stdinFlag {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && len(line) == 0 {
			return fmt.Errorf("read password from stdin: %w", err)
		}
		password = strings.TrimRight(line, "\r\n")
	} else {
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			return errors.New("stdin is not a terminal; use -password-stdin for scripts")
		}
		fmt.Printf("Usuario [%s]: ", user)
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if v := strings.TrimSpace(line); v != "" {
			user = v
		}
		fmt.Print("Nueva contraseña: ")
		p1, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		if err != nil {
			return err
		}
		fmt.Print("Repite la contraseña: ")
		p2, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		if err != nil {
			return err
		}
		if string(p1) != string(p2) {
			return errors.New("las contraseñas no coinciden")
		}
		password = string(p1)
	}
	if err := auth.ValidateUsername(user); err != nil {
		return err
	}
	if err := auth.ValidatePassword(password); err != nil {
		return err
	}
	return auth.Set(path, user, password)
}

func loadServerMet(path string) ([]ed2k.ServerMetEntry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ed2k.ParseServerMet(f)
}

func newLogger(level string) *slog.Logger {
	var lvl slog.Level
	switch level {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lvl}))
}

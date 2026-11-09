// Command mulezd runs the MuleZ eD2k daemon and its HTTP API/web UI.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"mulez/internal/api"
	"mulez/internal/ed2k"
	"mulez/internal/engine"
)

func main() {
	var (
		listenAddr = flag.String("listen", "0.0.0.0:12000", "eD2k TCP listen address (advertised to peers)")
		apiAddr    = flag.String("api", "127.0.0.1:8080", "HTTP API and web UI listen address")
		server     = flag.String("server", "", "eD2k server address to connect to at startup")
		serverMet  = flag.String("server-met", "", "server.met file used when -server is empty")
		name       = flag.String("name", "MuleZ", "client name shown to other peers")
		dataDir    = flag.String("data", "./data", "data directory")
		logLevel   = flag.String("log-level", "info", "log level: debug, info, warn, error")
		forceID    = flag.Uint("force-client-id", 0, "override the client ID sent in peer hellos (debug)")
	)
	flag.Parse()

	log := newLogger(*logLevel)
	if err := os.MkdirAll(*dataDir, 0o755); err != nil {
		log.Error("cannot create data directory", "dir", *dataDir, "err", err)
		os.Exit(1)
	}

	host, portStr, err := net.SplitHostPort(*listenAddr)
	if err != nil {
		log.Error("invalid -listen address", "addr", *listenAddr, "err", err)
		os.Exit(2)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 {
		log.Error("invalid port in -listen", "port", portStr)
		os.Exit(2)
	}
	_ = host

	e := engine.New(engine.Config{
		ClientName:    *name,
		ListenAddr:    *listenAddr,
		ListenPort:    uint16(port),
		DownloadDir:   filepath.Join(*dataDir, "downloads"),
		StatePath:     filepath.Join(*dataDir, "state.json"),
		ForceClientID: uint32(*forceID),
		Logger:        log,
	})
	e.StartPersistence()
	if _, err := e.Start(); err != nil {
		log.Error("cannot start peer listener", "addr", *listenAddr, "err", err)
		os.Exit(1)
	}
	defer e.Close()

	if *serverMet != "" {
		entries, err := loadServerMet(*serverMet)
		if err != nil {
			log.Warn("cannot load server.met", "path", *serverMet, "err", err)
		} else if len(entries) == 0 {
			log.Warn("server.met is empty", "path", *serverMet)
		} else {
			e.RememberServers(entries)
			if *server == "" {
				*server = net.JoinHostPort(entries[0].IP.String(), strconv.Itoa(int(entries[0].Port)))
				log.Info("using server from server.met", "name", entries[0].Name, "addr", *server)
			}
		}
	}

	if *server != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		if err := e.Connect(ctx, *server); err != nil {
			log.Warn("startup connection failed", "server", *server, "err", err)
		}
		cancel()
	}

	srv := &http.Server{
		Addr:              *apiAddr,
		Handler:           api.New(e, log),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		log.Info("HTTP API listening", "addr", *apiAddr, "web", "http://"+*apiAddr+"/")
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("HTTP server failed", "err", err)
			os.Exit(1)
		}
	}()

	log.Info("MuleZ daemon started",
		"name", *name,
		"ed2k_port", port,
		"data", filepath.Clean(*dataDir),
		"server", *server,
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

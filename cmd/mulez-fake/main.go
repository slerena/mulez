// Command mulez-fake starts a local eD2k server and peer for development.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"log/slog"
	"math/rand"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"mulez/internal/ed2k"
	"mulez/internal/fakeserver"
	"mulez/internal/hash"
	"mulez/internal/link"
)

func main() {
	var (
		serverAddr = flag.String("server", "127.0.0.1:4661", "fake eD2k server listen address")
		peerAddr   = flag.String("peer", "127.0.0.1:4662", "fake peer listen address")
		fileName   = flag.String("name", "mulez-fake.bin", "advertised file name")
		size       = flag.Int("size", 10<<20, "generated file size in bytes")
		filePath   = flag.String("file", "", "serve this file instead of generating one")
		lowID      = flag.Bool("lowid", false, "assign a LowID at login")
		logLevel   = flag.String("log-level", "info", "log level: debug, info, warn, error")
	)
	flag.Parse()

	log := newLogger(*logLevel)
	data, name, err := loadData(*filePath, *fileName, *size)
	if err != nil {
		log.Error("cannot prepare file", "err", err)
		os.Exit(1)
	}
	fileHash, parts, err := hash.File(bytes.NewReader(data), uint64(len(data)))
	if err != nil {
		log.Error("cannot hash file", "err", err)
		os.Exit(1)
	}

	clientID := ed2k.HighIDFromIP(net.ParseIP("127.0.0.1"))
	if *lowID {
		clientID = 0x00001234
	}

	peer, err := fakeserver.NewPeer(fakeserver.PeerConfig{
		Addr:       *peerAddr,
		ServerAddr: *serverAddr,
		FileName:   name,
		FileHash:   fileHash,
		PartHashes: parts,
		Data:       data,
		Logger:     log,
	})
	if err != nil {
		log.Error("cannot create fake peer", "err", err)
		os.Exit(1)
	}
	if _, err := peer.Start(); err != nil {
		log.Error("cannot start fake peer", "err", err)
		os.Exit(1)
	}
	defer peer.Close()

	peerHost, _, err := net.SplitHostPort(peer.Addr().String())
	if err != nil {
		log.Error("bad peer address", "err", err)
		os.Exit(1)
	}
	peerClientID := ed2k.HighIDFromIP(net.ParseIP(peerHost))
	if peerClientID == 0 {
		peerClientID = ed2k.HighIDFromIP(net.ParseIP("127.0.0.1"))
	}

	srv, err := fakeserver.New(fakeserver.Config{
		Addr:         *serverAddr,
		ServerName:   "MuleZ fake server",
		ClientID:     clientID,
		PeerAddr:     peer.Addr().String(),
		PeerClientID: peerClientID,
		FileName:     name,
		FileSize:     uint64(len(data)),
		FileHash:     fileHash,
		PartHashes:   parts,
		Logger:       log,
	})
	if err != nil {
		log.Error("cannot create fake server", "err", err)
		os.Exit(1)
	}
	if _, err := srv.Start(); err != nil {
		log.Error("cannot start fake server", "err", err)
		os.Exit(1)
	}
	defer srv.Close()

	l := link.FileLink{
		Name:       link.SanitizeName(name),
		Size:       uint64(len(data)),
		Hash:       fileHash,
		PartHashes: hash.Set(parts),
	}
	fmt.Println()
	fmt.Println("Fake eD2k network ready")
	fmt.Printf("  server: %s\n", srv.Addr())
	fmt.Printf("  peer:   %s\n", peer.Addr())
	fmt.Printf("  file:   %s (%d bytes)\n", name, len(data))
	fmt.Printf("  hash:   %s\n", fileHash)
	fmt.Printf("  link:   %s\n", l.String())
	if *lowID {
		fmt.Printf("  login:  LowID (0x%08X)\n", clientID)
	} else {
		fmt.Printf("  login:  HighID (0x%08X)\n", clientID)
	}
	fmt.Println()
	fmt.Println("Run the daemon against it:")
	fmt.Printf("  go run ./cmd/mulezd -server %s -listen 0.0.0.0:12000 -api 127.0.0.1:8080\n", srv.Addr())
	fmt.Println()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
}

func loadData(path, name string, size int) ([]byte, string, error) {
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, "", err
		}
		if name == "" {
			name = filepath.Base(path)
		}
		return data, name, nil
	}
	if size <= 0 {
		size = 10 << 20
	}
	data := make([]byte, size)
	r := rand.New(rand.NewSource(42))
	_, _ = r.Read(data)
	return data, name, nil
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

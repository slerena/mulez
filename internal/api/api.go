// Package api exposes the daemon over HTTP and serves the web UI.
package api

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"mulez/internal/engine"
	"mulez/internal/hash"
)

//go:embed web/*
var webFS embed.FS

type API struct {
	e   *engine.Engine
	log *slog.Logger
}

func New(e *engine.Engine, log *slog.Logger) http.Handler {
	if log == nil {
		log = slog.Default()
	}
	a := &API{e: e, log: log}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/status", a.status)
	mux.HandleFunc("GET /api/servers", a.servers)
	mux.HandleFunc("POST /api/connect", a.connect)
	mux.HandleFunc("POST /api/disconnect", a.disconnect)
	mux.HandleFunc("POST /api/search", a.search)
	mux.HandleFunc("GET /api/results", a.results)
	mux.HandleFunc("GET /api/downloads", a.downloads)
	mux.HandleFunc("DELETE /api/downloads/{hash}", a.removeDownload)
	mux.HandleFunc("POST /api/downloads", a.addDownload)
	mux.HandleFunc("GET /api/events", a.events)

	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		panic(err)
	}
	mux.Handle("GET /", http.FileServer(http.FS(sub)))
	return mux
}

func (a *API) servers(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.e.Servers())
}

func (a *API) status(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.e.Status())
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
	Query string `json:"query"`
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
	if err := a.e.Search(req.Query); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "search started"})
}

func (a *API) downloads(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.e.Downloads())
}

type downloadRequest struct {
	Link     string `json:"link"`
	Hash     string `json:"hash"`
	Size     uint64 `json:"size"`
	Name     string `json:"name"`
	Dir      string `json:"dir"`
	ClientID uint32 `json:"client_id"`
	Port     uint16 `json:"port"`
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
		writeJSON(w, http.StatusAccepted, d)
		return
	}
	h, err := hash.Parse(req.Hash)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid hash")
		return
	}
	d, err := a.e.AddDownloadFromPeer(ctx, h, req.Size, req.Name, req.Dir, req.ClientID, req.Port)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, d)
}

func (a *API) removeDownload(w http.ResponseWriter, r *http.Request) {
	h, err := hash.Parse(r.PathValue("hash"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid hash")
		return
	}
	if err := a.e.RemoveDownload(h, true); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) results(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.e.Results())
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
	if !send(engine.Event{Type: "results", Results: a.e.Results()}) {
		return
	}

	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			if !send(ev) {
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

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"mulez/internal/engine"
	"mulez/internal/safety"
)

// decorateResults attaches local name/size heuristics to eD2k/Kad results so
// the search table can flag suspicious entries without extra round trips.
func (a *API) decorateResults(results []engine.SearchResult) []engine.SearchResult {
	if len(results) == 0 {
		return results
	}
	out := make([]engine.SearchResult, len(results))
	copy(out, results)
	for i := range out {
		out[i].Safety = safety.AnalyzeName(out[i].Name, int64(out[i].Size))
	}
	return out
}

type safetyCheckRequest struct {
	Hash    string `json:"hash"`
	Network string `json:"network"`
	Name    string `json:"name"`
	Size    int64  `json:"size"`
}

func (a *API) checkSafety(w http.ResponseWriter, r *http.Request) {
	var req safetyCheckRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	hash := strings.ToLower(strings.TrimSpace(req.Hash))
	if hash == "" {
		writeError(w, http.StatusBadRequest, "hash is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 9*time.Second)
	defer cancel()

	local := safety.AnalyzeName(req.Name, req.Size)
	var remote *safety.Report
	switch {
	case strings.EqualFold(req.Network, "Torrent") || len(hash) == 40:
		if a.safety != nil {
			remote = a.safety.LookupTorrent(ctx, hash)
		}
	case len(hash) == 32:
		if a.safety != nil {
			remote = a.safety.LookupED2K(ctx, hash)
		}
	}
	report := safety.Merge(local, remote)
	if report == nil {
		report = safety.AnalyzeName(req.Name, req.Size)
	}
	writeJSON(w, http.StatusOK, report)
}

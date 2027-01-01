package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"mulez/internal/safety"
	"mulez/internal/torrent"
)

func (a *API) searchTorrents(w http.ResponseWriter, r *http.Request) {
	tm := a.torrentManager(w)
	if tm == nil {
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if query == "" {
		writeError(w, http.StatusBadRequest, "query is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 16*time.Second)
	defer cancel()
	resp, err := torrent.NewSearcher().Search(ctx, query)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	for i := range resp.Results {
		resp.Results[i].Safety = safety.AnalyzeName(resp.Results[i].Name, resp.Results[i].Size)
	}
	writeJSON(w, http.StatusOK, resp)
}

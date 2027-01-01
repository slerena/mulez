package torrent

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mulez/internal/safety"
)

const (
	torrentSearchTimeout = 14 * time.Second
	torrentSearchMaxBody = 8 << 20
	torrentSearchMaxOut  = 200
)

var defaultMagnetTrackers = []string{
	"udp://tracker.opentrackr.org:1337/announce",
	"udp://open.stealth.si:80/announce",
	"udp://tracker.torrent.eu.org:451/announce",
	"udp://exodus.desync.com:6969/announce",
	"udp://tracker.openbittorrent.com:6969/announce",
	"udp://explodie.org:6969/announce",
}

// SearchResult is one torrent found in a public index. It uses the same
// fields as eD2k/Kad results so the web search table can display both.
type SearchResult struct {
	Name     string         `json:"name"`
	Hash     string         `json:"hash"`
	Size     int64          `json:"size"`
	Type     string         `json:"type"`
	Network  string         `json:"network"`
	Sources  int            `json:"sources"`
	Seeders  int            `json:"seeders"`
	Leechers int            `json:"leechers"`
	Provider string         `json:"provider"`
	Magnet   string         `json:"magnet"`
	Safety   *safety.Report `json:"safety,omitempty"`
}

// SearchProviderStatus reports what each index returned for a query.
type SearchProviderStatus struct {
	Name       string `json:"name"`
	Count      int    `json:"count"`
	Error      string `json:"error,omitempty"`
	DurationMS int64  `json:"duration_ms"`
}

// SearchResponse is the aggregate result of a torrent index search.
type SearchResponse struct {
	Query     string                 `json:"query"`
	Results   []SearchResult         `json:"results"`
	Providers []SearchProviderStatus `json:"providers"`
	TookMS    int64                  `json:"took_ms"`
}

// SearchProvider is one public torrent index.
type SearchProvider interface {
	Name() string
	Search(ctx context.Context, query string) ([]SearchResult, error)
}

// Searcher queries several public indexes in parallel and merges the results.
type Searcher struct {
	Providers []SearchProvider
}

// NewSearcher returns a searcher backed by the public indexes MuleZ supports.
func NewSearcher() *Searcher {
	return &Searcher{Providers: []SearchProvider{
		NewTPBProvider(),
		NewYTSProvider(),
		NewNyaaProvider(),
		NewEZTVProvider(),
	}}
}

// Search runs every configured provider concurrently and de-duplicates results
// by infohash. A failing provider does not prevent the others from answering.
func (s *Searcher) Search(ctx context.Context, query string) (SearchResponse, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return SearchResponse{}, errors.New("query is required")
	}
	if len([]rune(query)) > 200 {
		return SearchResponse{}, errors.New("query is too long")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, torrentSearchTimeout)
	defer cancel()

	started := time.Now()
	type outcome struct {
		status SearchProviderStatus
		items  []SearchResult
	}
	providers := s.Providers
	if len(providers) == 0 {
		providers = NewSearcher().Providers
	}
	outcomes := make(chan outcome, len(providers))
	var wg sync.WaitGroup
	for _, p := range providers {
		p := p
		wg.Add(1)
		go func() {
			defer wg.Done()
			pStart := time.Now()
			items, err := p.Search(ctx, query)
			st := SearchProviderStatus{Name: p.Name(), Count: len(items), DurationMS: time.Since(pStart).Milliseconds()}
			if err != nil {
				st.Error = err.Error()
			}
			outcomes <- outcome{status: st, items: items}
		}()
	}
	wg.Wait()
	close(outcomes)

	resp := SearchResponse{Query: query, Results: []SearchResult{}}
	okProviders := 0
	var firstErr string
	for out := range outcomes {
		resp.Providers = append(resp.Providers, out.status)
		if out.status.Error == "" {
			okProviders++
		} else if firstErr == "" {
			firstErr = out.status.Name + ": " + out.status.Error
		}
		resp.Results = append(resp.Results, out.items...)
	}
	sort.Slice(resp.Providers, func(i, j int) bool { return resp.Providers[i].Name < resp.Providers[j].Name })
	if okProviders == 0 {
		if firstErr == "" {
			firstErr = "no torrent index answered"
		}
		return resp, errors.New("torrent search failed: " + firstErr)
	}

	// Keep the healthiest copy of every infohash and order by seeders.
	byHash := make(map[string]SearchResult, len(resp.Results))
	for _, r := range resp.Results {
		hash, ok := normalizeInfoHash(r.Hash)
		if !ok || strings.TrimSpace(r.Name) == "" {
			continue
		}
		r.Hash = hash
		if !strings.HasPrefix(r.Magnet, "magnet:?") {
			r.Magnet = buildMagnet(hash, r.Name, nil)
		}
		if r.Network == "" {
			r.Network = Network
		}
		if r.Sources == 0 {
			r.Sources = r.Seeders
		}
		if r.Seeders == 0 {
			r.Seeders = r.Sources
		}
		if prev, exists := byHash[hash]; !exists || betterTorrentResult(r, prev) {
			byHash[hash] = r
		}
	}
	merged := make([]SearchResult, 0, len(byHash))
	for _, r := range byHash {
		merged = append(merged, r)
	}
	sort.Slice(merged, func(i, j int) bool {
		if merged[i].Seeders != merged[j].Seeders {
			return merged[i].Seeders > merged[j].Seeders
		}
		if merged[i].Leechers != merged[j].Leechers {
			return merged[i].Leechers > merged[j].Leechers
		}
		return strings.ToLower(merged[i].Name) < strings.ToLower(merged[j].Name)
	})
	if len(merged) > torrentSearchMaxOut {
		merged = merged[:torrentSearchMaxOut]
	}
	resp.Results = merged
	resp.TookMS = time.Since(started).Milliseconds()
	return resp, nil
}

func betterTorrentResult(a, b SearchResult) bool {
	if a.Seeders != b.Seeders {
		return a.Seeders > b.Seeders
	}
	if a.Leechers != b.Leechers {
		return a.Leechers > b.Leechers
	}
	return a.Provider < b.Provider
}

func normalizeInfoHash(value string) (string, bool) {
	h := strings.ToLower(strings.TrimSpace(value))
	if len(h) != 40 {
		return "", false
	}
	if _, err := hex.DecodeString(h); err != nil {
		return "", false
	}
	return h, true
}

func buildMagnet(hash, name string, extra []string) string {
	var b strings.Builder
	b.WriteString("magnet:?xt=urn:btih:")
	b.WriteString(strings.ToLower(hash))
	b.WriteString("&dn=")
	b.WriteString(url.QueryEscape(strings.TrimSpace(name)))
	seen := map[string]bool{}
	for _, list := range [][]string{extra, defaultMagnetTrackers} {
		for _, tr := range list {
			tr = strings.TrimSpace(tr)
			if tr == "" || seen[tr] {
				continue
			}
			seen[tr] = true
			b.WriteString("&tr=")
			b.WriteString(url.QueryEscape(tr))
		}
	}
	return b.String()
}

func torrentHTTPClient(c *http.Client) *http.Client {
	if c != nil {
		return c
	}
	return &http.Client{Timeout: 12 * time.Second}
}

func torrentUserAgent(ua string) string {
	if strings.TrimSpace(ua) == "" {
		return "MuleZ"
	}
	return ua
}

func torrentGet(ctx context.Context, client *http.Client, rawURL, userAgent string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", torrentUserAgent(userAgent))
	req.Header.Set("Accept", "application/json, application/rss+xml, application/xml, text/xml, */*")
	resp, err := torrentHTTPClient(client).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, torrentSearchMaxBody+1))
	if err != nil {
		return nil, err
	}
	if len(body) > torrentSearchMaxBody {
		return nil, errors.New("response too large")
	}
	if resp.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(string(body))
		if len(msg) > 160 {
			msg = msg[:160]
		}
		if msg == "" {
			msg = resp.Status
		}
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, msg)
	}
	return body, nil
}

// --- The Pirate Bay (apibay.org) ---

type TPBProvider struct {
	BaseURL   string
	Client    *http.Client
	UserAgent string
}

func NewTPBProvider() *TPBProvider {
	return &TPBProvider{BaseURL: "https://apibay.org", UserAgent: "MuleZ"}
}

func (p *TPBProvider) Name() string { return "TPB" }

func (p *TPBProvider) Search(ctx context.Context, query string) ([]SearchResult, error) {
	base := strings.TrimRight(p.BaseURL, "/")
	if base == "" {
		base = "https://apibay.org"
	}
	body, err := torrentGet(ctx, p.Client, base+"/q.php?q="+url.QueryEscape(query), p.UserAgent)
	if err != nil {
		return nil, err
	}
	var raw []struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		InfoHash string `json:"info_hash"`
		Seeders  string `json:"seeders"`
		Leechers string `json:"leechers"`
		Size     string `json:"size"`
		Category string `json:"category"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("invalid TPB response: %w", err)
	}
	out := make([]SearchResult, 0, len(raw))
	for _, item := range raw {
		hash, ok := normalizeInfoHash(item.InfoHash)
		if !ok || item.ID == "0" || strings.EqualFold(item.Name, "No results returned") {
			continue
		}
		category, _ := strconv.Atoi(strings.TrimSpace(item.Category))
		typ, allowed := tpbCategoryType(category)
		if !allowed {
			continue
		}
		size, _ := strconv.ParseInt(strings.TrimSpace(item.Size), 10, 64)
		seeders, _ := strconv.Atoi(strings.TrimSpace(item.Seeders))
		leechers, _ := strconv.Atoi(strings.TrimSpace(item.Leechers))
		out = append(out, SearchResult{
			Name: item.Name, Hash: hash, Size: size, Type: typ, Network: Network,
			Sources: seeders, Seeders: seeders, Leechers: leechers,
			Provider: p.Name(), Magnet: buildMagnet(hash, item.Name, nil),
		})
	}
	return out, nil
}

func tpbCategoryType(code int) (string, bool) {
	switch {
	case code >= 100 && code < 200:
		return "Audio", true
	case code >= 200 && code < 300:
		return "Vídeo", true
	case code >= 300 && code < 500:
		return "Programa", true
	case code >= 500 && code < 600:
		// Adult category is intentionally omitted from MuleZ results.
		return "", false
	case code >= 600 && code < 700:
		return "Otro", true
	default:
		return "Otro", true
	}
}

// --- YTS ---

type YTSProvider struct {
	BaseURLs  []string
	Client    *http.Client
	UserAgent string
}

func NewYTSProvider() *YTSProvider {
	return &YTSProvider{
		BaseURLs:  []string{"https://yts.lt", "https://movies-api.accel.li"},
		UserAgent: "MuleZ",
	}
}

func (p *YTSProvider) Name() string { return "YTS" }

func (p *YTSProvider) Search(ctx context.Context, query string) ([]SearchResult, error) {
	bases := p.BaseURLs
	if len(bases) == 0 {
		bases = []string{"https://yts.lt", "https://movies-api.accel.li"}
	}
	var lastErr error
	for _, base := range bases {
		base = strings.TrimRight(strings.TrimSpace(base), "/")
		if base == "" {
			continue
		}
		u := base + "/api/v2/list_movies.json?query_term=" + url.QueryEscape(query) + "&limit=20"
		body, err := torrentGet(ctx, p.Client, u, p.UserAgent)
		if err != nil {
			lastErr = err
			continue
		}
		results, err := parseYTS(body)
		if err != nil {
			lastErr = err
			continue
		}
		return results, nil
	}
	if lastErr == nil {
		lastErr = errors.New("YTS has no configured endpoint")
	}
	return nil, lastErr
}

func parseYTS(body []byte) ([]SearchResult, error) {
	var parsed struct {
		Status string `json:"status"`
		Data   struct {
			Movies []struct {
				TitleLong string `json:"title_long"`
				Title     string `json:"title"`
				Year      int    `json:"year"`
				Torrents  []struct {
					Hash      string `json:"hash"`
					Quality   string `json:"quality"`
					Type      string `json:"type"`
					VideoCode string `json:"video_codec"`
					Seeds     int    `json:"seeds"`
					Peers     int    `json:"peers"`
					Size      string `json:"size"`
					SizeBytes int64  `json:"size_bytes"`
				} `json:"torrents"`
			} `json:"movies"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("invalid YTS response: %w", err)
	}
	if parsed.Status != "" && parsed.Status != "ok" {
		return nil, fmt.Errorf("YTS status: %s", parsed.Status)
	}
	out := make([]SearchResult, 0, 24)
	for _, movie := range parsed.Data.Movies {
		label := strings.TrimSpace(movie.TitleLong)
		if label == "" {
			label = strings.TrimSpace(movie.Title)
			if movie.Year > 0 {
				label = fmt.Sprintf("%s (%d)", label, movie.Year)
			}
		}
		for _, t := range movie.Torrents {
			hash, ok := normalizeInfoHash(t.Hash)
			if !ok {
				continue
			}
			tags := make([]string, 0, 3)
			if t.Quality != "" {
				tags = append(tags, t.Quality)
			}
			if t.Type != "" {
				tags = append(tags, t.Type)
			}
			if t.VideoCode != "" {
				tags = append(tags, t.VideoCode)
			}
			name := label
			if len(tags) > 0 {
				name += " [" + strings.Join(tags, " ") + "]"
			}
			size := t.SizeBytes
			if size <= 0 {
				size = parseHumanSize(t.Size)
			}
			out = append(out, SearchResult{
				Name: name, Hash: hash, Size: size, Type: "Vídeo", Network: Network,
				Sources: t.Seeds, Seeders: t.Seeds, Leechers: t.Peers,
				Provider: "YTS", Magnet: buildMagnet(hash, name, nil),
			})
		}
	}
	return out, nil
}

// --- Nyaa RSS ---

type NyaaProvider struct {
	BaseURL   string
	Client    *http.Client
	UserAgent string
}

func NewNyaaProvider() *NyaaProvider {
	return &NyaaProvider{BaseURL: "https://nyaa.si", UserAgent: "MuleZ"}
}

func (p *NyaaProvider) Name() string { return "Nyaa" }

func (p *NyaaProvider) Search(ctx context.Context, query string) ([]SearchResult, error) {
	base := strings.TrimRight(p.BaseURL, "/")
	if base == "" {
		base = "https://nyaa.si"
	}
	u := base + "/?page=rss&q=" + url.QueryEscape(query) + "&c=0_0&f=0"
	body, err := torrentGet(ctx, p.Client, u, p.UserAgent)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Channel struct {
			Items []struct {
				Title      string `xml:"title"`
				InfoHash   string `xml:"infoHash"`
				Seeders    string `xml:"seeders"`
				Leechers   string `xml:"leechers"`
				CategoryID string `xml:"categoryId"`
				Size       string `xml:"size"`
			} `xml:"item"`
		} `xml:"channel"`
	}
	if err := xml.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("invalid Nyaa response: %w", err)
	}
	out := make([]SearchResult, 0, len(parsed.Channel.Items))
	for _, item := range parsed.Channel.Items {
		hash, ok := normalizeInfoHash(item.InfoHash)
		if !ok || strings.TrimSpace(item.Title) == "" {
			continue
		}
		seeders, _ := strconv.Atoi(strings.TrimSpace(item.Seeders))
		leechers, _ := strconv.Atoi(strings.TrimSpace(item.Leechers))
		out = append(out, SearchResult{
			Name: strings.TrimSpace(item.Title), Hash: hash, Size: parseHumanSize(item.Size),
			Type: nyaaCategoryType(item.CategoryID), Network: Network,
			Sources: seeders, Seeders: seeders, Leechers: leechers,
			Provider: "Nyaa", Magnet: buildMagnet(hash, item.Title, nil),
		})
	}
	return out, nil
}

func nyaaCategoryType(id string) string {
	switch {
	case strings.HasPrefix(id, "1_"), strings.HasPrefix(id, "3_"):
		return "Vídeo"
	case strings.HasPrefix(id, "2_"):
		return "Audio"
	case strings.HasPrefix(id, "4_"), strings.HasPrefix(id, "5_"):
		return "Programa"
	case strings.HasPrefix(id, "6_"):
		return "Imagen"
	default:
		return "Otro"
	}
}

// --- EZTV (IMDb lookup only) ---

var imdbQueryRe = regexp.MustCompile(`(?i)^tt(\d{4,10})$`)

type EZTVProvider struct {
	BaseURL   string
	Client    *http.Client
	UserAgent string
}

func NewEZTVProvider() *EZTVProvider {
	return &EZTVProvider{BaseURL: "https://eztvx.to", UserAgent: "MuleZ"}
}

func (p *EZTVProvider) Name() string { return "EZTV" }

func (p *EZTVProvider) Search(ctx context.Context, query string) ([]SearchResult, error) {
	// EZTV's public JSON API does not support free-text search. It can list
	// torrents for an IMDb id, so text queries are handled by TPB/YTS/Nyaa.
	match := imdbQueryRe.FindStringSubmatch(strings.TrimSpace(query))
	if match == nil {
		return nil, nil
	}
	base := strings.TrimRight(p.BaseURL, "/")
	if base == "" {
		base = "https://eztvx.to"
	}
	u := base + "/api/get-torrents?limit=100&imdb_id=" + url.QueryEscape(match[1])
	body, err := torrentGet(ctx, p.Client, u, p.UserAgent)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Torrents []struct {
			Hash      string `json:"hash"`
			Filename  string `json:"filename"`
			Title     string `json:"title"`
			MagnetURL string `json:"magnet_url"`
			Seeds     int    `json:"seeds"`
			Peers     int    `json:"peers"`
			SizeBytes string `json:"size_bytes"`
		} `json:"torrents"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("invalid EZTV response: %w", err)
	}
	out := make([]SearchResult, 0, len(parsed.Torrents))
	for _, t := range parsed.Torrents {
		hash, ok := normalizeInfoHash(t.Hash)
		if !ok {
			continue
		}
		name := strings.TrimSpace(t.Filename)
		if name == "" {
			name = strings.TrimSpace(t.Title)
		}
		if name == "" {
			continue
		}
		size, _ := strconv.ParseInt(strings.TrimSpace(t.SizeBytes), 10, 64)
		magnet := strings.TrimSpace(t.MagnetURL)
		if !strings.HasPrefix(magnet, "magnet:?") {
			magnet = buildMagnet(hash, name, nil)
		}
		out = append(out, SearchResult{
			Name: name, Hash: hash, Size: size, Type: "Vídeo", Network: Network,
			Sources: t.Seeds, Seeders: t.Seeds, Leechers: t.Peers,
			Provider: "EZTV", Magnet: magnet,
		})
	}
	return out, nil
}

// parseHumanSize converts strings such as "1.85 GB" or "99.4 MiB" to bytes.
func parseHumanSize(value string) int64 {
	fields := strings.Fields(strings.TrimSpace(value))
	if len(fields) != 2 {
		return 0
	}
	num, err := strconv.ParseFloat(strings.ReplaceAll(fields[0], ",", "."), 64)
	if err != nil || num < 0 {
		return 0
	}
	unit := strings.ToUpper(fields[1])
	mult := float64(1)
	switch unit {
	case "KB", "KIB":
		mult = 1024
	case "MB", "MIB":
		mult = 1024 * 1024
	case "GB", "GIB":
		mult = 1024 * 1024 * 1024
	case "TB", "TIB":
		mult = 1024 * 1024 * 1024 * 1024
	}
	return int64(math.Round(num * mult))
}

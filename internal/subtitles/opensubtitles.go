package subtitles

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const openSubtitlesBaseURL = "https://api.opensubtitles.com/api/v1"

// OpenSubtitles implements Provider using the official OpenSubtitles REST API.
type OpenSubtitles struct {
	APIKey    string
	UserAgent string
	BaseURL   string
	Client    *http.Client
}

// NewOpenSubtitles creates an OpenSubtitles client.
func NewOpenSubtitles(apiKey, userAgent string) *OpenSubtitles {
	if strings.TrimSpace(userAgent) == "" {
		userAgent = "MuleZ"
	}
	return &OpenSubtitles{
		APIKey:    strings.TrimSpace(apiKey),
		UserAgent: userAgent,
		BaseURL:   openSubtitlesBaseURL,
		Client:    &http.Client{Timeout: 20 * time.Second},
	}
}

func (o *OpenSubtitles) Name() string { return "opensubtitles" }

// osID accepts file_id as either a JSON number or a numeric string.
type osID int64

func (v *osID) UnmarshalJSON(b []byte) error {
	s := strings.Trim(strings.TrimSpace(string(b)), `"`)
	if s == "" || s == "null" {
		*v = 0
		return nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return err
	}
	*v = osID(n)
	return nil
}

type osSearchResponse struct {
	TotalCount int          `json:"total_count"`
	Data       []osSubtitle `json:"data"`
}

type osSubtitle struct {
	ID         string `json:"id"`
	Attributes struct {
		Language          string `json:"language"`
		DownloadCount     int    `json:"download_count"`
		HearingImpaired   bool   `json:"hearing_impaired"`
		HD                bool   `json:"hd"`
		Release           string `json:"release"`
		MovieName         string `json:"movie_name"`
		Year              int    `json:"year"`
		SeasonNumber      int    `json:"season_number"`
		EpisodeNumber     int    `json:"episode_number"`
		MovieHashMatch    bool   `json:"moviehash_match"`
		AITranslated      bool   `json:"ai_translated"`
		MachineTranslated bool   `json:"machine_translated"`
		URL               string `json:"url"`
		FeatureDetails    struct {
			Title   string `json:"title"`
			Year    int    `json:"year"`
			Season  int    `json:"season_number"`
			Episode int    `json:"episode_number"`
		} `json:"feature_details"`
		Files []struct {
			FileID   osID   `json:"file_id"`
			FileName string `json:"file_name"`
		} `json:"files"`
	} `json:"attributes"`
}

type osDownloadResponse struct {
	Link      string `json:"link"`
	FileName  string `json:"file_name"`
	Message   string `json:"message"`
	Remaining int    `json:"remaining"`
}

func (o *OpenSubtitles) client() *http.Client {
	if o.Client != nil {
		return o.Client
	}
	return http.DefaultClient
}

func (o *OpenSubtitles) base() string {
	if strings.TrimSpace(o.BaseURL) != "" {
		return strings.TrimRight(o.BaseURL, "/")
	}
	return openSubtitlesBaseURL
}

func (o *OpenSubtitles) headers(req *http.Request, jsonBody bool) {
	req.Header.Set("Api-Key", o.APIKey)
	req.Header.Set("User-Agent", o.UserAgent)
	req.Header.Set("Accept", "application/json")
	if jsonBody {
		req.Header.Set("Content-Type", "application/json")
	}
}

type subtitleQueryAttempt struct {
	Query   string
	Year    int
	Season  int
	Episode int
}

// queryAttempts returns progressively broader OpenSubtitles queries. The API
// rejects most TV episode searches when a year is also supplied, so episode
// searches try without the year first and only fall back to looser text.
func subtitleQueryAttempts(q Query) []subtitleQueryAttempt {
	title := strings.TrimSpace(q.Title)
	if title == "" {
		return nil
	}
	var out []subtitleQueryAttempt
	if q.Season > 0 && q.Episode > 0 {
		out = append(out,
			subtitleQueryAttempt{Query: title, Season: q.Season, Episode: q.Episode},
			subtitleQueryAttempt{Query: fmt.Sprintf("%s S%02dE%02d", title, q.Season, q.Episode)},
		)
		if q.Year > 0 {
			out = append(out, subtitleQueryAttempt{Query: title, Year: q.Year, Season: q.Season, Episode: q.Episode})
		}
		return out
	}
	if q.Year > 0 {
		out = append(out, subtitleQueryAttempt{Query: title, Year: q.Year})
	}
	out = append(out, subtitleQueryAttempt{Query: title})
	if q.Year > 0 {
		out = append(out, subtitleQueryAttempt{Query: fmt.Sprintf("%s %d", title, q.Year)})
	}
	return out
}

// Search finds subtitles by OpenSubtitles moviehash first and falls back to
// several title/season/episode queries for languages the hash did not cover.
func (o *OpenSubtitles) Search(ctx context.Context, q Query) ([]Candidate, error) {
	if strings.TrimSpace(o.APIKey) == "" {
		return nil, ErrNoAPIKey
	}
	if len(q.Languages) == 0 {
		return nil, errors.New("no subtitle languages requested")
	}
	var all []Candidate
	var firstErr error
	covered := map[string]bool{}

	if q.Hash != "" && q.Size > 0 {
		params := url.Values{}
		params.Set("moviehash", q.Hash)
		params.Set("moviebytesize", strconv.FormatInt(q.Size, 10))
		params.Set("languages", strings.Join(q.Languages, ","))
		results, err := o.searchParams(ctx, params, q)
		if err != nil {
			firstErr = err
			if providerStatus(err) == http.StatusUnauthorized || providerStatus(err) == http.StatusForbidden || providerStatus(err) == http.StatusTooManyRequests {
				return nil, err
			}
		} else {
			all = append(all, results...)
			for _, c := range results {
				covered[c.Language] = true
			}
		}
	}

	allCovered := func() bool {
		for _, lang := range q.Languages {
			if !languageCovered(covered, lang) {
				return false
			}
		}
		return true
	}
	for _, attempt := range subtitleQueryAttempts(q) {
		if allCovered() {
			break
		}
		params := url.Values{}
		params.Set("query", attempt.Query)
		params.Set("languages", strings.Join(q.Languages, ","))
		if attempt.Year > 0 {
			params.Set("year", strconv.Itoa(attempt.Year))
		}
		if attempt.Season > 0 && attempt.Episode > 0 {
			params.Set("season_number", strconv.Itoa(attempt.Season))
			params.Set("episode_number", strconv.Itoa(attempt.Episode))
		}
		params.Set("order_by", "download_count")
		params.Set("order_direction", "desc")
		results, err := o.searchParams(ctx, params, q)
		if err != nil {
			if providerStatus(err) == http.StatusUnauthorized || providerStatus(err) == http.StatusForbidden || providerStatus(err) == http.StatusTooManyRequests {
				return nil, err
			}
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		all = append(all, results...)
		for _, c := range results {
			covered[c.Language] = true
		}
	}
	if len(all) == 0 && firstErr != nil {
		return nil, firstErr
	}

	// Keep only requested languages, de-duplicate by file_id and sort by score.
	seen := map[string]bool{}
	out := make([]Candidate, 0, len(all))
	for _, c := range all {
		if c.FileID == 0 || c.Language == "" {
			continue
		}
		if !matchesAnyLanguage(c.Language, q.Languages) {
			continue
		}
		key := strconv.FormatInt(c.FileID, 10)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		if out[i].Downloads != out[j].Downloads {
			return out[i].Downloads > out[j].Downloads
		}
		return out[i].Release < out[j].Release
	})
	if len(out) > 40 {
		out = out[:40]
	}
	if out == nil {
		out = []Candidate{}
	}
	return out, nil
}

func languageCovered(covered map[string]bool, requested string) bool {
	for lang := range covered {
		if languageMatches(lang, requested) {
			return true
		}
	}
	return false
}

func matchesAnyLanguage(candidate string, requested []string) bool {
	for _, lang := range requested {
		if languageMatches(candidate, lang) {
			return true
		}
	}
	return false
}

func providerStatus(err error) int {
	var pe *ProviderError
	if errors.As(err, &pe) {
		return pe.Status
	}
	return 0
}

func (o *OpenSubtitles) searchParams(ctx context.Context, params url.Values, q Query) ([]Candidate, error) {
	u := o.base() + "/subtitles?" + params.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	o.headers(req, false)
	resp, err := o.client().Do(req)
	if err != nil {
		return nil, &ProviderError{Provider: o.Name(), Message: err.Error()}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, &ProviderError{Provider: o.Name(), Message: err.Error()}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &ProviderError{Provider: o.Name(), Status: resp.StatusCode, Message: apiMessage(body, resp.Status)}
	}
	var parsed osSearchResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, &ProviderError{Provider: o.Name(), Status: resp.StatusCode, Message: "invalid JSON response"}
	}
	videoTokens := tokenizeForScore(q.Filename)
	out := make([]Candidate, 0, len(parsed.Data))
	for _, item := range parsed.Data {
		a := item.Attributes
		if len(a.Files) == 0 || a.Files[0].FileID == 0 {
			continue
		}
		lang, ok := NormalizeLanguage(a.Language)
		if !ok {
			continue
		}
		c := Candidate{
			Provider: o.Name(), FileID: int64(a.Files[0].FileID), Language: lang,
			Release: a.Release, MovieName: a.MovieName, FileName: a.Files[0].FileName,
			Downloads: a.DownloadCount, HearingImpaired: a.HearingImpaired,
			HashMatch: a.MovieHashMatch, AITranslated: a.AITranslated || a.MachineTranslated,
		}
		if c.Release == "" {
			c.Release = c.MovieName
		}
		year := a.Year
		if year == 0 {
			year = a.FeatureDetails.Year
		}
		season := a.SeasonNumber
		if season == 0 {
			season = a.FeatureDetails.Season
		}
		episode := a.EpisodeNumber
		if episode == 0 {
			episode = a.FeatureDetails.Episode
		}
		c.Score = scoreCandidate(q, c, year, season, episode, videoTokens)
		out = append(out, c)
	}
	return out, nil
}

func scoreCandidate(q Query, c Candidate, year, season, episode int, videoTokens map[string]bool) int {
	score := 0
	if c.HashMatch {
		score += 100
	}
	if q.Season > 0 && q.Episode > 0 {
		if season == q.Season && episode == q.Episode {
			score += 30
		} else if season > 0 && episode > 0 {
			score -= 40
		}
	}
	if q.Year > 0 && year > 0 {
		diff := year - q.Year
		if diff < 0 {
			diff = -diff
		}
		switch {
		case diff == 0:
			score += 12
		case diff <= 1:
			score += 9
		case diff <= 2:
			score += 5
		case diff <= 4:
			score += 2
		}
	}
	if len(videoTokens) > 0 {
		candTokens := tokenizeForScore(c.Release + " " + c.FileName)
		shared := 0
		for tok := range videoTokens {
			if candTokens[tok] {
				shared++
			}
		}
		if shared > 0 {
			score += int(math.Round(float64(shared) / float64(len(videoTokens)) * 40))
		}
	}
	if c.Downloads > 0 {
		score += int(math.Round(math.Log10(float64(c.Downloads)+1) * 3))
	}
	if c.AITranslated {
		score -= 10
	}
	return score
}

// Download requests the download link for one subtitle file and fetches it.
func (o *OpenSubtitles) Download(ctx context.Context, fileID int64) (ProviderDownload, error) {
	if strings.TrimSpace(o.APIKey) == "" {
		return ProviderDownload{}, ErrNoAPIKey
	}
	payload, _ := json.Marshal(map[string]any{"file_id": fileID, "sub_format": "srt"})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.base()+"/download", bytes.NewReader(payload))
	if err != nil {
		return ProviderDownload{}, err
	}
	o.headers(req, true)
	resp, err := o.client().Do(req)
	if err != nil {
		return ProviderDownload{}, &ProviderError{Provider: o.Name(), Message: err.Error()}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return ProviderDownload{}, &ProviderError{Provider: o.Name(), Message: err.Error()}
	}
	if resp.StatusCode != http.StatusOK {
		return ProviderDownload{}, &ProviderError{Provider: o.Name(), Status: resp.StatusCode, Message: apiMessage(body, resp.Status)}
	}
	var dl osDownloadResponse
	if err := json.Unmarshal(body, &dl); err != nil {
		return ProviderDownload{}, &ProviderError{Provider: o.Name(), Status: resp.StatusCode, Message: "invalid JSON response"}
	}
	if strings.TrimSpace(dl.Link) == "" {
		msg := dl.Message
		if msg == "" {
			msg = "provider returned no download link"
		}
		return ProviderDownload{}, &ProviderError{Provider: o.Name(), Status: resp.StatusCode, Message: msg}
	}
	link, err := url.Parse(dl.Link)
	if err != nil || (link.Scheme != "https" && link.Scheme != "http") {
		return ProviderDownload{}, &ProviderError{Provider: o.Name(), Message: "invalid download link"}
	}
	dlReq, err := http.NewRequestWithContext(ctx, http.MethodGet, dl.Link, nil)
	if err != nil {
		return ProviderDownload{}, &ProviderError{Provider: o.Name(), Message: err.Error()}
	}
	dlReq.Header.Set("User-Agent", o.UserAgent)
	dlResp, err := o.client().Do(dlReq)
	if err != nil {
		return ProviderDownload{}, &ProviderError{Provider: o.Name(), Message: err.Error()}
	}
	defer dlResp.Body.Close()
	if dlResp.StatusCode != http.StatusOK {
		errBody, _ := io.ReadAll(io.LimitReader(dlResp.Body, 4096))
		return ProviderDownload{}, &ProviderError{Provider: o.Name(), Status: dlResp.StatusCode, Message: apiMessage(errBody, dlResp.Status)}
	}
	data, err := io.ReadAll(io.LimitReader(dlResp.Body, 25<<20))
	if err != nil {
		return ProviderDownload{}, &ProviderError{Provider: o.Name(), Message: err.Error()}
	}
	if len(data) == 0 {
		return ProviderDownload{}, &ProviderError{Provider: o.Name(), Message: "empty subtitle download"}
	}
	name := dl.FileName
	if name == "" {
		name = filenameFromDisposition(dlResp.Header.Get("Content-Disposition"))
	}
	return ProviderDownload{Data: data, FileName: name}, nil
}

func apiMessage(body []byte, fallback string) string {
	var parsed struct {
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	if json.Unmarshal(body, &parsed) == nil {
		if parsed.Message != "" {
			return parsed.Message
		}
		if parsed.Error != "" {
			return parsed.Error
		}
	}
	text := strings.TrimSpace(string(body))
	if text == "" {
		return fallback
	}
	if len(text) > 300 {
		text = text[:300]
	}
	return text
}

func filenameFromDisposition(value string) string {
	for _, part := range strings.Split(value, ";") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(strings.ToLower(part), "filename=") {
			name := strings.Trim(strings.TrimPrefix(part, "filename="), `"`)
			if name != "" {
				return name
			}
		}
	}
	return ""
}

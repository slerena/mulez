package subtitles

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mulez/internal/settings"
	"mulez/internal/version"
)

const (
	searchCacheTTL      = 10 * time.Minute
	autoAttemptCooldown = 6 * time.Hour
	autoInterval        = 2 * time.Minute
	autoInitialDelay    = 20 * time.Second
	autoMaxVideosRun    = 3
	autoMaxDownloadsRun = 6
)

type cacheEntry struct {
	expires    time.Time
	candidates []Candidate
}

// Service scans the downloads library and downloads subtitles.
type Service struct {
	root            string
	getSettings     func() settings.Settings
	providerFactory func(settings.Settings) (Provider, error)
	log             *slog.Logger

	cacheMu sync.Mutex
	cache   map[string]cacheEntry

	autoMu       sync.Mutex
	attempted    map[string]time.Time
	quotaUntil   time.Time
	autoCancel   context.CancelFunc
	autoWG       sync.WaitGroup
	autoInterval time.Duration
	initialDelay time.Duration
}

// New creates a subtitle service backed by OpenSubtitles.
func New(root string, store *settings.Store, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	get := func() settings.Settings {
		if store == nil {
			return settings.Defaults()
		}
		return store.Get()
	}
	factory := func(st settings.Settings) (Provider, error) {
		key := strings.TrimSpace(st.OpenSubtitlesAPIKey)
		if key == "" {
			return nil, ErrNoAPIKey
		}
		return NewOpenSubtitles(key, "MuleZ v"+version.Version), nil
	}
	return NewWithProvider(root, get, factory, log)
}

// NewWithProvider creates a service with a custom provider factory (tests).
func NewWithProvider(root string, get func() settings.Settings, factory func(settings.Settings) (Provider, error), log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		abs = root
	}
	return &Service{
		root: abs, getSettings: get, providerFactory: factory, log: log,
		cache: make(map[string]cacheEntry), attempted: make(map[string]time.Time),
		autoInterval: autoInterval, initialDelay: autoInitialDelay,
	}
}

func (s *Service) settings() settings.Settings {
	if s.getSettings == nil {
		return settings.Defaults()
	}
	return s.getSettings()
}

func preferredLanguages(st settings.Settings) []string {
	list, err := NormalizeLanguages(st.SubtitleLanguages)
	if err != nil || len(list) == 0 {
		return []string{"es", "en"}
	}
	return list
}

func (s *Service) providerFor(st settings.Settings) (Provider, error) {
	if strings.TrimSpace(st.OpenSubtitlesAPIKey) == "" {
		return nil, ErrNoAPIKey
	}
	if s.providerFactory == nil {
		return nil, ErrNoAPIKey
	}
	p, err := s.providerFactory(st)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, ErrNoAPIKey
	}
	return p, nil
}

func (s *Service) rootReal() string {
	if real, err := filepath.EvalSymlinks(s.root); err == nil {
		return real
	}
	return s.root
}

// Library scans the downloads folder and reports each video's subtitles.
func (s *Service) Library() (Library, error) {
	st := s.settings()
	return s.scanLibrary(st, preferredLanguages(st))
}

func (s *Service) scanLibrary(st settings.Settings, preferred []string) (Library, error) {
	root := s.rootReal()
	info, err := os.Stat(root)
	if err != nil {
		return Library{}, err
	}
	if !info.IsDir() {
		return Library{}, errors.New("downloads folder is not a directory")
	}
	lib := Library{Languages: preferred, APIKeyConfigured: strings.TrimSpace(st.OpenSubtitlesAPIKey) != "", Auto: st.SubtitlesAuto}
	dirCache := map[string][]os.DirEntry{}
	readDir := func(dir string) []os.DirEntry {
		if entries, ok := dirCache[dir]; ok {
			return entries
		}
		entries, _ := os.ReadDir(dir)
		dirCache[dir] = entries
		return entries
	}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			if path != root && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 || !d.Type().IsRegular() || !isVideoFile(d.Name()) {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() <= 0 {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		subs := subtitlesForVideo(root, path, readDir(filepath.Dir(path)))
		existingSet := map[string]bool{}
		existing := make([]string, 0, len(subs))
		for _, sub := range subs {
			if sub.Language != "" && sub.Language != "und" && !existingSet[sub.Language] {
				existingSet[sub.Language] = true
				existing = append(existing, sub.Language)
			}
		}
		sort.Strings(existing)
		missing := make([]string, 0, len(preferred))
		for _, lang := range preferred {
			if !languageSetHas(existing, lang) {
				missing = append(missing, lang)
			}
		}
		video := Video{
			Path: rel, Name: d.Name(), Size: info.Size(), Modified: info.ModTime().Unix(),
			MediaInfo: ParseMediaName(d.Name()), Subtitles: subs,
			Existing: existing, Missing: missing,
		}
		if len(missing) > 0 {
			lib.Missing++
		}
		lib.Videos = append(lib.Videos, video)
		return nil
	})
	if err != nil {
		return Library{}, err
	}
	sort.Slice(lib.Videos, func(i, j int) bool { return strings.ToLower(lib.Videos[i].Path) < strings.ToLower(lib.Videos[j].Path) })
	lib.Total = len(lib.Videos)
	return lib, nil
}

func languageSetHas(list []string, wanted string) bool {
	for _, item := range list {
		if languageMatches(item, wanted) {
			return true
		}
	}
	return false
}

func subtitlesForVideo(root, videoAbs string, entries []os.DirEntry) []SubtitleFile {
	base := strings.TrimSuffix(filepath.Base(videoAbs), filepath.Ext(videoAbs))
	dir := filepath.Dir(videoAbs)
	out := make([]SubtitleFile, 0, 2)
	for _, entry := range entries {
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || !isSubtitleFile(entry.Name()) {
			continue
		}
		lang, forced, ok := subtitleLanguageFor(base, entry.Name())
		if !ok {
			continue
		}
		rel, err := filepath.Rel(root, filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		out = append(out, SubtitleFile{
			Path: filepath.ToSlash(rel), Language: lang,
			Format: strings.TrimPrefix(strings.ToLower(filepath.Ext(entry.Name())), "."), Forced: forced,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

var forcedFlags = map[string]bool{
	"forced": true, "sdh": true, "hi": true, "cc": true, "default": true,
	"full": true, "foreign": true, "foreignonly": true,
}

func subtitleLanguageFor(videoBase, subName string) (lang string, forced bool, ok bool) {
	ext := filepath.Ext(subName)
	subBase := strings.TrimSuffix(subName, ext)
	if subBase == videoBase {
		return "und", false, true
	}
	prefix := videoBase + "."
	if !strings.HasPrefix(subBase, prefix) {
		return "", false, false
	}
	suffix := strings.TrimPrefix(subBase, prefix)
	tokens := strings.Split(suffix, ".")
	lang = ""
	for _, token := range tokens {
		t := strings.ToLower(strings.TrimSpace(token))
		if t == "" {
			return "", false, false
		}
		if forcedFlags[t] {
			forced = true
			continue
		}
		if code, valid := NormalizeLanguage(t); valid {
			if lang == "" {
				lang = code
			}
			continue
		}
		// A non-language token means this subtitle belongs to another file.
		return "", false, false
	}
	if lang == "" {
		lang = "und"
	}
	return lang, forced, true
}

func (s *Service) resolveFile(rel string) (abs, relClean string, info os.FileInfo, err error) {
	rel = strings.TrimSpace(filepath.FromSlash(rel))
	if rel == "" || filepath.IsAbs(rel) {
		return "", "", nil, ErrOutsideRoot
	}
	clean := filepath.Clean(rel)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
		return "", "", nil, ErrOutsideRoot
	}
	root := s.rootReal()
	candidate := filepath.Join(root, clean)
	real, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		if os.IsNotExist(err) {
			return "", "", nil, ErrFileNotFound
		}
		return "", "", nil, err
	}
	relToRoot, err := filepath.Rel(root, real)
	if err != nil || relToRoot == ".." || strings.HasPrefix(relToRoot, ".."+string(os.PathSeparator)) || filepath.IsAbs(relToRoot) {
		return "", "", nil, ErrOutsideRoot
	}
	info, err = os.Stat(real)
	if err != nil {
		return "", "", nil, ErrFileNotFound
	}
	return real, filepath.ToSlash(relToRoot), info, nil
}

func (s *Service) resolveVideo(rel string) (abs, relClean string, info os.FileInfo, err error) {
	abs, relClean, info, err = s.resolveFile(rel)
	if err != nil {
		if errors.Is(err, ErrFileNotFound) {
			return "", "", nil, ErrVideoNotFound
		}
		return "", "", nil, err
	}
	if info.IsDir() || !isVideoFile(abs) {
		return "", "", nil, ErrNotVideo
	}
	return abs, relClean, info, nil
}

func (s *Service) videoDetails(rel string, languages []string) (Video, string, os.FileInfo, error) {
	videoAbs, relClean, info, err := s.resolveVideo(rel)
	if err != nil {
		return Video{}, "", nil, err
	}
	st := s.settings()
	langs := languages
	if len(langs) == 0 {
		langs = preferredLanguages(st)
	}
	norm, err := NormalizeLanguages(langs)
	if err != nil || len(norm) == 0 {
		norm = preferredLanguages(st)
	}
	subs := subtitlesForVideo(s.rootReal(), videoAbs, readDirFiles(filepath.Dir(videoAbs)))
	existingSet := map[string]bool{}
	existing := make([]string, 0, len(subs))
	for _, sub := range subs {
		if sub.Language != "" && sub.Language != "und" && !existingSet[sub.Language] {
			existingSet[sub.Language] = true
			existing = append(existing, sub.Language)
		}
	}
	sort.Strings(existing)
	missing := make([]string, 0, len(norm))
	for _, lang := range norm {
		if !languageSetHas(existing, lang) {
			missing = append(missing, lang)
		}
	}
	video := Video{
		Path: relClean, Name: filepath.Base(videoAbs), Size: info.Size(),
		MediaInfo: ParseMediaName(filepath.Base(videoAbs)), Subtitles: subs,
		Existing: existing, Missing: missing,
	}
	return video, videoAbs, info, nil
}

// Video returns the library entry for one video, including its subtitles.
func (s *Service) Video(rel string) (Video, error) {
	video, _, _, err := s.videoDetails(rel, nil)
	return video, err
}

// Search queries the configured provider for one video.
func (s *Service) Search(ctx context.Context, rel string, languages []string) (SearchResult, error) {
	videoAbs, relClean, info, err := s.resolveVideo(rel)
	if err != nil {
		return SearchResult{}, err
	}
	st := s.settings()
	langs, err := NormalizeLanguages(languages)
	if err != nil || len(langs) == 0 {
		langs = preferredLanguages(st)
	}
	subs := subtitlesForVideo(s.rootReal(), videoAbs, readDirFiles(filepath.Dir(videoAbs)))
	existingSet := map[string]bool{}
	existing := make([]string, 0, len(subs))
	for _, sub := range subs {
		if sub.Language != "" && sub.Language != "und" && !existingSet[sub.Language] {
			existingSet[sub.Language] = true
			existing = append(existing, sub.Language)
		}
	}
	sort.Strings(existing)
	missing := make([]string, 0, len(langs))
	for _, lang := range langs {
		if !languageSetHas(existing, lang) {
			missing = append(missing, lang)
		}
	}
	video := Video{
		Path: relClean, Name: filepath.Base(videoAbs), Size: info.Size(),
		MediaInfo: ParseMediaName(filepath.Base(videoAbs)), Subtitles: subs,
		Existing: existing, Missing: missing,
	}
	provider, err := s.providerFor(st)
	if err != nil {
		return SearchResult{Video: video, Languages: langs}, err
	}
	hash, _ := OpenSubtitlesHash(videoAbs)
	media := video.MediaInfo
	q := Query{
		Title: media.Title, Year: media.Year, Season: media.Season, Episode: media.Episode,
		Hash: hash, Size: info.Size(), Languages: langs, Filename: filepath.Base(videoAbs),
	}
	cacheKey := s.cacheKey(st, relClean, info, langs)
	if candidates, ok := s.getCache(cacheKey); ok {
		return SearchResult{Video: video, Languages: langs, Hash: hash, Candidates: candidates}, nil
	}
	candidates, err := provider.Search(ctx, q)
	if err != nil {
		return SearchResult{Video: video, Languages: langs, Hash: hash}, err
	}
	s.putCache(cacheKey, candidates)
	return SearchResult{Video: video, Languages: langs, Hash: hash, Candidates: candidates}, nil
}

func readDirFiles(dir string) []os.DirEntry {
	entries, _ := os.ReadDir(dir)
	return entries
}

func (s *Service) cacheKey(st settings.Settings, rel string, info os.FileInfo, langs []string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(st.OpenSubtitlesAPIKey)))
	return fmt.Sprintf("%s|%d|%d|%s|%x", rel, info.Size(), info.ModTime().UnixNano(), strings.Join(langs, ","), sum[:8])
}

func (s *Service) getCache(key string) ([]Candidate, bool) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	entry, ok := s.cache[key]
	if !ok || time.Now().After(entry.expires) {
		if ok {
			delete(s.cache, key)
		}
		return nil, false
	}
	out := append([]Candidate(nil), entry.candidates...)
	return out, true
}

func (s *Service) putCache(key string, candidates []Candidate) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if len(s.cache) > 512 {
		s.cache = make(map[string]cacheEntry)
	}
	s.cache[key] = cacheEntry{expires: time.Now().Add(searchCacheTTL), candidates: append([]Candidate(nil), candidates...)}
}

func (s *Service) invalidateCache(rel string) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	prefix := rel + "|"
	for k := range s.cache {
		if strings.HasPrefix(k, prefix) {
			delete(s.cache, k)
		}
	}
}

// Download fetches a subtitle from the provider and writes it next to the
// video as <video>.<language>.<ext>.
func (s *Service) Download(ctx context.Context, rel, providerName string, fileID int64, language string, overwrite bool) (SavedSubtitle, error) {
	videoAbs, relClean, _, err := s.resolveVideo(rel)
	if err != nil {
		return SavedSubtitle{}, err
	}
	st := s.settings()
	provider, err := s.providerFor(st)
	if err != nil {
		return SavedSubtitle{}, err
	}
	if providerName == "" {
		providerName = provider.Name()
	}
	if !strings.EqualFold(providerName, provider.Name()) {
		return SavedSubtitle{}, ErrNoProvider
	}
	if fileID <= 0 {
		return SavedSubtitle{}, errors.New("invalid subtitle file id")
	}
	lang, valid := NormalizeLanguage(language)
	if !valid {
		return SavedSubtitle{}, fmt.Errorf("invalid subtitle language %q", language)
	}
	dl, err := provider.Download(ctx, fileID)
	if err != nil {
		return SavedSubtitle{}, err
	}
	data, ext, err := extractSubtitle(dl.Data, dl.FileName)
	if err != nil {
		return SavedSubtitle{}, err
	}
	data = normalizeSubtitleEncoding(data)
	dir := filepath.Dir(videoAbs)
	base := strings.TrimSuffix(filepath.Base(videoAbs), filepath.Ext(videoAbs))
	target := filepath.Join(dir, base+"."+lang+"."+ext)
	relTarget, err := filepath.Rel(s.rootReal(), target)
	if err != nil || relTarget == ".." || strings.HasPrefix(relTarget, ".."+string(os.PathSeparator)) {
		return SavedSubtitle{}, ErrOutsideRoot
	}
	relTarget = filepath.ToSlash(relTarget)
	if _, err := os.Stat(target); err == nil && !overwrite {
		return SavedSubtitle{}, &ConflictError{Path: relTarget}
	}
	if err := writeFileAtomic(target, data, 0o644); err != nil {
		return SavedSubtitle{}, err
	}
	s.invalidateCache(relClean)
	return SavedSubtitle{
		Video: relClean, Path: relTarget, Language: lang, Format: ext,
		Bytes: len(data), Provider: provider.Name(),
	}, nil
}

// StartAuto starts the background job that tries to download missing
// subtitles for completed downloads when enabled in settings.
func (s *Service) StartAuto(ctx context.Context) {
	s.autoMu.Lock()
	if s.autoCancel != nil {
		s.autoMu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	s.autoCancel = cancel
	s.autoMu.Unlock()
	s.autoWG.Add(1)
	go func() {
		defer s.autoWG.Done()
		delay := s.initialDelay
		if delay <= 0 {
			delay = time.Second
		}
		timer := time.NewTimer(delay)
		defer timer.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-timer.C:
				s.autoProcess(runCtx)
				interval := s.autoInterval
				if interval <= 0 {
					interval = autoInterval
				}
				timer.Reset(interval)
			}
		}
	}()
}

// Close stops the automatic subtitle worker.
func (s *Service) Close() {
	s.autoMu.Lock()
	cancel := s.autoCancel
	s.autoCancel = nil
	s.autoMu.Unlock()
	if cancel != nil {
		cancel()
		s.autoWG.Wait()
	}
}

func (s *Service) autoProcess(ctx context.Context) {
	st := s.settings()
	if !st.SubtitlesAuto || strings.TrimSpace(st.OpenSubtitlesAPIKey) == "" {
		return
	}
	preferred := preferredLanguages(st)
	lib, err := s.scanLibrary(st, preferred)
	if err != nil {
		s.log.Debug("subtitle auto scan failed", "err", err)
		return
	}
	if s.autoQuotaBlocked() {
		return
	}
	// Priority files first, then newest: with a daily download quota, the
	// files the user explicitly wants (or just grabbed) get subtitles first.
	sortVideosForAuto(lib.Videos, st.SubtitlePriority)
	videos := 0
	downloads := 0
	for _, video := range lib.Videos {
		if videos >= autoMaxVideosRun || downloads >= autoMaxDownloadsRun || ctx.Err() != nil {
			break
		}
		if len(video.Missing) == 0 {
			continue
		}
		var try []string
		for _, lang := range video.Missing {
			if !s.autoCoolingDown(video.Path, lang) {
				try = append(try, lang)
			}
		}
		if len(try) == 0 {
			continue
		}
		videos++
		result, err := s.Search(ctx, video.Path, try)
		if err != nil {
			if errors.Is(err, ErrNoAPIKey) {
				return
			}
			s.log.Debug("subtitle auto search failed", "path", video.Path, "err", err)
			if providerStatus(err) == 429 || providerStatus(err) == 401 || providerStatus(err) == 403 {
				return
			}
			for _, lang := range try {
				s.markAutoAttempt(video.Path, lang)
			}
			continue
		}
		// Candidates arrive sorted by score; keep every candidate per language
		// so a dead/removed file_id can fall back to the next best release.
		foundByLang := map[string][]Candidate{}
		for _, cand := range result.Candidates {
			for _, lang := range try {
				if languageMatches(cand.Language, lang) {
					foundByLang[lang] = append(foundByLang[lang], cand)
				}
			}
		}
		for _, lang := range try {
			if downloads >= autoMaxDownloadsRun {
				break
			}
			cands := foundByLang[lang]
			if len(cands) == 0 {
				s.markAutoAttempt(video.Path, lang)
				continue
			}
			gotIt := false
			for attempt, cand := range cands {
				if attempt >= 3 {
					break
				}
				saved, err := s.Download(ctx, video.Path, cand.Provider, cand.FileID, lang, false)
				if err != nil {
					var conflict *ConflictError
					if errors.As(err, &conflict) {
						gotIt = true
						break
					}
					s.log.Debug("subtitle auto download failed", "path", video.Path, "lang", lang, "file_id", cand.FileID, "err", err)
					// Daily download quota and temporary throttling clear on
					// their own: do not put the video on a 6h cooldown, let the
					// next run pick it up once the quota resets.
					status := providerStatus(err)
					if status == 406 || status == 429 {
						s.setQuotaUntil(quotaResetFor(err, status))
						s.log.Info("subtitle download quota reached, will retry later", "video", video.Path, "err", err)
						return
					}
					continue
				}
				downloads++
				gotIt = true
				s.log.Info("subtitle downloaded automatically", "video", video.Path, "subtitle", saved.Path, "lang", lang, "provider", saved.Provider)
				break
			}
			if !gotIt {
				s.markAutoAttempt(video.Path, lang)
			}
		}
	}
}

// sortVideosForAuto orders pending videos: entries matching SubtitlePriority
// (case-insensitive path substring) come first in the configured order, then
// the newest files, then the rest by path.
func sortVideosForAuto(videos []Video, priority []string) {
	lower := make([]string, 0, len(priority))
	for _, p := range priority {
		if p = strings.ToLower(strings.TrimSpace(p)); p != "" {
			lower = append(lower, p)
		}
	}
	rank := func(v Video) int {
		path := strings.ToLower(v.Path)
		for i, p := range lower {
			if strings.Contains(path, p) {
				return i
			}
		}
		return len(lower)
	}
	sort.SliceStable(videos, func(i, j int) bool {
		ri, rj := rank(videos[i]), rank(videos[j])
		if ri != rj {
			return ri < rj
		}
		if videos[i].Modified != videos[j].Modified {
			return videos[i].Modified > videos[j].Modified
		}
		return videos[i].Path < videos[j].Path
	})
}

func (s *Service) autoQuotaBlocked() bool {
	s.autoMu.Lock()
	defer s.autoMu.Unlock()
	return !s.quotaUntil.IsZero() && time.Now().Before(s.quotaUntil)
}

func (s *Service) setQuotaUntil(at time.Time) {
	s.autoMu.Lock()
	defer s.autoMu.Unlock()
	if at.After(s.quotaUntil) {
		s.quotaUntil = at
	}
}

var quotaRenewalRe = regexp.MustCompile(`\((\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2} UTC)\)`)
var quotaWaitRe = regexp.MustCompile(`renewed in (\d+)\s*hours?\s*(?:and\s*(\d+)\s*minutes?)?`)

// quotaResetFor reads the renewal time OpenSubtitles puts in its 406 quota
// message. The message's ts= field is the request time, not the reset time.
func quotaResetFor(err error, status int) time.Time {
	now := time.Now()
	var pe *ProviderError
	if errors.As(err, &pe) {
		if m := quotaRenewalRe.FindStringSubmatch(pe.Message); m != nil {
			if at, err := time.Parse("2006-01-02 15:04:05 MST", m[1]); err == nil && at.After(now) {
				return at
			}
		}
		if m := quotaWaitRe.FindStringSubmatch(pe.Message); m != nil {
			hours, _ := strconv.Atoi(m[1])
			mins, _ := strconv.Atoi(m[2])
			wait := time.Duration(hours)*time.Hour + time.Duration(mins)*time.Minute
			if wait > 0 && wait < 48*time.Hour {
				return now.Add(wait)
			}
		}
	}
	if status == 429 {
		return now.Add(time.Minute)
	}
	return now.Add(time.Hour)
}

func (s *Service) autoCoolingDown(video, lang string) bool {
	s.autoMu.Lock()
	defer s.autoMu.Unlock()
	at, ok := s.attempted[video+"|"+lang]
	return ok && time.Since(at) < autoAttemptCooldown
}

func (s *Service) markAutoAttempt(video, lang string) {
	s.autoMu.Lock()
	defer s.autoMu.Unlock()
	if len(s.attempted) > 4096 {
		for k, at := range s.attempted {
			if time.Since(at) > autoAttemptCooldown {
				delete(s.attempted, k)
			}
		}
	}
	s.attempted[video+"|"+lang] = time.Now()
}

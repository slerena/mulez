package engine

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"mulez/internal/hash"
)

const (
	shareCacheVersion  = 1
	shareScanInterval  = 5 * time.Minute
	shareScanDelay     = 5 * time.Second
	shareOfferInterval = 15 * time.Minute
)

// ShareScanStatus reports the state of the recursive share scanner.
type ShareScanStatus struct {
	Scanning   bool      `json:"scanning"`
	LastScan   time.Time `json:"last_scan"`
	DurationMS int64     `json:"duration_ms"`
	Files      int       `json:"files"`
	Hashed     int       `json:"hashed"`
	Reused     int       `json:"reused"`
	Skipped    int       `json:"skipped"`
	Errors     int       `json:"errors"`
	Current    string    `json:"current,omitempty"`
	Error      string    `json:"error,omitempty"`
}

type shareCacheEntry struct {
	Path    string   `json:"path"`
	Size    int64    `json:"size"`
	ModTime int64    `json:"mtime"`
	Hash    string   `json:"hash"`
	Parts   []string `json:"parts,omitempty"`
}

type shareCacheFile struct {
	Version int               `json:"version"`
	Files   []shareCacheEntry `json:"files"`
}

// shareExcludedSuffixes are temporary or metadata files that must never be
// published as complete eD2k shares.
var shareExcludedSuffixes = []string{
	".part", ".partial", ".tmp", ".temp", ".crdownload", ".aria2",
	".!qb", ".!ut", ".downloading", ".incomplete", ".meta", ".torrent",
}

// StartShares begins the periodic recursive scan of the download folders.
func (e *Engine) StartShares() {
	e.shareMu.Lock()
	if e.shareCancel != nil {
		e.shareMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.shareCancel = cancel
	e.shareMu.Unlock()

	e.shareWG.Add(1)
	go func() {
		defer e.shareWG.Done()
		timer := time.NewTimer(shareScanDelay)
		defer timer.Stop()
		offerTicker := time.NewTicker(shareOfferInterval)
		defer offerTicker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				e.runShareScan(ctx)
				timer.Reset(shareScanInterval)
			case <-offerTicker.C:
				e.offerFiles()
			}
		}
	}()
}

// StopShares stops the periodic scanner. Manual refreshes still work.
func (e *Engine) StopShares() {
	e.shareMu.Lock()
	cancel := e.shareCancel
	e.shareCancel = nil
	e.shareMu.Unlock()
	if cancel != nil {
		cancel()
		e.shareWG.Wait()
	}
}

// SetShareExcluder registers a callback that returns absolute paths which must
// not be shared because they belong to an in-progress download (for example a
// torrent that has not finished yet).
func (e *Engine) SetShareExcluder(fn func() []string) {
	e.shareMu.Lock()
	e.shareExcluder = fn
	e.shareMu.Unlock()
}

// RefreshShares starts a scan in the background and returns its current
// status. Calling it while a scan is running is a no-op.
func (e *Engine) RefreshShares() ShareScanStatus {
	e.shareMu.Lock()
	if e.shareScan.Scanning {
		st := e.shareScan
		e.shareMu.Unlock()
		return st
	}
	e.shareScan.Scanning = true
	e.shareScan.Error = ""
	st := e.shareScan
	e.shareMu.Unlock()

	e.shareWG.Add(1)
	go func() {
		defer e.shareWG.Done()
		e.runShareScan(context.Background())
	}()
	return st
}

// ShareStatus returns the last scan state.
func (e *Engine) ShareStatus() ShareScanStatus {
	e.shareMu.Lock()
	defer e.shareMu.Unlock()
	return e.shareScan
}

func (e *Engine) runShareScan(ctx context.Context) {
	started := time.Now()
	e.shareMu.Lock()
	e.shareScan.Scanning = true
	e.shareScan.Error = ""
	e.shareScan.Current = ""
	e.shareMu.Unlock()

	cache := e.shareCacheSnapshot()
	excluded := map[string]bool{}
	e.shareMu.Lock()
	excluder := e.shareExcluder
	e.shareMu.Unlock()
	if excluder != nil {
		for _, path := range excluder() {
			if path != "" {
				excluded[filepath.Clean(path)] = true
			}
		}
	}

	status := ShareScanStatus{Scanning: true}
	newByPath := make(map[string]*Download)
	newByHash := make(map[hash.Hash]*Download)
	usedHashes := make(map[hash.Hash]bool)
	nextCache := make(map[string]shareCacheEntry)
	tempDir := ""
	if e.cfg.TempDir != "" {
		tempDir = filepath.Clean(e.cfg.TempDir)
	}

	for _, root := range e.shareRoots() {
		if ctx.Err() != nil {
			break
		}
		if info, err := os.Stat(root); err != nil || !info.IsDir() {
			continue
		}
		_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
			if ctx.Err() != nil {
				return filepath.SkipAll
			}
			if walkErr != nil {
				status.Errors++
				return nil
			}
			clean := filepath.Clean(path)
			if entry.IsDir() {
				if clean != filepath.Clean(root) && shareSkipDir(clean, entry.Name(), tempDir) {
					return filepath.SkipDir
				}
				return nil
			}
			if entry.Type()&os.ModeSymlink != 0 || !entry.Type().IsRegular() {
				return nil
			}
			defer func() {
				e.shareMu.Lock()
				e.shareScan.Files = len(newByHash)
				e.shareScan.Hashed = status.Hashed
				e.shareScan.Reused = status.Reused
				e.shareScan.Skipped = status.Skipped
				e.shareScan.Errors = status.Errors
				e.shareMu.Unlock()
			}()
			if shareSkipFile(entry.Name()) {
				status.Skipped++
				return nil
			}
			if excluded[clean] {
				status.Skipped++
				return nil
			}
			info, err := entry.Info()
			if err != nil {
				status.Errors++
				return nil
			}
			if info.Size() <= 0 || time.Since(info.ModTime()) < 2*time.Second {
				status.Skipped++
				return nil
			}

			if prev := newByPath[clean]; prev != nil {
				return nil
			}
			if existing := cache[clean]; existing.Size == info.Size() && existing.ModTime == info.ModTime().UnixNano() {
				if h, err := hash.Parse(existing.Hash); err == nil {
					if !usedHashes[h] {
						usedHashes[h] = true
						newByPath[clean] = externalShare(clean, h, uint64(info.Size()), parseHashes(existing.Parts), info.ModTime())
						newByHash[h] = newByPath[clean]
						nextCache[clean] = existing
						status.Reused++
						status.Files++
					} else {
						status.Skipped++
					}
					return nil
				}
			}

			e.shareMu.Lock()
			e.shareScan.Current = clean
			e.shareMu.Unlock()
			f, err := os.Open(clean)
			if err != nil {
				status.Errors++
				return nil
			}
			h, parts, err := hash.FileAt(f, uint64(info.Size()))
			f.Close()
			if err != nil {
				status.Errors++
				return nil
			}
			status.Hashed++
			if usedHashes[h] {
				status.Skipped++
				return nil
			}
			usedHashes[h] = true
			newByPath[clean] = externalShare(clean, h, uint64(info.Size()), parts, info.ModTime())
			newByHash[h] = newByPath[clean]
			nextCache[clean] = shareCacheEntry{
				Path: clean, Size: info.Size(), ModTime: info.ModTime().UnixNano(),
				Hash: h.String(), Parts: formatHashes(parts),
			}
			status.Files++
			return nil
		})
	}

	e.shareMu.Lock()
	for h, d := range e.externalShares {
		d.mu.RLock()
		u := d.Uploaded
		d.mu.RUnlock()
		if u > 0 {
			e.shareUploaded[h] = u
		}
	}
	for h, d := range newByHash {
		if u := e.shareUploaded[h]; u > 0 {
			d.Uploaded = u
		}
	}
	added := 0
	addedHashes := make([]hash.Hash, 0)
	for path, d := range newByPath {
		if e.shareByPath[path] == nil {
			added++
			addedHashes = append(addedHashes, d.Hash)
		}
	}
	removed := 0
	for path := range e.shareByPath {
		if newByPath[path] == nil {
			removed++
		}
	}
	e.externalShares = newByHash
	e.shareByPath = newByPath
	e.shareCache = nextCache
	e.shareScan = status
	e.shareScan.Scanning = false
	e.shareScan.LastScan = time.Now()
	e.shareScan.DurationMS = time.Since(started).Milliseconds()
	e.shareScan.Files = len(newByHash)
	e.shareScan.Current = ""
	e.shareMu.Unlock()

	e.saveShareCache(nextCache)
	if added > 0 || removed > 0 {
		e.offerFiles()
	}
	for _, h := range addedHashes {
		e.PublishKad(h)
	}
	e.log.Info("share scan finished", "files", len(newByHash), "added", added, "removed", removed,
		"hashed", status.Hashed, "reused", status.Reused, "errors", status.Errors)
}

func externalShare(path string, h hash.Hash, size uint64, parts []hash.Hash, mod time.Time) *Download {
	return &Download{
		Hash: h, Network: "disk", Name: filepath.Base(path), Size: size,
		State: DownloadComplete, Path: path, PartHashes: parts, AddedAt: mod,
	}
}

func (e *Engine) shareRoots() []string {
	roots := make([]string, 0, 1+len(e.cfg.ShareDirs))
	seen := map[string]bool{}
	add := func(dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		clean := filepath.Clean(dir)
		if seen[clean] {
			return
		}
		seen[clean] = true
		roots = append(roots, clean)
	}
	add(e.cfg.DownloadDir)
	for _, dir := range e.cfg.ShareDirs {
		add(dir)
	}
	return roots
}

func shareSkipDir(path, name, tempDir string) bool {
	if strings.HasPrefix(name, ".") || strings.EqualFold(name, "@eaDir") ||
		strings.EqualFold(name, "#recycle") || strings.EqualFold(name, "$RECYCLE.BIN") {
		return true
	}
	if tempDir != "" && filepath.Clean(path) == tempDir {
		return true
	}
	return false
}

func shareSkipFile(name string) bool {
	if strings.HasPrefix(name, ".") {
		return true
	}
	lower := strings.ToLower(name)
	for _, suffix := range shareExcludedSuffixes {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	return false
}

func (e *Engine) shareCacheSnapshot() map[string]shareCacheEntry {
	e.shareMu.Lock()
	defer e.shareMu.Unlock()
	out := make(map[string]shareCacheEntry, len(e.shareCache))
	for path, entry := range e.shareCache {
		out[path] = entry
	}
	return out
}

func (e *Engine) loadShareCache() {
	path := strings.TrimSpace(e.cfg.ShareCachePath)
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var file shareCacheFile
	if err := json.Unmarshal(raw, &file); err != nil || file.Version != shareCacheVersion {
		return
	}
	cache := make(map[string]shareCacheEntry, len(file.Files))
	for _, entry := range file.Files {
		if entry.Path == "" || entry.Hash == "" {
			continue
		}
		cache[entry.Path] = entry
	}
	e.shareMu.Lock()
	e.shareCache = cache
	e.shareMu.Unlock()
}

func (e *Engine) saveShareCache(cache map[string]shareCacheEntry) {
	path := strings.TrimSpace(e.cfg.ShareCachePath)
	if path == "" {
		return
	}
	files := make([]shareCacheEntry, 0, len(cache))
	for _, entry := range cache {
		files = append(files, entry)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	raw, err := json.MarshalIndent(shareCacheFile{Version: shareCacheVersion, Files: files}, "", "  ")
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

func formatHashes(parts []hash.Hash) []string {
	if len(parts) == 0 {
		return nil
	}
	out := make([]string, len(parts))
	for i, h := range parts {
		out[i] = h.String()
	}
	return out
}

func parseHashes(values []string) []hash.Hash {
	if len(values) == 0 {
		return nil
	}
	out := make([]hash.Hash, 0, len(values))
	for _, value := range values {
		h, err := hash.Parse(value)
		if err != nil {
			return nil
		}
		out = append(out, h)
	}
	return out
}

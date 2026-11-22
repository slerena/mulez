package engine

import (
	"os"
	"path/filepath"
	"strings"

	"mulez/internal/hash"
)

// ForgetPath removes the downloads and shared entries that point at path or at
// anything inside it. It is used after the file manager deletes files, so the
// Downloads and Shared views stop listing files that no longer exist.
func (e *Engine) ForgetPath(path string) int {
	path = absClean(path)
	if path == "" || path == "." {
		return 0
	}
	e.mu.RLock()
	hashes := make([]hash.Hash, 0)
	for h, d := range e.downloads {
		d.mu.RLock()
		p := d.Path
		d.mu.RUnlock()
		if p != "" && pathMatches(p, path) {
			hashes = append(hashes, h)
		}
	}
	e.mu.RUnlock()
	for _, h := range hashes {
		_ = e.RemoveDownload(h, false)
	}
	removed := len(hashes) + e.forgetExternalPath(path)
	if removed > 0 {
		e.offerFiles()
	}
	return removed
}

// MoveDownloadPath updates the paths of completed downloads and external
// shares after the file manager renames or moves them.
func (e *Engine) MoveDownloadPath(from, to string) int {
	from, to = absClean(from), absClean(to)
	if from == "" || to == "" || from == to {
		return 0
	}
	moved := 0
	e.mu.RLock()
	hashes := make([]hash.Hash, 0)
	for h, d := range e.downloads {
		d.mu.RLock()
		_, ok := rebasePath(d.Path, from, to)
		d.mu.RUnlock()
		if ok {
			hashes = append(hashes, h)
		}
	}
	e.mu.RUnlock()
	for _, h := range hashes {
		d := e.findDownload(h)
		if d == nil {
			continue
		}
		d.mu.Lock()
		if next, ok := rebasePath(d.Path, from, to); ok {
			d.Path = next
			moved++
		}
		d.mu.Unlock()
	}
	if moved > 0 {
		e.persist()
		e.emitDownloads()
	}

	e.shareMu.Lock()
	nextByPath := make(map[string]*Download, len(e.shareByPath))
	nextCache := make(map[string]shareCacheEntry, len(e.shareCache))
	for p, d := range e.shareByPath {
		next, ok := rebasePath(p, from, to)
		if !ok {
			nextByPath[p] = d
			if entry, found := e.shareCache[p]; found {
				nextCache[p] = entry
			}
			continue
		}
		d.mu.Lock()
		d.Path = next
		d.mu.Unlock()
		nextByPath[next] = d
		if entry, found := e.shareCache[p]; found {
			entry.Path = next
			nextCache[next] = entry
		}
		moved++
	}
	e.shareByPath = nextByPath
	e.shareCache = nextCache
	e.shareMu.Unlock()
	if moved > 0 {
		e.saveShareCache(nextCache)
	}
	return moved
}

// pruneMissingDownloads removes completed eD2k downloads whose final file no
// longer exists. It only acts when the download root itself is available, so a
// temporarily unmounted disk does not wipe the list.
func (e *Engine) pruneMissingDownloads() {
	root := absClean(e.cfg.DownloadDir)
	if root == "" || root == "." {
		return
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return
	}
	e.mu.RLock()
	hashes := make([]hash.Hash, 0)
	for h, d := range e.downloads {
		d.mu.RLock()
		state, path := d.State, d.Path
		d.mu.RUnlock()
		if state != DownloadComplete || path == "" || !pathMatches(path, root) {
			continue
		}
		if _, err := os.Stat(path); os.IsNotExist(err) {
			hashes = append(hashes, h)
		}
	}
	e.mu.RUnlock()
	for _, h := range hashes {
		_ = e.RemoveDownload(h, false)
	}
	if len(hashes) > 0 {
		e.log.Info("removed downloads whose file is missing", "count", len(hashes))
	}
}

func (e *Engine) forgetExternalPath(path string) int {
	e.shareMu.Lock()
	removed := 0
	for p, d := range e.shareByPath {
		if !pathMatches(p, path) {
			continue
		}
		delete(e.shareByPath, p)
		delete(e.externalShares, d.Hash)
		delete(e.shareCache, p)
		removed++
	}
	if removed > 0 {
		nextCache := make(map[string]shareCacheEntry, len(e.shareCache))
		for p, entry := range e.shareCache {
			nextCache[p] = entry
		}
		e.shareMu.Unlock()
		e.saveShareCache(nextCache)
		return removed
	}
	e.shareMu.Unlock()
	return 0
}

func pathMatches(path, base string) bool {
	path, base = absClean(path), absClean(base)
	if path == base {
		return true
	}
	return strings.HasPrefix(path, base+string(os.PathSeparator))
}

func rebasePath(path, from, to string) (string, bool) {
	path, from, to = absClean(path), absClean(from), absClean(to)
	if path == from {
		return to, true
	}
	prefix := from + string(os.PathSeparator)
	if strings.HasPrefix(path, prefix) {
		rest := strings.TrimPrefix(path, prefix)
		return filepath.Join(to, rest), true
	}
	return path, false
}

func absClean(path string) string {
	if path == "" {
		return ""
	}
	if abs, err := filepath.Abs(path); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(path)
}

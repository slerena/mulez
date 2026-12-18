// Package fileman provides confined file operations inside MuleZ's download
// directory. It is intentionally small: list, mkdir, move/rename, delete and
// open for authenticated download.
package fileman

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Entry is one directory entry as exposed by the web API.
type Entry struct {
	Name    string    `json:"name"`
	Path    string    `json:"path"`
	IsDir   bool      `json:"is_dir"`
	Size    int64     `json:"size,omitempty"`
	ModTime time.Time `json:"mod_time,omitempty"`
	Part    bool      `json:"part,omitempty"`
}

// Manager confines all operations to Root.
type Manager struct {
	Root string
}

func New(root string) (*Manager, error) {
	if strings.TrimSpace(root) == "" {
		return nil, errors.New("fileman: empty root")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if fi, err := os.Stat(abs); err != nil {
		return nil, err
	} else if !fi.IsDir() {
		return nil, fmt.Errorf("fileman: %s is not a directory", abs)
	}
	return &Manager{Root: abs}, nil
}

// List returns the entries of rel, sorted directories first.
func (m *Manager) List(rel string) (string, []Entry, error) {
	full, clean, err := m.resolve(rel)
	if err != nil {
		return "", nil, err
	}
	items, err := os.ReadDir(full)
	if err != nil {
		return "", nil, err
	}
	out := make([]Entry, 0, len(items))
	for _, item := range items {
		if item.Type()&os.ModeSymlink != 0 {
			continue
		}
		info, err := item.Info()
		if err != nil {
			continue
		}
		path := filepath.ToSlash(filepath.Join(clean, item.Name()))
		path = strings.TrimPrefix(path, "./")
		out = append(out, Entry{
			Name: item.Name(), Path: path, IsDir: item.IsDir(),
			Size: info.Size(), ModTime: info.ModTime(),
			Part: strings.HasSuffix(strings.ToLower(item.Name()), ".part"),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return clean, out, nil
}

// Mkdir creates a directory (parents are allowed) inside the root.
func (m *Manager) Mkdir(rel string) error {
	full, clean, err := m.resolveForCreate(rel)
	if err != nil {
		return err
	}
	if clean == "" {
		return errors.New("fileman: invalid directory")
	}
	return os.MkdirAll(full, 0o755)
}

// Move renames or moves a file/directory. If to is an existing directory, the
// source is moved inside it.
func (m *Manager) Move(from, to string) error {
	src, _, err := m.resolve(from)
	if err != nil {
		return err
	}
	if err := m.rejectRoot(src); err != nil {
		return err
	}
	dst, cleanTo, err := m.resolveForCreate(to)
	if err != nil {
		return err
	}
	if cleanTo == "" {
		return errors.New("fileman: invalid destination")
	}
	if info, err := os.Stat(dst); err == nil && info.IsDir() {
		dst = filepath.Join(dst, filepath.Base(src))
	}
	if err := m.rejectRoot(dst); err != nil {
		return err
	}
	if err := within(m.Root, dst); err != nil {
		return err
	}
	if src == dst {
		return nil
	}
	rel, err := filepath.Rel(src, dst)
	if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return errors.New("fileman: cannot move a directory inside itself")
	}
	if _, err := os.Lstat(dst); err == nil {
		return errors.New("fileman: destination already exists")
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.Rename(src, dst)
}

// Delete removes a file or directory recursively. The root is protected.
func (m *Manager) Delete(rel string) error {
	full, _, err := m.resolve(rel)
	if err != nil {
		return err
	}
	if err := m.rejectRoot(full); err != nil {
		return err
	}
	info, err := os.Lstat(full)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return os.RemoveAll(full)
	}
	return os.Remove(full)
}

// Resolve returns the absolute path and the clean slash-relative path for rel,
// rejecting escapes and symlinks outside the download root.
func (m *Manager) Resolve(rel string) (string, string, error) {
	full, clean, err := m.resolve(rel)
	if err != nil {
		return "", "", err
	}
	return full, clean, nil
}

// OpenFile resolves a file for authenticated download.
func (m *Manager) OpenFile(rel string) (*os.File, os.FileInfo, string, error) {
	full, _, err := m.resolve(rel)
	if err != nil {
		return nil, nil, "", err
	}
	info, err := os.Stat(full)
	if err != nil {
		return nil, nil, "", err
	}
	if info.IsDir() {
		return nil, nil, "", errors.New("fileman: is a directory")
	}
	f, err := os.Open(full)
	if err != nil {
		return nil, nil, "", err
	}
	return f, info, info.Name(), nil
}

// resolve returns the absolute path and the clean slash-relative path.
func (m *Manager) resolve(rel string) (string, string, error) {
	clean, err := cleanRel(rel)
	if err != nil {
		return "", "", err
	}
	full := m.Root
	if clean != "" {
		full = filepath.Join(m.Root, filepath.FromSlash(clean))
	}
	if err := within(m.Root, full); err != nil {
		return "", "", err
	}
	// Reject symlinks in any existing component, not just the final entry.
	if err := checkNoSymlinks(m.Root, full); err != nil {
		return "", "", err
	}
	return full, clean, nil
}

func (m *Manager) resolveForCreate(rel string) (string, string, error) {
	clean, err := cleanRel(rel)
	if err != nil {
		return "", "", err
	}
	full := m.Root
	if clean != "" {
		full = filepath.Join(m.Root, filepath.FromSlash(clean))
	}
	if err := within(m.Root, full); err != nil {
		return "", "", err
	}
	if err := checkNoSymlinks(m.Root, full); err != nil {
		return "", "", err
	}
	return full, clean, nil
}

func (m *Manager) rejectRoot(path string) error {
	if filepath.Clean(path) == filepath.Clean(m.Root) {
		return errors.New("fileman: cannot modify download root")
	}
	return nil
}

func cleanRel(rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	rel = strings.ReplaceAll(rel, "\\", "/")
	rel = strings.TrimPrefix(rel, "/")
	if rel == "" || rel == "." {
		return "", nil
	}
	clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(rel)))
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", errors.New("fileman: path escapes download directory")
	}
	for _, part := range strings.Split(clean, "/") {
		if part == "" || part == "." || part == ".." {
			return "", errors.New("fileman: invalid path")
		}
	}
	return clean, nil
}

func within(root, path string) error {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	pathAbs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(rootAbs, pathAbs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return errors.New("fileman: path escapes download directory")
	}
	return nil
}

func checkNoSymlinks(root, target string) error {
	root = filepath.Clean(root)
	target = filepath.Clean(target)
	if target == root {
		return nil
	}
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return err
	}
	cur := root
	for _, part := range strings.Split(rel, string(os.PathSeparator)) {
		if part == "" || part == "." {
			continue
		}
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("fileman: symlinks are not allowed")
		}
	}
	return nil
}

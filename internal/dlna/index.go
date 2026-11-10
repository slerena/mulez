package dlna

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type mediaNode struct {
	id       string
	parentID string
	name     string
	path     string
	rel      string
	isDir    bool
	size     int64
	modTime  time.Time
	mime     string
	class    string
	children []*mediaNode
}

type mediaIndex struct {
	root    *mediaNode
	nodes   map[string]*mediaNode
	files   int
	folders int
}

var mediaTypes = map[string]string{
	".mp4":  "video/mp4",
	".m4v":  "video/x-m4v",
	".mkv":  "video/x-matroska",
	".avi":  "video/x-msvideo",
	".mov":  "video/quicktime",
	".webm": "video/webm",
	".mpg":  "video/mpeg",
	".mpeg": "video/mpeg",
	".ts":   "video/mp2t",
	".m2ts": "video/mp2t",
	".wmv":  "video/x-ms-wmv",
	".flv":  "video/x-flv",
	".mp3":  "audio/mpeg",
	".flac": "audio/flac",
	".m4a":  "audio/mp4",
	".aac":  "audio/aac",
	".ogg":  "audio/ogg",
	".opus": "audio/ogg",
	".wav":  "audio/wav",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".png":  "image/png",
	".gif":  "image/gif",
	".webp": "image/webp",
}

func scanMedia(root string) (*mediaIndex, error) {
	idx := &mediaIndex{
		root: &mediaNode{
			id: "0", parentID: "-1", name: "MuleZ", path: root, isDir: true,
			class: "object.container.storageFolder",
		},
		nodes: make(map[string]*mediaNode),
	}
	idx.nodes["0"] = idx.root
	dirs := map[string]*mediaNode{".": idx.root}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil // ignore unreadable entries, keep the rest of the library
		}
		if path == root {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
			return nil
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			n := &mediaNode{
				id: idFor(rel, true), name: d.Name(), path: path, rel: rel,
				isDir: true, class: "object.container.storageFolder",
			}
			parentRel := filepath.Dir(rel)
			if parentRel == "." {
				parentRel = "."
			}
			parent := dirs[parentRel]
			if parent == nil {
				parent = idx.root
			}
			n.parentID = parent.id
			parent.children = append(parent.children, n)
			idx.nodes[n.id] = n
			dirs[rel] = n
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		mime, ok := mediaTypes[ext]
		if !ok || strings.HasSuffix(strings.ToLower(d.Name()), ".part") {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() == 0 {
			return nil
		}
		parentRel := filepath.Dir(rel)
		parent := dirs[parentRel]
		if parent == nil {
			parent = idx.root
		}
		n := &mediaNode{
			id: idFor(rel, false), parentID: parent.id, name: d.Name(), path: path, rel: rel,
			size: info.Size(), modTime: info.ModTime(), mime: mime, class: classForMime(mime),
		}
		parent.children = append(parent.children, n)
		idx.nodes[n.id] = n
		return nil
	})
	if err != nil {
		return nil, err
	}
	idx.prune(idx.root)
	idx.count(idx.root)
	return idx, nil
}

func (idx *mediaIndex) prune(n *mediaNode) bool {
	if !n.isDir {
		return true
	}
	kept := n.children[:0]
	for _, child := range n.children {
		if idx.prune(child) {
			kept = append(kept, child)
		}
	}
	n.children = kept
	sortNodes(n.children)
	return n == idx.root || len(n.children) > 0
}

func (idx *mediaIndex) count(n *mediaNode) {
	if n.isDir {
		if n != idx.root {
			idx.folders++
		}
		for _, child := range n.children {
			idx.count(child)
		}
		return
	}
	idx.files++
}

func classForMime(mime string) string {
	switch {
	case strings.HasPrefix(mime, "video/"):
		return "object.item.videoItem"
	case strings.HasPrefix(mime, "audio/"):
		return "object.item.audioItem"
	case strings.HasPrefix(mime, "image/"):
		return "object.item.imageItem"
	default:
		return "object.item"
	}
}

func (idx *mediaIndex) describe() string {
	if idx == nil {
		return "no index"
	}
	return fmt.Sprintf("%d files, %d folders", idx.files, idx.folders)
}

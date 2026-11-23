package fileman

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// TypeUsage is the aggregate size/count for a content category.
type TypeUsage struct {
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
	Files int    `json:"files"`
}

// TreeNode is a directory in the overview tree.
type TreeNode struct {
	Name     string     `json:"name"`
	Path     string     `json:"path"`
	Size     int64      `json:"size"`
	Files    int        `json:"files"`
	Folders  int        `json:"folders"`
	Children []TreeNode `json:"children,omitempty"`
}

// DiskUsage is the free/total space of the filesystem that holds the library.
type DiskUsage struct {
	Total       int64   `json:"total"`
	Free        int64   `json:"free"`
	Available   int64   `json:"available"`
	Used        int64   `json:"used"`
	UsedPercent float64 `json:"used_percent"`
}

// Overview is the file-manager dashboard.
type Overview struct {
	Used    int64       `json:"used"`
	Files   int         `json:"files"`
	Folders int         `json:"folders"`
	Types   []TypeUsage `json:"types"`
	Tree    []TreeNode  `json:"tree"`
	Disk    DiskUsage   `json:"disk"`
}

var categories = []string{"Vídeo", "Audio", "Imágenes", "Documentos", "Otros"}

func categoryFor(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".mp4", ".m4v", ".mkv", ".avi", ".mov", ".webm", ".mpg", ".mpeg", ".ts", ".m2ts", ".wmv", ".flv":
		return "Vídeo"
	case ".mp3", ".flac", ".m4a", ".aac", ".ogg", ".opus", ".wav":
		return "Audio"
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp", ".svg":
		return "Imágenes"
	case ".pdf", ".epub", ".mobi", ".txt", ".srt", ".sub", ".ass", ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx", ".json", ".md", ".nfo":
		return "Documentos"
	default:
		return "Otros"
	}
}

// Overview walks the root and returns dashboard data plus the directory tree.
func (m *Manager) Overview() (Overview, error) {
	out := Overview{Types: make([]TypeUsage, len(categories))}
	for i, name := range categories {
		out.Types[i].Name = name
	}
	var walk func(rel string) (TreeNode, int64, int, int, error)
	walk = func(rel string) (TreeNode, int64, int, int, error) {
		full, clean, err := m.resolve(rel)
		if err != nil {
			return TreeNode{}, 0, 0, 0, err
		}
		node := TreeNode{Name: filepath.Base(clean), Path: clean}
		if clean != "" {
			node.Name = filepath.Base(clean)
		} else {
			node.Name = "downloads"
		}
		items, err := os.ReadDir(full)
		if err != nil {
			return node, 0, 0, 0, err
		}
		for _, item := range items {
			if item.Type()&os.ModeSymlink != 0 {
				continue
			}
			info, err := item.Info()
			if err != nil {
				continue
			}
			childPath := strings.TrimPrefix(filepath.ToSlash(filepath.Join(clean, item.Name())), "./")
			if item.IsDir() {
				child, size, files, folders, err := walk(childPath)
				if err != nil {
					continue
				}
				child.Name = item.Name()
				child.Path = childPath
				node.Children = append(node.Children, child)
				node.Size += size
				node.Files += files
				node.Folders += folders + 1
				out.Folders++
				continue
			}
			node.Size += info.Size()
			node.Files++
			out.Files++
			out.Used += info.Size()
			cat := categoryFor(item.Name())
			for i := range out.Types {
				if out.Types[i].Name == cat {
					out.Types[i].Bytes += info.Size()
					out.Types[i].Files++
					break
				}
			}
		}
		sort.Slice(node.Children, func(i, j int) bool {
			return strings.ToLower(node.Children[i].Name) < strings.ToLower(node.Children[j].Name)
		})
		return node, node.Size, node.Files, node.Folders, nil
	}
	root, _, _, _, err := walk("")
	if err != nil {
		return out, err
	}
	out.Tree = root.Children
	out.Disk = diskUsage(m.Root)
	return out, nil
}

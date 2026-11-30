package tsapi

import (
	iofs "io/fs"
	"slices"
	"time"

	"github.com/microsoft/typescript-go/internal/tspath"
	"github.com/microsoft/typescript-go/internal/vfs"
	"github.com/microsoft/typescript-go/internal/vfs/wrapvfs"
)

// newOverlayFS returns a file system in which files, by absolute path,
// have the given contents; their folders exist and list them.
func newOverlayFS(fs vfs.FS, files map[string]string) vfs.FS {
	overlay := map[string]string{}
	dirs := map[string][]string{}
	for name, text := range files {
		name = tspath.NormalizePath(name)
		overlay[name] = text
		for dir := tspath.GetDirectoryPath(name); ; dir = tspath.GetDirectoryPath(dir) {
			base := tspath.GetBaseFileName(name)
			if !slices.Contains(dirs[dir], base) {
				dirs[dir] = append(dirs[dir], base)
			}
			name = dir
			if parent := tspath.GetDirectoryPath(dir); parent == dir {
				break
			}
		}
	}
	isOverlayDir := func(path string) bool {
		_, ok := dirs[tspath.NormalizePath(path)]
		return ok
	}
	return wrapvfs.Wrap(fs, wrapvfs.Replacements{
		FileExists: func(path string) bool {
			if _, ok := overlay[tspath.NormalizePath(path)]; ok {
				return true
			}
			return fs.FileExists(path)
		},
		ReadFile: func(path string) (string, bool) {
			if text, ok := overlay[tspath.NormalizePath(path)]; ok {
				return text, true
			}
			return fs.ReadFile(path)
		},
		DirectoryExists: func(path string) bool {
			return isOverlayDir(path) || fs.DirectoryExists(path)
		},
		GetAccessibleEntries: func(path string) vfs.Entries {
			entries := fs.GetAccessibleEntries(path)
			names, ok := dirs[tspath.NormalizePath(path)]
			if !ok {
				return entries
			}
			entries.Files = slices.Clone(entries.Files)
			entries.Directories = slices.Clone(entries.Directories)
			for _, name := range names {
				full := tspath.CombinePaths(tspath.NormalizePath(path), name)
				if _, isFile := overlay[full]; isFile {
					if !slices.Contains(entries.Files, name) {
						entries.Files = append(entries.Files, name)
					}
				} else if !slices.Contains(entries.Directories, name) {
					entries.Directories = append(entries.Directories, name)
				}
			}
			slices.Sort(entries.Files)
			slices.Sort(entries.Directories)
			return entries
		},
		Stat: func(path string) vfs.FileInfo {
			if text, ok := overlay[tspath.NormalizePath(path)]; ok {
				return overlayFileInfo{name: tspath.GetBaseFileName(path), size: int64(len(text))}
			}
			return fs.Stat(path)
		},
		Realpath: func(path string) string {
			normalized := tspath.NormalizePath(path)
			if _, ok := overlay[normalized]; ok {
				return normalized
			}
			if isOverlayDir(normalized) && !fs.DirectoryExists(normalized) {
				return normalized
			}
			return fs.Realpath(path)
		},
	})
}

type overlayFileInfo struct {
	name string
	size int64
}

func (i overlayFileInfo) Name() string        { return i.name }
func (i overlayFileInfo) Size() int64         { return i.size }
func (i overlayFileInfo) Mode() iofs.FileMode { return 0o644 }
func (i overlayFileInfo) ModTime() time.Time  { return time.Time{} }
func (i overlayFileInfo) IsDir() bool         { return false }
func (i overlayFileInfo) Sys() any            { return nil }

// newLibFS returns a file system that reads the files of *files, by path,
// from the map and the other files from fs. The map is read on each call,
// so it can be set after the file system is made, before the program
// reads its lib files.
func newLibFS(fs vfs.FS, files *map[string]string) vfs.FS {
	return wrapvfs.Wrap(fs, wrapvfs.Replacements{
		FileExists: func(path string) bool {
			if _, ok := (*files)[path]; ok {
				return true
			}
			return fs.FileExists(path)
		},
		ReadFile: func(path string) (string, bool) {
			if text, ok := (*files)[path]; ok {
				return text, true
			}
			return fs.ReadFile(path)
		},
		Stat: func(path string) vfs.FileInfo {
			if text, ok := (*files)[path]; ok {
				return overlayFileInfo{name: tspath.GetBaseFileName(path), size: int64(len(text))}
			}
			return fs.Stat(path)
		},
	})
}

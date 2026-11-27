//go:build !windows && !linux

package fsys

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// This file is the file system as the systems without files of their own
// here have it, with the standard library alone: enough for the program
// to build and run there. A port gives a system files of its own where it
// pays to, as list_windows.go and list_linux.go read a directory in one
// pass.

// List reads a directory whole, unsorted.
func List(ctx context.Context, path string) (*Listing, error) {
	start := time.Now()
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, &PathError{Op: "read", Path: path, Err: err}
	}
	l := &Listing{Path: path, Entries: make([]Entry, 0, len(entries))}
	for _, d := range entries {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		info, err := d.Info()
		if err != nil {
			continue
		}
		l.Entries = append(l.Entries, entryOf(d.Name(), info))
	}
	l.Took = time.Since(start)
	return l, nil
}

func entryOf(name string, info os.FileInfo) Entry {
	e := Entry{Name: name, ModTime: info.ModTime().UnixNano(), Created: info.ModTime().UnixNano()}
	mode := info.Mode()
	if mode&os.ModeSymlink != 0 {
		e.Attr |= AttrLink
	}
	if mode.IsDir() {
		e.Attr |= AttrDir
	} else {
		e.Size = info.Size()
	}
	if strings.HasPrefix(name, ".") {
		e.Attr |= AttrHidden
	}
	if mode.Perm()&0o200 == 0 {
		e.Attr |= AttrReadOnly
	}
	return e
}

// Stat describes one entry by its path.
func Stat(path string) (Entry, error) {
	info, err := os.Stat(path)
	if err != nil {
		return Entry{}, &PathError{Op: "stat", Path: path, Err: err}
	}
	return entryOf(Base(path), info), nil
}

// Volumes lists the places files are kept under roots of their own: the
// root alone, until a port lists the volumes mounted.
func Volumes() []Volume {
	return []Volume{{Root: "/", Name: "/", Label: "Computer", Ready: true}}
}

// Places lists the user's folders a sidebar shows, those that exist.
func Places() []Place {
	home := Home()
	out := []Place{{Kind: PlaceHome, Name: Base(home), Path: home}}
	for _, p := range []struct {
		kind PlaceKind
		name string
	}{
		{PlaceDesktop, "Desktop"}, {PlaceDownloads, "Downloads"}, {PlaceDocuments, "Documents"},
		{PlacePictures, "Pictures"}, {PlaceMusic, "Music"}, {PlaceVideos, "Movies"}, {PlaceVideos, "Videos"},
	} {
		path := filepath.Join(home, p.name)
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			out = append(out, Place{Kind: p.kind, Name: p.name, Path: path})
		}
	}
	return out
}

// KnownFolder is the path of a folder by a name the system's file
// manager gives it; other systems have no such names.
func KnownFolder(name string) (string, bool) { return "", false }

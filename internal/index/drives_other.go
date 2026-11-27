//go:build !windows && !linux

package index

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

// The systems the package has no files of their own for have no drives
// to list here yet: folders are indexed as they are searched.

const staleAfter = 6 * time.Hour

func localDrives() []DriveInfo { return nil }

func driveInfo(root string) (DriveInfo, bool) {
	if _, err := os.Stat(root); err != nil {
		return DriveInfo{}, false
	}
	return DriveInfo{Root: root}, true
}

func readDrive(ctx context.Context, info DriveInfo, seen *atomic.Int64, sc *Scratch, rules *Rules) ([]*Scan, uint64, bool, error) {
	scans, rootID, err := Walk(ctx, info.Root, WalkOptions{Progress: seen, Scratch: sc, Skip: skipOf(info.Root, rules)})
	return scans, rootID, false, err
}

func openWatcher(string, func(string) bool) (pathWatcher, error) {
	return nil, errors.ErrUnsupported
}

func presentRoots() []string { return nil }

func holder(string) (string, bool) { return "", false }

func realPath(path string) (string, bool) { return path, true }

func unread() func(string) bool { return nil }

// statPath is a file as it is now, by its path.
func statPath(path string) (Change, bool) {
	info, err := os.Lstat(path)
	if err != nil {
		return Change{}, false
	}
	c := Change{Name: info.Name()}
	c.Modified = uint32(max(info.ModTime().Unix(), 0))
	if info.IsDir() {
		c.Flags |= FlagDir
	} else {
		c.Size = uint64(info.Size())
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		c.Flags |= FlagLink
	}
	if strings.HasPrefix(c.Name, ".") {
		c.Flags |= FlagHidden
	}
	return c, true
}

// Walk reads the folders under a root.
func Walk(ctx context.Context, root string, opts WalkOptions) ([]*Scan, uint64, error) {
	const rootID = 1
	s := NewScan(opts.Scratch)
	ids := map[string]uint64{filepath.Clean(root): rootID}
	next := uint64(rootID)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || filepath.Clean(path) == filepath.Clean(root) {
			return nil
		}
		next++
		e := Entry{ID: next, Parent: ids[filepath.Dir(path)]}
		if info, err := d.Info(); err == nil {
			e.Modified = uint32(max(info.ModTime().Unix(), 0))
			if !d.IsDir() {
				e.Size = uint64(info.Size())
			}
		}
		if strings.HasPrefix(d.Name(), ".") {
			e.Flags |= FlagHidden
		}
		skip := false
		if d.IsDir() {
			e.Flags |= FlagDir
			ids[path] = next
			skip = opts.Skip != nil && opts.Skip(path)
		}
		s.AddString(e, d.Name())
		if opts.Progress != nil {
			opts.Progress.Add(1)
		}
		if skip {
			return fs.SkipDir
		}
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	return []*Scan{s}, rootID, nil
}

//go:build !windows

package index

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
)

// The systems other than Windows keep no journal of a volume's changes a
// program may read, and have no table of files to read in one piece:
// drives are read folder by folder, and followed by what the system
// tells of the folders listened to.

func openFollower(string) (follower, error) { return nil, errors.ErrUnsupported }

type ejectGuard struct{}

func watchEject(string, func()) *ejectGuard { return nil }

func (*ejectGuard) Close() {}

// HasTables tells whether drives have file tables the program can read
// with an administrator's rights: only where it is Windows.
const HasTables = false

// CanReadTables reports whether the program may read drives' file tables.
func CanReadTables() bool { return false }

// Helper is the part of the program that reads file tables.
func Helper(string, []string) int { return 2 }

// Elevate asks for an administrator's rights to read file tables.
func (m *Manager) Elevate(string) error { return errors.ErrUnsupported }

// ErrDeclined is returned when the user said no to the system's prompt.
var ErrDeclined = errors.New("index: declined")

// ScanVolume reads a volume's file table.
func ScanVolume(context.Context, string, *atomic.Int64, *Scratch) ([]*Scan, uint64, error) {
	return nil, 0, errors.ErrUnsupported
}

// DefaultDir is where the indexes are kept.
func DefaultDir() string {
	if dir := os.Getenv("MYFILES_CACHE_DIR"); dir != "" {
		return filepath.Join(dir, "index")
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(base, "MyFiles", "index")
}

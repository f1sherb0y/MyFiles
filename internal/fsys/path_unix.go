//go:build !windows

package fsys

import (
	"os"
	"path/filepath"
	"strings"
)

// This file is paths as every system but Windows has them: one root, a
// slash between names, and names that differ when their letters' case
// does.

const pathSep = '/'

// SameName reports whether two names, or paths, are the same to the file
// system.
func SameName(a, b string) bool { return a == b }

// Clean makes a path the one form the app keeps, and returns false for
// what is no absolute path.
func Clean(path string) (string, bool) {
	path = strings.TrimSpace(path)
	if !strings.HasPrefix(path, "/") {
		return "", false
	}
	return filepath.Clean(path), true
}

// Split is the components of a clean path, the root first.
func Split(path string) []Part {
	if !strings.HasPrefix(path, "/") {
		return nil
	}
	parts := []Part{{Name: "/", Path: "/"}}
	at := 0
	for _, name := range strings.Split(strings.Trim(path, "/"), "/") {
		if name == "" {
			continue
		}
		at += 1 + len(name)
		parts = append(parts, Part{Name: name, Path: path[:at]})
	}
	return parts
}

// LongPath is path as the system takes paths of any length.
func LongPath(path string) string { return path }

// keyer makes sort keys.
type keyer struct{ buf []byte }

// key is a key that sorts a name in natural order, without case.
func (k *keyer) key(name string) string {
	k.buf = naturalKey(k.buf[:0], name)
	return string(k.buf)
}

// Home is the user's own folder.
func Home() string {
	if home, err := os.UserHomeDir(); err == nil {
		return home
	}
	return "/"
}

// ExpandEnv replaces $NAME in a path with the environment's values.
func ExpandEnv(s string) string { return os.ExpandEnv(s) }

// Fold is a name, or a path, in the one form that those the file system
// takes for the same share: what a map of paths is keyed by. Here every
// name is its own.
func Fold(s string) string { return s }

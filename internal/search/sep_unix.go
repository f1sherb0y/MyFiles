//go:build !windows

package search

import (
	"os"
	"strings"
)

// How a query names folders on this system: with slashes, from the one
// root. There are no drives to ask for, and a backslash is only ever the
// escape of a space.
const (
	// Sep is the separator of paths.
	Sep = '/'
	// drives tells that a term as "d:" asks for a drive.
	drives = false
)

// pathSeps is a query with its separators as the system writes them.
func pathSeps(q string) string {
	if q == "~" || strings.HasPrefix(q, "~/") {
		// The user's folder, as a shell writes it.
		if home, err := os.UserHomeDir(); err == nil {
			return home + q[1:]
		}
	}
	return q
}

// namesPath reports whether a query names folders: one with a separator,
// which no name has.
func namesPath(q string) bool { return strings.Contains(q, "/") }

// exactPath is a path as typed when it says where it starts, as one that
// starts at the root does, in the form it is looked up by, without the
// separators that end it; "" for a path that may be anywhere.
func exactPath(path string, drive rune) string {
	if !strings.HasPrefix(path, "/") {
		return ""
	}
	exact := path
	for len(exact) > 1 && strings.HasSuffix(exact, "/") {
		exact = exact[:len(exact)-1]
	}
	return exact
}

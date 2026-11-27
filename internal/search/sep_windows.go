package search

import "strings"

// How a query names folders on this system: with backslashes, a slash
// being read as one, and drives by their letters.
const (
	// Sep is the separator of paths.
	Sep = '\\'
	// drives tells that a term as "d:" asks for a drive.
	drives = true
)

// pathSeps is a query with its separators as the system writes them.
func pathSeps(q string) string { return strings.ReplaceAll(q, "/", `\`) }

// namesPath reports whether a query names folders: one with a separator
// that is not the escape of a space.
func namesPath(q string) bool { return strings.Contains(q, `\`) && !strings.Contains(q, `\ `) }

// exactPath is a path as typed when it says where it starts, as one that
// starts at a drive does, in the form it is looked up by, without the
// separators that end it; "" for a path that may be anywhere.
func exactPath(path string, drive rune) string {
	if drive == 0 {
		return ""
	}
	exact := strings.ToLower(path)
	for len(exact) > 3 && strings.HasSuffix(exact, `\`) {
		exact = exact[:len(exact)-1]
	}
	return exact
}

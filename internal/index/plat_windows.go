package index

import (
	"strings"
	"time"
)

// How this system writes paths, and tells names apart: a backslash
// between names, drives by their letters, and names that are the same
// whatever the case of their letters.
const (
	sep  = '\\'
	seps = `\`
)

// staleAfter is how old an index nothing keeps up to date may be before
// its drive is read again: reading such a drive may take minutes.
const staleAfter = 6 * time.Hour

// sameName reports whether a name of the index is a name asked for.
func sameName(a []byte, b string) bool { return equalFold(a, b) }

// samePath reports whether two names, or paths, are the same.
func samePath(a, b string) bool { return strings.EqualFold(a, b) }

// foldPath is a path as it is told from others, and lowerPath the same
// in lower case, as the names of the indexes' files are made of it.
func foldPath(s string) string  { return strings.ToUpper(s) }
func lowerPath(s string) string { return strings.ToLower(s) }

// The rules of a first run that name the system's own folders.
func systemRules(low func(string) Rule) []Rule {
	return []Rule{
		low(`%SystemDrive%\Windows.old`),
		low(`%SystemDrive%\$WINDOWS.~BT`),
		low(`%SystemDrive%\$Windows.~WS`),
		low(`%ProgramData%`),
		low(`%SystemRoot%`),
		low(`%USERPROFILE%\AppData`),
		low(`%ProgramW6432%`),
		low(`%ProgramFiles(x86)%`),
	}
}

// rulePath reads a rule that names a folder by its path, or reports that
// it names none: a path that starts at a drive or a share, or with a
// variable of the environment.
func rulePath(p string, expand func(string) string) (path string, full, ok bool) {
	switch {
	case len(p) >= 2 && p[1] == ':' && (p[0]|0x20 >= 'a' && p[0]|0x20 <= 'z'):
	case strings.HasPrefix(p, `\\`), strings.HasPrefix(p, "%"):
	default:
		return "", false, false
	}
	if expand != nil {
		p = expand(p)
	}
	// A variable that is not set names no folder.
	return p, true, !strings.Contains(p, "%")
}

// ruleSeps is a rule with the separators of paths as this system writes
// them.
func ruleSeps(p string) string { return strings.ReplaceAll(p, "/", `\`) }

// ruleExpression reports whether a rule between slashes is a regular
// expression: here every one is, as no path starts with a slash.
func ruleExpression(body string) bool { return true }

// holder is where the file system holding a path is mounted, for the
// systems that mount one inside another, and whether it is known: here
// a path is on the drive it names.
func holder(path string) (root string, ok bool) { return "", false }

// realPath is a path as the volume holding it names it, where the path
// reaches the volume by another way: here there is none.
func realPath(path string) (string, bool) { return path, true }

// unread is what tells the folders the program leaves unread by itself:
// here none.
func unread() func(string) bool { return nil }

// presentRoots are the roots of the drives there are now.
func presentRoots() []string {
	mask := drivesPresent()
	var out []string
	for i := range 26 {
		if mask&(1<<i) != 0 {
			out = append(out, string(rune('A'+i))+`:\`)
		}
	}
	return out
}

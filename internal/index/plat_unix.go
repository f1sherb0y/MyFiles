//go:build !windows

package index

import (
	"os"
	"strings"
)

// How this system writes paths, and tells names apart: a slash between
// names, one root, and names that differ when the case of their letters
// does.
const (
	sep  = '/'
	seps = "/"
)

// sameName reports whether a name of the index is a name asked for.
func sameName(a []byte, b string) bool { return string(a) == b }

// samePath reports whether two names, or paths, are the same.
func samePath(a, b string) bool { return a == b }

// foldPath is a path as it is told from others, and lowerPath the same
// as the names of the indexes' files are made of it: as it is.
func foldPath(s string) string  { return s }
func lowerPath(s string) string { return s }

// The rules of a first run that name the system's own folders, and what
// programs keep for themselves: those that hold nothing of the user's and
// much of everything else are not read at all, the rest come after the
// user's files.
func systemRules(low func(string) Rule) []Rule {
	skip := func(p string) Rule { return Rule{Pattern: p, Effect: Skip} }
	return []Rule{
		// What is made anew whenever it is wanted.
		skip("/tmp"), skip("/var/tmp"), skip("/var/cache"), skip("~/.cache"),
		// The layers and volumes of containers, and the stores packages
		// are unpacked from.
		skip("/var/lib/docker"), skip("/var/lib/containerd"), skip("/var/lib/containers"),
		skip("~/.local/share/containers"), skip("/var/lib/snapd"),
		skip("/var/lib/flatpak/repo"), skip("~/.local/share/flatpak/repo"),
		low("/usr"), low("/var"), low("/opt"), low("/etc"), low("/boot"), low("/srv"), low("/root"),
		low("/snap"), low("/nix"),
		low("~/snap"), low("~/go/pkg"),
		low("__pycache__"), low("site-packages"),
	}
}

// rulePath reads a rule that names a folder by its path, or reports that
// it names none: a path that starts at the root, at the user's folder as
// "~", or with a variable of the environment as "$HOME".
func rulePath(p string, expand func(string) string) (path string, full, ok bool) {
	switch {
	case p == "~" || strings.HasPrefix(p, "~/"):
		home, err := os.UserHomeDir()
		if err != nil {
			return "", true, false
		}
		p = home + p[1:]
	case strings.HasPrefix(p, "$"):
		if expand == nil {
			expand = os.ExpandEnv
		}
		p = expand(p)
		// A variable that is not set names no folder.
		if !strings.HasPrefix(p, "/") {
			return "", true, false
		}
	case strings.HasPrefix(p, "/"):
	default:
		return "", false, false
	}
	return p, true, true
}

// ruleSeps is a rule with the separators of paths as this system writes
// them: as they are, a backslash being part of a name.
func ruleSeps(p string) string { return p }

// ruleExpression reports whether a rule between slashes is a regular
// expression rather than the path of a folder, which starts and may end
// with a slash too: one that says so with a character no path is likely
// to have, as the "^" of /^\./ or a class of characters. A name alone
// between slashes, as /cache/, is the folder: *cache* covers the names
// that have it in them.
func ruleExpression(body string) bool {
	return strings.ContainsAny(body, `^$\*+?()[]{}|`)
}

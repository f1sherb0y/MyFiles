package shell

import (
	"bytes"
	"strings"
)

// The desktops' file managers put a second form of the files on the
// clipboard that says whether they were cut: GNOME's, which GTK's file
// managers and most others read, is the word "cut" or "copy" and then the
// files' URLs, a line each; KDE's is a "1" beside the URLs for a cut.
const (
	gnomeCopied = "x-special/gnome-copied-files"
	kdeCut      = "application/x-kde-cutselection"
)

func cutMarks(paths []string, cut bool) []Mark {
	lines := make([]string, 0, len(paths)+1)
	if cut {
		lines = append(lines, "cut")
	} else {
		lines = append(lines, "copy")
	}
	for _, p := range paths {
		lines = append(lines, uriOfPath(p))
	}
	marks := []Mark{{gnomeCopied, []byte(strings.Join(lines, "\n"))}}
	if cut {
		marks = append(marks, Mark{kdeCut, []byte("1")})
	}
	return marks
}

func cutFormats() []string { return []string{gnomeCopied, kdeCut} }

func wasCut(read func(string) []byte) bool {
	if data := read(gnomeCopied); len(data) > 0 {
		first, _, _ := bytes.Cut(data, []byte("\n"))
		return string(bytes.TrimSpace(first)) == "cut"
	}
	return string(bytes.TrimRight(read(kdeCut), "\x00")) == "1"
}

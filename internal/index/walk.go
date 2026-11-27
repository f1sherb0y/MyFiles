package index

import (
	"strings"
	"sync/atomic"
)

// WalkOptions are how a walk reads a tree.
type WalkOptions struct {
	// IDs keeps what the file system calls each file, which the journal
	// of changes names files by. Without it the files are numbered as
	// they are met.
	IDs bool
	// Workers is how many folders are read at once, 0 for as many as
	// suits the machine.
	Workers int
	// Progress, when set, counts the files met so far.
	Progress *atomic.Int64
	// Scratch is where what is found is kept, nil for the program's own
	// memory.
	Scratch *Scratch
	// Skip, when set, is asked of each folder met, by its path: one it
	// reports is noted as a folder and not read. The walks of the file
	// systems that are read folder by folder by their paths ask it.
	Skip func(path string) bool
}

// skipOf is what keeps a walk under a root from reading folders: the
// rules that say so, and what the program leaves unread by itself, unless
// a rule says something of that very folder.
func skipOf(root string, rules *Rules) func(path string) bool {
	builtin := unread()
	if builtin == nil && (rules == nil || len(rules.skipPaths)+len(rules.skipNames)+len(rules.skipDeep) == 0) {
		return nil
	}
	root = strings.TrimRight(root, seps)
	return func(path string) bool {
		rel := strings.TrimLeft(strings.TrimPrefix(path, root), seps)
		return rules.Skips(path, rel, builtin != nil && builtin(path))
	}
}

// numbers gives the files of a file system that does not name them
// numbers of the walk's own, a goroutine a stretch at a time: from 1 on
// with few left out, so that a table finds a file by its number as it
// finds one of NTFS by its record.
type numbers struct {
	from      *atomic.Uint64
	at, until uint64
}

const numbersAtATime = 4096

func (n *numbers) next() uint64 {
	if n.at == n.until {
		n.until = n.from.Add(numbersAtATime)
		n.at = n.until - numbersAtATime
	}
	n.at++
	return n.at
}

// Unread is what keeps a walk under a root from reading folders, as the
// indexes' own walks are kept: for WalkOptions.Skip.
func (rs *Rules) Unread(root string) func(path string) bool { return skipOf(root, rs) }

package index

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"myfiles/internal/search"
)

// realDir is a folder of the test's, by the path it really has.
func realDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	return dir
}

func TestSearchFolderUncovered(t *testing.T) {
	dir := realDir(t)
	os.MkdirAll(filepath.Join(dir, "sub"), 0o755)
	os.WriteFile(filepath.Join(dir, "sub", "needle-file.txt"), nil, 0o644)
	os.WriteFile(filepath.Join(dir, "other.txt"), nil, 0o644)
	m := NewManager(Config{Dir: t.TempDir()})
	defer m.Close()
	req := &Request{Query: search.ParseQuery("needle", search.DefaultOptions(), ':', nil), Scope: dir, Limit: 10}
	if f := m.Search(context.Background(), req); !f.Uncovered {
		t.Fatalf("a manager without drives covers %s: %+v", dir, f)
	}
	f, err := m.SearchFolder(context.Background(), req)
	if err != nil || len(f.Results) != 1 || f.Results[0].Path != filepath.Join(dir, "sub", "needle-file.txt") {
		t.Fatalf("found %+v, %v", f.Results, err)
	}
}

// eventuallyAll waits for a search of a folder to find the paths wanted,
// in whatever order.
func eventuallyAll(t *testing.T, m *Manager, changed chan struct{}, query, scope string, wantPaths ...string) {
	t.Helper()
	sort.Strings(wantPaths)
	deadline := time.After(30 * time.Second)
	var got []string
	for {
		req := &Request{Query: search.ParseQuery(query, search.DefaultOptions(), ':', nil), Scope: scope, Limit: 100}
		f := m.Search(context.Background(), req)
		got = got[:0]
		for _, r := range f.Results {
			got = append(got, r.Path)
		}
		sort.Strings(got)
		if !f.Reading && !f.Uncovered && slices.Equal(got, wantPaths) {
			return
		}
		select {
		case <-changed:
		case <-time.After(100 * time.Millisecond):
		case <-deadline:
			t.Fatalf("%q in %s: found %v, want %v", query, scope, got, wantPaths)
		}
	}
}

// A folder taken into the index, which no journal tells of, is followed
// by what the system tells of its paths: files made, renamed, moved in
// with what they hold, and gone.
func TestFollowFolder(t *testing.T) {
	dir, outside := realDir(t), realDir(t)
	os.MkdirAll(filepath.Join(dir, "sub"), 0o755)
	os.WriteFile(filepath.Join(dir, "sub", "quokka-one.txt"), nil, 0o644)
	changed := make(chan struct{}, 1)
	m := NewManager(Config{Dir: t.TempDir(), Extra: []string{dir}, Changed: func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	}})
	for _, d := range localDrives() {
		m.cfg.Off = append(m.cfg.Off, d.Root)
	}
	m.Start()
	t.Cleanup(m.Close)
	p := func(rel string) string {
		return filepath.Join(dir, filepath.FromSlash(strings.ReplaceAll(rel, `\`, "/")))
	}
	eventuallyAll(t, m, changed, "quokka", dir, p(`sub\quokka-one.txt`))
	live := func() bool {
		for _, d := range m.Drives() {
			if rootKey(d.Root) == rootKey(dir) {
				return d.Live
			}
		}
		return false
	}
	for deadline := time.Now().Add(10 * time.Second); !live(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the folder is not followed: %+v", m.Drives())
		}
	}

	// A file made, and one made in a folder made with it.
	os.WriteFile(p("quokka-two.txt"), []byte("12345"), 0o644)
	os.MkdirAll(p(`new\deeper`), 0o755)
	os.WriteFile(p(`new\deeper\quokka-three.txt`), nil, 0o644)
	eventuallyAll(t, m, changed, "quokka", dir, p("quokka-two.txt"), p(`new\deeper\quokka-three.txt`), p(`sub\quokka-one.txt`))

	// Renamed, and its folder renamed: what the folder holds goes with it.
	os.Rename(p("quokka-two.txt"), p("quokka-2.txt"))
	os.Rename(p("sub"), p("renamed"))
	eventuallyAll(t, m, changed, "quokka", dir, p("quokka-2.txt"), p(`new\deeper\quokka-three.txt`), p(`renamed\quokka-one.txt`))

	// A folder moved in from elsewhere is told of alone: what it holds is
	// read.
	os.MkdirAll(filepath.Join(outside, "arrived", "inner"), 0o755)
	os.WriteFile(filepath.Join(outside, "arrived", "inner", "quokka-four.txt"), nil, 0o644)
	os.WriteFile(filepath.Join(outside, "arrived", "quokka-five.txt"), nil, 0o644)
	if err := os.Rename(filepath.Join(outside, "arrived"), p("arrived")); err != nil {
		t.Fatal(err)
	}
	eventuallyAll(t, m, changed, "quokka-f", dir, p(`arrived\quokka-five.txt`), p(`arrived\inner\quokka-four.txt`))

	// Gone: a file, and a folder with what it held.
	os.Remove(p("quokka-2.txt"))
	os.RemoveAll(p("new"))
	eventuallyAll(t, m, changed, "quokka", dir, p(`arrived\quokka-five.txt`), p(`renamed\quokka-one.txt`), p(`arrived\inner\quokka-four.txt`))

	// What was followed is written when the manager closes, and is there
	// when the next one starts.
	m.Close()
	m2 := NewManager(Config{Dir: m.cfg.Dir, Extra: []string{dir}, Off: m.cfg.Off})
	m2.Start()
	t.Cleanup(m2.Close)
	eventuallyAll(t, m2, nil, "quokka", dir, p(`arrived\quokka-five.txt`), p(`renamed\quokka-one.txt`), p(`arrived\inner\quokka-four.txt`))
	for _, d := range m2.Drives() {
		if rootKey(d.Root) == rootKey(dir) && d.Built.After(time.Now().Add(-time.Hour)) && d.Files != 3 {
			t.Errorf("the index written holds %d files, want 3", d.Files)
		}
	}
}

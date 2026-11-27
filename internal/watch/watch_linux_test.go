package watch

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// seen collects what a watch tells.
type seen struct {
	mu     sync.Mutex
	events []Event
}

func (s *seen) note(e Event) {
	s.mu.Lock()
	s.events = append(s.events, e)
	s.mu.Unlock()
}

// take returns what was told since the last call.
func (s *seen) take() []Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.events
	s.events = nil
	return e
}

// wait waits for an event of a kind, and returns it.
func (s *seen) wait(t *testing.T, what string, kind Kind) Event {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, e := range s.take() {
			if e.Kind == kind {
				return e
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("not told of %s", what)
	return Event{}
}

// none fails when something is told within a while.
func (s *seen) none(t *testing.T, what string) {
	t.Helper()
	time.Sleep(latest + 200*time.Millisecond)
	if e := s.take(); len(e) > 0 {
		t.Fatalf("told of %s: %+v", what, e)
	}
}

// root is a folder of the test's, by its real path.
func root(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if long, err := filepath.EvalSymlinks(dir); err == nil {
		dir = long
	}
	return dir
}

func watch(t *testing.T, h *Hub, path string) (*seen, func()) {
	t.Helper()
	s := &seen{}
	cancel, ok := h.Watch(path, s.note)
	if !ok {
		t.Fatalf("%s is not watched", path)
	}
	// The watch of the drive starts on a goroutine of its own.
	time.Sleep(100 * time.Millisecond)
	return s, cancel
}

func TestWatch(t *testing.T) {
	base := root(t)
	shown := filepath.Join(base, "above", "shown")
	if err := os.MkdirAll(filepath.Join(shown, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	h := New()
	defer h.Close()
	s, cancel := watch(t, h, shown)
	defer cancel()

	// What the folder holds: made, written, renamed, deleted.
	file := filepath.Join(shown, "a.txt")
	steps := []struct {
		what string
		do   func() error
	}{
		{"a file made", func() error { return os.WriteFile(file, []byte("one"), 0o644) }},
		{"a file written", func() error { return os.WriteFile(file, []byte("one two"), 0o644) }},
		{"a file renamed", func() error { return os.Rename(file, filepath.Join(shown, "b.txt")) }},
		{"a file deleted", func() error { return os.Remove(filepath.Join(shown, "b.txt")) }},
		{"a folder made", func() error { return os.Mkdir(filepath.Join(shown, "new"), 0o755) }},
	}
	for _, step := range steps {
		if err := step.do(); err != nil {
			t.Fatal(step.what, err)
		}
		s.wait(t, step.what, Changed)
		s.none(t, "more after "+step.what)
	}

	// Many changes together are told once or twice, not each.
	for i := 0; i < 200; i++ {
		if err := os.WriteFile(filepath.Join(shown, fmt.Sprintf("f%d", i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s.wait(t, "many files made", Changed)
	time.Sleep(latest + 200*time.Millisecond)
	if n := len(s.take()); n > 3 {
		t.Errorf("200 files made were told %d times more", n)
	}

	// What is deeper, or beside, is not the folder's.
	if err := os.WriteFile(filepath.Join(shown, "sub", "deep.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "above", "beside.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(base, "above", "shown2"), 0o755); err != nil {
		t.Fatal(err)
	}
	s.none(t, "changes that are not the folder's")

	// The folder above it can be renamed, which no watch of the folder
	// itself allows, and the watch follows.
	if err := os.Rename(filepath.Join(base, "above"), filepath.Join(base, "Renamed Above")); err != nil {
		t.Fatalf("the folder above a watched one cannot be renamed: %v", err)
	}
	moved := filepath.Join(base, "Renamed Above", "shown")
	if e := s.wait(t, "the rename of the folder above", Moved); e.To != moved {
		t.Fatalf("after the rename the folder is said to be at %q, not %q", e.To, moved)
	}
	if err := os.WriteFile(filepath.Join(moved, "after.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	s.wait(t, "a file made under the new name", Changed)

	// So can the folder itself.
	again := filepath.Join(base, "Renamed Above", "shown again")
	if err := os.Rename(moved, again); err != nil {
		t.Fatal(err)
	}
	if e := s.wait(t, "the rename of the folder", Moved); e.To != again {
		t.Fatalf("after its rename the folder is said to be at %q, not %q", e.To, again)
	}
	s.take()

	// Deleted, with all it holds.
	if err := os.RemoveAll(again); err != nil {
		t.Fatal(err)
	}
	s.wait(t, "the folder deleted", Gone)

	// Nothing is told once cancelled.
	other := filepath.Join(base, "other")
	if err := os.Mkdir(other, 0o755); err != nil {
		t.Fatal(err)
	}
	s2, cancel2 := watch(t, h, other)
	cancel2()
	cancel2()
	if err := os.WriteFile(filepath.Join(other, "x"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	s2.none(t, "a change after the watch was cancelled")
}

// A folder above a watched one that is deleted takes it along.
func TestWatchAboveDeleted(t *testing.T) {
	base := root(t)
	shown := filepath.Join(base, "above", "between", "shown")
	if err := os.MkdirAll(shown, 0o755); err != nil {
		t.Fatal(err)
	}
	h := New()
	defer h.Close()
	s, cancel := watch(t, h, shown)
	defer cancel()
	if err := os.RemoveAll(filepath.Join(base, "above")); err != nil {
		t.Fatal(err)
	}
	s.wait(t, "the folder above deleted", Gone)
}

// A folder reached through a link is watched where it really is.
func TestWatchThroughLink(t *testing.T) {
	base := root(t)
	real := filepath.Join(base, "real", "shown")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(filepath.Join(base, "real"), link); err != nil {
		t.Skipf("no link: %v", err)
	}
	defer os.Remove(link)
	h := New()
	defer h.Close()
	s, cancel := watch(t, h, filepath.Join(link, "shown"))
	defer cancel()
	if err := os.WriteFile(filepath.Join(real, "a.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	s.wait(t, "a file made in the folder the link leads to", Changed)
	// Renamed where it really is: where the link shows it now cannot be
	// told, and it is said gone from where it was shown.
	if err := os.Rename(real, filepath.Join(base, "real", "renamed")); err != nil {
		t.Fatal(err)
	}
	s.wait(t, "the rename behind the link", Gone)
}

// What is no folder is not watched, and neither does no hub.
func TestWatchOnlyFolders(t *testing.T) {
	h := New()
	defer h.Close()
	file := filepath.Join(root(t), "file")
	os.WriteFile(file, nil, 0o644)
	for _, path := range []string{"/no such folder anywhere 7f3a", "relative", file, ""} {
		if cancel, ok := h.Watch(path, func(Event) {}); ok {
			cancel()
			t.Errorf("%q is watched", path)
		}
	}
	var none *Hub
	if _, ok := none.Watch(os.TempDir(), func(Event) {}); ok {
		t.Error("no hub watches")
	}
}

// Two tabs on one folder, and one on a folder above it, are each told of
// their own; a folder moved to the trash is gone, not followed there.
func TestWatchShared(t *testing.T) {
	base := root(t)
	above := filepath.Join(base, "above")
	shown := filepath.Join(above, "shown")
	if err := os.MkdirAll(shown, 0o755); err != nil {
		t.Fatal(err)
	}
	h := New()
	defer h.Close()
	s1, cancel1 := watch(t, h, shown)
	s2, cancel2 := watch(t, h, shown)
	defer cancel2()
	sa, cancelA := watch(t, h, above)
	defer cancelA()
	if err := os.WriteFile(filepath.Join(shown, "a.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	s1.wait(t, "a file made, to the first", Changed)
	s2.wait(t, "a file made, to the second", Changed)
	sa.none(t, "a file made in a folder below the one watched")
	// One leaves: the other is told still.
	cancel1()
	if err := os.WriteFile(filepath.Join(shown, "b.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	s2.wait(t, "a file made after the other watch ended", Changed)
	s1.none(t, "a change after its watch ended")
	// A folder made beside the one shown is the folder above's.
	if err := os.Mkdir(filepath.Join(above, "beside"), 0o755); err != nil {
		t.Fatal(err)
	}
	sa.wait(t, "a folder made in the folder above", Changed)
	s2.none(t, "a folder made beside the one watched")
	// To the trash: gone.
	trash := filepath.Join(base, ".Trash-1000", "files")
	if err := os.MkdirAll(trash, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(shown, filepath.Join(trash, "shown")); err != nil {
		t.Fatal(err)
	}
	s2.wait(t, "the folder moved to the trash", Gone)
	sa.wait(t, "the folder below moved away", Changed)
}

// A hub closed tells nothing more, and watches nothing more.
func TestWatchClosed(t *testing.T) {
	dir := root(t)
	h := New()
	s, cancel := watch(t, h, dir)
	h.Close()
	h.Close()
	os.WriteFile(filepath.Join(dir, "x"), nil, 0o644)
	s.none(t, "a change after the hub closed")
	cancel()
	if _, ok := h.Watch(dir, func(Event) {}); ok {
		t.Error("a closed hub watches")
	}
}

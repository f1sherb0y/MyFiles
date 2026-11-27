package index

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeGroup is a folder that looks like a control group to the watch: it
// says it holds what the test has it say, and keeps what it is asked to
// take back.
func fakeGroup(t *testing.T, file, shmem, slab uint64) *group {
	t.Helper()
	g := &group{dir: t.TempDir()}
	setHeld(t, g, file, shmem, slab)
	if err := os.WriteFile(filepath.Join(g.dir, "memory.reclaim"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return g
}

func setHeld(t *testing.T, g *group, file, shmem, slab uint64) {
	t.Helper()
	stat := fmt.Sprintf("anon 4096\nfile %d\nkernel 1\nshmem %d\nfile_mapped 0\nslab_reclaimable %d\nslab_unreclaimable 7\n", file, shmem, slab)
	tmp := filepath.Join(g.dir, "memory.stat.tmp")
	if err := os.WriteFile(tmp, []byte(stat), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(g.dir, "memory.stat")); err != nil {
		t.Fatal(err)
	}
}

func asked(t *testing.T, g *group) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(g.dir, "memory.reclaim"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestGroupHeld(t *testing.T) {
	g := fakeGroup(t, 300<<20, 100<<20, 50<<20)
	if got, ok := g.held(); !ok || got != 250<<20 {
		t.Errorf("held %d, %v: want the files' pages without shmem, and the slab", got, ok)
	}
	if err := os.WriteFile(filepath.Join(g.dir, "memory.stat"), []byte("anon 1\nfile 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := g.held(); ok {
		t.Error("a group that does not tell of its slab was read")
	}
}

// A group that holds less than the limit is asked for nothing.
func TestWatchUnderLimit(t *testing.T) {
	g := fakeGroup(t, 10<<20, 0, 10<<20)
	stop, done := make(chan struct{}), make(chan struct{})
	go g.watch(20<<20, 64<<20, stop, done)
	setHeld(t, g, 30<<20, 0, 30<<20) // 40 MB more, of 64 allowed
	time.Sleep(4 * cacheLook)
	close(stop)
	<-done
	if got := asked(t, g); got != "" {
		t.Errorf("asked to take back %q with room left", got)
	}
}

// Over the limit the kernel is asked for what brings the group half the
// allowance under it, without what would go to the swap; and a group that
// gives nothing up holds the walks no longer than the asking takes.
func TestWatchOverLimit(t *testing.T) {
	g := fakeGroup(t, 10<<20, 0, 10<<20)
	stop, done := make(chan struct{}), make(chan struct{})
	go g.watch(20<<20, 64<<20, stop, done)
	defer func() {
		close(stop)
		<-done
	}()
	setHeld(t, g, 20<<20, 0, 100<<20) // 100 MB more: 36 over
	deadline := time.Now().Add(5 * time.Second)
	for asked(t, g) == "" {
		if time.Now().After(deadline) {
			t.Fatal("over the limit, and nothing asked back")
		}
		time.Sleep(cacheLook)
	}
	// 120 MB held, to come down to 20+64-32.
	want := fmt.Sprintf("%d swappiness=0", (120-52)<<20)
	if got := asked(t, g); !strings.HasPrefix(got, want) {
		t.Errorf("asked %q, want %q", got, want)
	}
	// Nothing was given up: the walks go on all the same.
	free := make(chan struct{})
	go func() {
		for range 200 {
			cacheRoom()
			time.Sleep(time.Millisecond)
		}
		close(free)
	}()
	select {
	case <-free:
	case <-time.After(5 * time.Second):
		t.Fatal("the walks wait for memory that is not given up")
	}
	// What was not given up is not asked for again and again.
	time.Sleep(4 * cacheLook)
	if n := strings.Count(asked(t, g), "swappiness"); n > 2 {
		t.Errorf("asked %d times for what is not given up", n)
	}
}

// The program's own group, where there is one to ask of, is found and
// read. Elsewhere there is nothing to test.
func TestOwnGroup(t *testing.T) {
	g := ownGroup()
	if g == nil {
		t.Skip("no control group of the program's own to ask of")
	}
	if _, ok := g.held(); !ok {
		t.Errorf("%s: not read", g.dir)
	}
	done := keepCaches()
	again := keepCaches()
	done()
	done()
	again()
}

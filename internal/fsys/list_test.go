package fsys

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestListSpeed(t *testing.T) {
	for _, dir := range []string{`C:\Windows\System32`, `C:\Windows\WinSxS`, `C:\Windows`, `D:\Code`, `/usr/bin`, `/usr/lib/x86_64-linux-gnu`, `/usr/share/man/man3`, `/etc`} {
		if _, err := os.Stat(dir); err != nil {
			continue
		}
		var l *Listing
		var err error
		var view []int32
		best, bestSort := time.Hour, time.Hour
		for range 5 {
			start := time.Now()
			l, err = List(context.Background(), dir)
			if err != nil {
				t.Fatal(err)
			}
			took := time.Since(start)
			best = min(best, took)
			start = time.Now()
			view = All(l.Entries)
			Sort(l.Entries, view, Order{DirsFirst: true})
			bestSort = min(bestSort, time.Since(start))
		}
		t.Logf("%-24s %6d entries  list %8v  sort %8v  first=%q last=%q", dir, len(l.Entries), best, bestSort, l.Entries[view[0]].Name, l.Entries[view[len(view)-1]].Name)
	}
}

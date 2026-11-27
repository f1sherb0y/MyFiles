package index

import (
	"bytes"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
)

// What reading a drive leaves in the system's memory is not the names
// and sizes the index keeps, which are in files (see Scratch): it is what
// the kernel keeps of every file asked about, an inode and a name of
// about a kilobyte together, and the blocks of the disk they were read
// from. That comes to some two kilobytes a file, 6 GB for three million
// files, and the kernel counts it as the memory of the program that
// asked: of its control group. The kernel gives it up when memory is
// short, but not before it has moved other programs' memory to the swap,
// and a drive read again fills it faster than it is given up. What kills
// programs when memory is short (systemd-oomd) then finds this one the
// largest by far.
//
// So while a drive is read the program has the kernel take back what its
// group holds of such memory beyond an allowance (memory.reclaim, of the
// group the program is in). Only what can be had again from the disk is
// asked back, nothing that would go to the swap. The kernel does not
// stop at the amount asked where most of it is inodes and names: it
// gives up nearly all the group has of them, the pages of the indexes'
// files among the rest, which a search then reads from the disk again.
// Where the group is not the program's to ask of (no control groups of
// version 2, the group at the root, a session's group that is the
// system's to manage), nothing is done and the kernel is left to it.

// cacheAllowance is how much more of the kernel's memory of files the
// program's group may hold while a drive is read than it held before
// the first was: a
// sixteenth of the machine's memory, between 256 MB and 2 GB. Small
// drives stay in memory whole and are read again in no time; of large
// ones only so much stays.
func cacheAllowance() uint64 {
	var info unix.Sysinfo_t
	if unix.Sysinfo(&info) != nil {
		return 256 << 20
	}
	total := uint64(info.Totalram) * uint64(info.Unit)
	return min(max(total/16, 256<<20), 2<<30)
}

// cacheLook is how often what the group holds is looked at: a walk takes
// in some 80 MB between two looks at its fastest.
const cacheLook = 25 * time.Millisecond

// cacheGain is the least the kernel takes back when asked, for asking
// again to be worth it.
const cacheGain = 16 << 20

var caches struct {
	sync.Mutex
	// users are the readings under way, and stop ends the watch they
	// share, which says when it is done.
	users int
	stop  chan struct{}
	done  chan struct{}
	// full is set, and gate held, while the kernel is asked to take back
	// what is over the limit: the walks wait at the gate, or they take in
	// more than is taken back.
	full atomic.Bool
	gate sync.RWMutex
	// base is the least the group, of this folder, was seen to hold
	// before a reading: what the allowance is over.
	base    uint64
	baseDir string
}

// cacheRoom is asked by a walk before it reads on: it waits while the
// group holds more than it may.
func cacheRoom() {
	if caches.full.Load() {
		caches.gate.RLock()
		caches.gate.RUnlock()
	}
}

// keepCaches keeps what the kernel holds for the program of the files it
// asks about within the allowance, from here until what it returns is
// called. Readings at the same time share one watch.
func keepCaches() (done func()) {
	caches.Lock()
	defer caches.Unlock()
	if caches.users == 0 {
		g := ownGroup()
		if g == nil {
			return func() {}
		}
		// What the group held before the first reading is not the
		// readings'. What it holds before a later one mostly is, left by
		// the one before: counted from there, each drive read would add
		// its allowance to the last.
		held, ok := g.held()
		if !ok {
			return func() {}
		}
		if caches.baseDir != g.dir || held < caches.base {
			caches.base, caches.baseDir = held, g.dir
		}
		caches.stop, caches.done = make(chan struct{}), make(chan struct{})
		go g.watch(caches.base, cacheAllowance(), caches.stop, caches.done)
	}
	caches.users++
	var once sync.Once
	return func() {
		once.Do(func() {
			caches.Lock()
			defer caches.Unlock()
			if caches.users--; caches.users == 0 {
				close(caches.stop)
				<-caches.done
			}
		})
	}
}

// group is the control group the program is in.
type group struct {
	dir string
	// plain is set where the kernel does not take "swappiness=" with an
	// amount to take back (before Linux 6.11): the amount alone then.
	plain bool
}

// ownGroup is the program's control group, when it has one the kernel
// can be asked to take memory back from: nil otherwise.
func ownGroup() *group {
	data, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return nil
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		// The one hierarchy of version 2 is "0::/path".
		path, ok := strings.CutPrefix(line, "0::")
		if !ok || path == "" || path == "/" {
			// The root is the whole machine's, or a container's as seen
			// from inside.
			continue
		}
		g := &group{dir: "/sys/fs/cgroup" + path}
		if _, ok := g.held(); !ok || unix.Access(g.dir+"/memory.reclaim", unix.W_OK) != nil {
			return nil
		}
		return g
	}
	return nil
}

// held is how much the group holds that the kernel can have again from
// a disk: the pages of files, without those that are memory under a
// file's name (shmem), and what it keeps of files and names (slab).
func (g *group) held() (uint64, bool) {
	data, err := os.ReadFile(g.dir + "/memory.stat")
	if err != nil {
		return 0, false
	}
	var file, shmem, slab uint64
	found := 0
	for len(data) > 0 && found < 3 {
		line := data
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			line, data = data[:i], data[i+1:]
		} else {
			data = nil
		}
		name, value, ok := bytes.Cut(line, []byte{' '})
		if !ok {
			continue
		}
		var into *uint64
		switch string(name) {
		case "file":
			into = &file
		case "shmem":
			into = &shmem
		case "slab_reclaimable":
			into = &slab
		default:
			continue
		}
		n, err := strconv.ParseUint(string(value), 10, 64)
		if err != nil {
			return 0, false
		}
		*into = n
		found++
	}
	if found < 3 {
		return 0, false
	}
	return file - min(shmem, file) + slab, true
}

// takeBack asks the kernel to take n bytes back from the group, and
// reports whether it may be asked again. That it took less than asked
// (EAGAIN) is no error: the file is written by the system's call itself,
// since a file of the os package takes that answer to mean "wait until
// the file can be written", which never comes.
func (g *group) takeBack(n uint64) bool {
	fd, err := unix.Open(g.dir+"/memory.reclaim", unix.O_WRONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	defer unix.Close(fd)
	write := func(s string) error {
		for {
			_, err := unix.Write(fd, []byte(s))
			if err != unix.EINTR {
				return err
			}
		}
	}
	amount := strconv.FormatUint(n, 10)
	if !g.plain {
		if err = write(amount + " swappiness=0"); err != unix.EINVAL {
			return true
		}
		g.plain = true
	}
	return write(amount) != unix.EINVAL
}

// watch keeps what the group holds within the allowance over base, what
// it held before, until stop is closed: once more then, for what the
// last moment took in.
//
// Over the limit, the walks are held and the kernel is asked until half
// the allowance is free again: it takes a tenth of a second or two for a
// gigabyte, which several millions of files then fill again. The kernel
// gives up less than asked when it is asked while the walks go on, and
// what it does give up they have taken in again by then.
func (g *group) watch(base, allowed uint64, stop <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	limit := base + allowed
	trim := func() bool {
		now, ok := g.held()
		if !ok {
			return false
		}
		if now <= limit {
			return true
		}
		caches.gate.Lock()
		caches.full.Store(true)
		defer func() {
			caches.full.Store(false)
			caches.gate.Unlock()
		}()
		for to := limit - allowed/2; now > to; {
			if !g.takeBack(now - to) {
				return false
			}
			after, ok := g.held()
			if !ok {
				return false
			}
			if after+cacheGain > now {
				// What the kernel does not give up is in use, by this
				// program or another of the group: not counted from
				// here on, or the walks would wait for nothing.
				if after+allowed/2 > limit {
					limit = after + allowed/2
				}
				break
			}
			now = after
		}
		return true
	}
	tick := time.NewTicker(cacheLook)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			trim()
			return
		case <-tick.C:
			if !trim() {
				return
			}
		}
	}
}

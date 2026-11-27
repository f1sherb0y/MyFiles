package watch

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"myfiles/internal/fsys"
)

// On Linux watching a folder holds nothing: the kernel tells of what
// changes in the folders listened to (inotify), and a folder listened to
// is renamed, moved and deleted as any other. So the Hub listens to each
// folder shown itself, for what changes in it, and to the folders above
// it, for the folder's own fate: one of them renamed, moved or deleted
// takes the folder along, and nothing tells the folder of it.
//
// Where the folder went is asked of the kernel: the Hub keeps the folder
// open by a handle that reads nothing (O_PATH), whose path the kernel
// keeps up to date. Such a handle keeps the file system from being
// unmounted, so none is kept on what can be taken out, a stick or a
// share: there a folder renamed is told as gone.

// Hub watches the folders the tabs show.
type Hub struct {
	mu sync.Mutex
	fd int
	// wake is a pipe: written to, it brings the reader back from waiting.
	wake    [2]int
	running bool
	closed  bool
	done    chan struct{}
	// uses are what each folder listened to is listened to for, by what
	// the kernel calls its watch.
	uses map[int32][]use
}

// use is a folder watched that a folder listened to matters to: as the
// folder itself, or as one above it, and then next is the name of the
// folder below it on the way.
type use struct {
	e    *entry
	self bool
	next string
}

// entry is a folder watched.
type entry struct {
	hub    *Hub
	notify func(Event)
	dead   atomic.Bool
	// path is where the folder is, as the Hub last knew, and exact tells
	// that it was asked for by that path, with no link on the way, so
	// that its path after a rename can be told. The Hub's lock guards
	// them, and what follows.
	path  string
	exact bool
	// held is the handle the folder is kept by, -1 for none, and ino and
	// dev what the file system calls the folder, to tell it by without.
	held     int
	ino, dev uint64
	// wds are the watches the folder uses, its own first.
	wds  []int32
	gone bool

	mu      sync.Mutex
	pending bool
	first   time.Time
	timer   *time.Timer
}

// New makes a Hub.
func New() *Hub { return &Hub{fd: -1, uses: map[int32][]use{}} }

// What is listened for in a folder shown, and in those above it: there,
// only what may be the fate of the folder below.
const (
	selfMask  = unix.IN_CREATE | unix.IN_DELETE | unix.IN_MOVED_FROM | unix.IN_MOVED_TO | unix.IN_CLOSE_WRITE | unix.IN_MODIFY | unix.IN_ATTRIB | unix.IN_DELETE_SELF | unix.IN_MOVE_SELF
	aboveMask = unix.IN_DELETE | unix.IN_MOVED_FROM | unix.IN_DELETE_SELF | unix.IN_MOVE_SELF
)

// Watch tells notify of what happens to the folder at path, until cancel
// is called. notify runs on goroutines of the Hub's and must not block.
// It reports false for what is no folder, and when the system lets the
// user listen to no more folders. It reads the disk, and is not for the
// main thread.
func (h *Hub) Watch(path string, notify func(Event)) (cancel func(), ok bool) {
	if h == nil || path == "" || !filepath.IsAbs(path) {
		return nil, false
	}
	clean := filepath.Clean(path)
	real, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return nil, false
	}
	var st unix.Stat_t
	if unix.Stat(real, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return nil, false
	}
	e := &entry{hub: h, notify: notify, path: real, exact: real == clean, held: -1, ino: st.Ino, dev: uint64(st.Dev)}
	if holdable(real) {
		if fd, err := unix.Open(real, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0); err == nil {
			e.held = fd
		}
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || !h.start() || !h.listen(e) {
		if e.held >= 0 {
			unix.Close(e.held)
		}
		return nil, false
	}
	var once sync.Once
	return func() { once.Do(func() { h.leave(e) }) }, true
}

// holdable reports whether a folder may be kept open: one of a file
// system that stays, not of a stick, a disc or another machine.
func holdable(path string) bool {
	var at fsys.Mount
	for _, m := range fsys.Mounts() {
		if len(m.Point) >= len(at.Point) && fsys.Within(path, m.Point) {
			at = m
		}
	}
	if at.Point == "" {
		return false
	}
	for _, v := range fsys.Volumes() {
		if v.Device == at.Device && v.Kind != fsys.VolumeFixed {
			return false
		}
	}
	switch fs := at.FileSystem; {
	case strings.HasPrefix(fs, "fuse"), strings.HasPrefix(fs, "nfs"), fs == "cifs", fs == "smb3", fs == "9p", fs == "autofs":
		return false
	}
	return !fsys.Within(at.Point, "/media") && !fsys.Within(at.Point, "/run/media")
}

// start has the Hub listen, when it does not yet. The Hub's lock is held.
func (h *Hub) start() bool {
	if h.running {
		return true
	}
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return false
	}
	if err := unix.Pipe2(h.wake[:], unix.O_CLOEXEC|unix.O_NONBLOCK); err != nil {
		unix.Close(fd)
		return false
	}
	h.fd, h.running, h.done = fd, true, make(chan struct{})
	go h.read(fd, h.wake[0], h.done)
	return true
}

// listen listens to a folder and to those above it, where the folder is
// now. The Hub's lock is held.
func (h *Hub) listen(e *entry) bool {
	add := func(dir string, u use) bool {
		mask := uint32(aboveMask)
		if u.self {
			mask = selfMask
		}
		// Added to what the folder is listened to for already, as a
		// folder shown that is above another shown.
		wd, err := unix.InotifyAddWatch(h.fd, dir, mask|unix.IN_ONLYDIR|unix.IN_MASK_ADD)
		if err != nil {
			return false
		}
		h.uses[int32(wd)] = append(h.uses[int32(wd)], u)
		e.wds = append(e.wds, int32(wd))
		return true
	}
	if !add(e.path, use{e: e, self: true}) {
		return false
	}
	for dir := e.path; dir != "/"; {
		above := filepath.Dir(dir)
		// One above that cannot be listened to, as one that may not be
		// read, is done without.
		add(above, use{e: e, next: filepath.Base(dir)})
		dir = above
	}
	return true
}

// unlisten lets go of what a folder watched is listened to by. The Hub's
// lock is held.
func (h *Hub) unlisten(e *entry) {
	for _, wd := range e.wds {
		uses := h.uses[wd]
		kept := uses[:0]
		for _, u := range uses {
			if u.e != e {
				kept = append(kept, u)
			}
		}
		if len(kept) == 0 {
			delete(h.uses, wd)
			if h.fd >= 0 {
				unix.InotifyRmWatch(h.fd, uint32(wd))
			}
		} else {
			h.uses[wd] = kept
		}
	}
	e.wds = nil
}

// leave ends the watch of a folder.
func (h *Hub) leave(e *entry) {
	e.dead.Store(true)
	e.mu.Lock()
	if e.timer != nil {
		e.timer.Stop()
	}
	e.mu.Unlock()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.unlisten(e)
	if e.held >= 0 {
		unix.Close(e.held)
		e.held = -1
	}
}

// Close ends every watch.
func (h *Hub) Close() {
	if h == nil {
		return
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	running, done := h.running, h.done
	seen := map[*entry]bool{}
	for _, uses := range h.uses {
		for _, u := range uses {
			if !seen[u.e] {
				seen[u.e] = true
				u.e.dead.Store(true)
				if u.e.held >= 0 {
					unix.Close(u.e.held)
					u.e.held = -1
				}
			}
		}
	}
	h.uses = map[int32][]use{}
	if running {
		unix.Write(h.wake[1], []byte{1})
	}
	h.mu.Unlock()
	if running {
		// The reader closes what it reads.
		<-done
	}
}

// read tells the folders watched of what the kernel tells, until the Hub
// closes.
func (h *Hub) read(fd, wake int, done chan struct{}) {
	defer func() {
		h.mu.Lock()
		unix.Close(fd)
		unix.Close(h.wake[0])
		unix.Close(h.wake[1])
		h.fd, h.running = -1, false
		h.mu.Unlock()
		close(done)
	}()
	buf := make([]byte, 64<<10)
	for {
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}, {Fd: int32(wake), Events: unix.POLLIN}}
		if _, err := unix.Poll(fds, -1); err != nil && err != unix.EINTR {
			return
		}
		if fds[1].Revents != 0 {
			return
		}
		n, err := unix.Read(fd, buf)
		if err == unix.EAGAIN || err == unix.EINTR {
			continue
		}
		if err != nil || n <= 0 {
			return
		}
		h.dispatch(buf[:n])
	}
}

// dispatch tells the folders watched of a buffer of what the kernel told.
func (h *Hub) dispatch(buf []byte) {
	var changed, fate, lost []*entry
	note := func(list *[]*entry, e *entry) {
		for _, o := range *list {
			if o == e {
				return
			}
		}
		*list = append(*list, e)
	}
	h.mu.Lock()
	for off := 0; off+unix.SizeofInotifyEvent <= len(buf); {
		ev := (*unix.InotifyEvent)(unsafe.Pointer(&buf[off]))
		nameAt := off + unix.SizeofInotifyEvent
		off = nameAt + int(ev.Len)
		if off > len(buf) {
			break
		}
		if ev.Mask&unix.IN_Q_OVERFLOW != 0 {
			// More happened than was kept: anything may have.
			for _, uses := range h.uses {
				for _, u := range uses {
					note(&fate, u.e)
					if u.self {
						note(&changed, u.e)
					}
				}
			}
			continue
		}
		uses := h.uses[ev.Wd]
		if ev.Mask&unix.IN_IGNORED != 0 {
			delete(h.uses, ev.Wd)
			continue
		}
		name := buf[nameAt:off]
		for len(name) > 0 && name[len(name)-1] == 0 {
			name = name[:len(name)-1]
		}
		for _, u := range uses {
			switch {
			case ev.Mask&unix.IN_UNMOUNT != 0:
				note(&lost, u.e)
			case ev.Mask&(unix.IN_MOVE_SELF|unix.IN_DELETE_SELF) != 0:
				note(&fate, u.e)
			case len(name) == 0:
				// Of the folder itself, as its own times.
			case u.self:
				note(&changed, u.e)
			case ev.Mask&(unix.IN_DELETE|unix.IN_MOVED_FROM) != 0 && string(name) == u.next:
				// The folder on the way to the one watched.
				note(&fate, u.e)
			}
		}
	}
	// Where each folder is now, whose own fate something told of.
	type told struct {
		e  *entry
		ev Event
	}
	var tell []told
	for _, e := range lost {
		if !e.gone {
			e.gone = true
			h.unlisten(e)
			tell = append(tell, told{e, Event{Kind: Lost}})
		}
	}
	for _, e := range fate {
		if e.gone || e.dead.Load() {
			continue
		}
		switch to, state := e.where(); state {
		case moved:
			h.unlisten(e)
			e.path = to
			if !h.listen(e) {
				e.gone = true
				tell = append(tell, told{e, Event{Kind: Lost}})
				continue
			}
			tell = append(tell, told{e, Event{Kind: Moved, To: to}})
		case away:
			e.gone = true
			h.unlisten(e)
			tell = append(tell, told{e, Event{Kind: Gone}})
		}
	}
	h.mu.Unlock()
	for _, t := range tell {
		t.e.tell(t.ev)
	}
	for _, e := range changed {
		if !e.dead.Load() {
			e.changed()
		}
	}
}

// What became of a folder.
const (
	there = iota
	moved
	away
)

// where asks where a folder watched is now: where it was, at another
// path, or nowhere a tab should follow. The Hub's lock is held.
func (e *entry) where() (string, int) {
	if e.held < 0 {
		// Not kept: there still, or gone for all that can be told.
		var st unix.Stat_t
		if unix.Lstat(e.path, &st) == nil && st.Ino == e.ino && uint64(st.Dev) == e.dev {
			return e.path, there
		}
		return "", away
	}
	var st unix.Stat_t
	if unix.Fstat(e.held, &st) != nil || st.Nlink == 0 {
		return "", away
	}
	now, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(e.held))
	if err != nil || !strings.HasPrefix(now, "/") || strings.HasSuffix(now, " (deleted)") {
		return "", away
	}
	if now == e.path {
		return now, there
	}
	// Reached through a link, where it shows now cannot be told; and one
	// moved to the trash is deleted, to whoever looks at it.
	if !e.exact || inTrash(now) {
		return "", away
	}
	return now, moved
}

// inTrash reports a path in a trash can: the user's, or a volume's.
func inTrash(path string) bool {
	return strings.Contains(path, "/.local/share/Trash/") || strings.Contains(path, "/.Trash-") || strings.Contains(path, "/.Trash/")
}

func (e *entry) tell(ev Event) {
	if !e.dead.Load() {
		e.notify(ev)
	}
}

// changed tells that what the folder holds changed, once for the changes
// that come together.
func (e *entry) changed() {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := time.Now()
	if !e.pending {
		e.pending, e.first = true, now
		e.timer = time.AfterFunc(quiet, e.fire)
		return
	}
	if now.Sub(e.first) < latest-quiet {
		e.timer.Reset(quiet)
	}
}

func (e *entry) fire() {
	e.mu.Lock()
	e.pending = false
	e.mu.Unlock()
	e.tell(Event{Kind: Changed})
}

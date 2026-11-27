package index

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/unix"

	"myfiles/internal/fsys"
)

// A volume is followed by listening to its folders (inotify), which the
// kernel does a folder at a time: there is no asking for all of a volume
// without the rights of root (fanotify's marks of a whole file system),
// and a user may listen to so many folders only, 65536 unless the system
// was told otherwise, for all the programs together. So an index listens
// to the folders that matter most, as many as its share allows, and what
// changes elsewhere is found when the volume is read again (staleAfter):
//
//   - the user's folder first, and the parts of the volume that are
//     mounted in it, as a Documents kept on another disk, from the top
//     down: what is near the top is what a person made;
//   - then the volume from its root down, the same way;
//   - never what is hidden (a name starting with a dot), what the walk
//     does not read either, or node_modules and the like, whose
//     thousands of folders would take the share and tell nothing a search
//     is after;
//   - a folder made in one listened to is listened to as well, with what
//     it holds, while the share lasts.

// The share of the folders a user may listen to that the indexes take,
// all volumes together: a quarter, and no more than budgetMost.
const (
	budgetShare = 4
	budgetMost  = 64 << 10
)

var budget struct {
	once sync.Once
	left atomic.Int64
}

// watchesLeft is how many folders the indexes may listen to yet.
func watchesLeft() *atomic.Int64 {
	budget.once.Do(func() {
		limit := 8192
		if data, err := os.ReadFile("/proc/sys/fs/inotify/max_user_watches"); err == nil {
			if n, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && n > 0 {
				limit = n
			}
		}
		budget.left.Store(int64(min(limit/budgetShare, budgetMost)))
	})
	return &budget.left
}

// The folders whose insides tell a search nothing, by their names.
var unheard = map[string]bool{
	"node_modules": true, "__pycache__": true, "site-packages": true, "vendor": true,
	"target": true, "build": true, "dist": true, "out": true, "obj": true, "venv": true,
}

const watchMask = unix.IN_CREATE | unix.IN_DELETE | unix.IN_MOVED_FROM | unix.IN_MOVED_TO |
	unix.IN_CLOSE_WRITE | unix.IN_ATTRIB | unix.IN_ONLYDIR | unix.IN_DONT_FOLLOW | unix.IN_EXCL_UNLINK

// inotifier listens to folders of a volume.
type inotifier struct {
	fd int
	// wake is a pipe whose writing end Close writes to: what waits in
	// read comes back.
	wake [2]int
	// root is the volume's root without the separator at its end, ""
	// for the root of all.
	root string
	skip func(string) bool
	// mount is the mount the root is on, which the folders listened to
	// are on too.
	mount   uint64
	byMount bool

	mu sync.Mutex
	// dirs are the folders listened to, by what the kernel calls each
	// watch, as their paths under the root, and wds the other way.
	dirs map[int32]string
	wds  map[string]int32
	// most is how many folders this volume may take of the share, and
	// full is set once a folder was not listened to for want of it.
	most int
	full atomic.Bool
	// seeding is set while the folders there are are taken up: an eighth
	// of the volume's part is kept for the folders made later, which are
	// the ones being worked in.
	seeding atomic.Bool
	closed  atomic.Bool
	once    sync.Once
	buf     []byte
	// moved is the folder a rename took from where it was, until what
	// follows tells where it went.
	moved      string
	movedDir   bool
	movedKey   uint32
	movedThere bool
}

func openWatcher(root string, skip func(string) bool) (pathWatcher, error) {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil, err
	}
	w := &inotifier{fd: fd, skip: skip, dirs: map[int32]string{}, wds: map[string]int32{}, buf: make([]byte, 256<<10)}
	if err := unix.Pipe2(w.wake[:], unix.O_CLOEXEC|unix.O_NONBLOCK); err != nil {
		unix.Close(fd)
		return nil, err
	}
	// Half of what is left when the volume is taken up: the volumes after
	// it have their part.
	w.most = int(max(watchesLeft().Load()/2, 64))
	clean := filepath.Clean(root)
	w.root = strings.TrimRight(clean, "/")
	var st unix.Statx_t
	if p, err := unix.BytePtrFromString(clean); err == nil && statx(unix.AT_FDCWD, p, 0, &st) == nil && st.Mask&unix.STATX_MNT_ID != 0 {
		w.mount, w.byMount = st.Mnt_id, true
	}
	if !w.add("") {
		w.Close()
		return nil, errors.New("index: the root cannot be listened to")
	}
	// The folders are found while the drive is read, not before: what is
	// made meanwhile in one not yet listened to, the reading has or the
	// next reading finds.
	go w.seed(clean)
	return w, nil
}

// partial reports whether some folders are not listened to.
func (w *inotifier) partial() bool { return w.full.Load() }

func (w *inotifier) abs(rel string) string {
	if rel == "" {
		if w.root == "" {
			return "/"
		}
		return w.root
	}
	return w.root + "/" + rel
}

// add listens to a folder, by its path under the root, and reports
// whether it does: not when the share is used up.
func (w *inotifier) add(rel string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed.Load() {
		return false
	}
	left := watchesLeft()
	most := w.most
	if w.seeding.Load() {
		most -= most / 8
	}
	if len(w.dirs) >= most {
		w.full.Store(true)
		return false
	}
	if left.Add(-1) < 0 {
		left.Add(1)
		w.full.Store(true)
		return false
	}
	wd, err := unix.InotifyAddWatch(w.fd, w.abs(rel), watchMask)
	if err != nil {
		left.Add(1)
		if err == unix.ENOSPC {
			// The user's whole share is used, by whatever programs.
			w.full.Store(true)
		}
		return false
	}
	if old, dup := w.dirs[int32(wd)]; dup {
		// Listened to already, under the path it had.
		left.Add(1)
		delete(w.wds, old)
	}
	w.dirs[int32(wd)] = rel
	w.wds[rel] = int32(wd)
	return true
}

// room reports whether the volume may listen to more folders now.
func (w *inotifier) room() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	most := w.most
	if w.seeding.Load() {
		most -= most / 8
	}
	return len(w.dirs) < most && watchesLeft().Load() > 0
}

// heard reports whether a folder is one to listen to, by its name and
// its path.
func (w *inotifier) heard(name, path string) bool {
	if name == "" || name[0] == '.' || unheard[name] {
		return false
	}
	return w.skip == nil || !w.skip(path)
}

// seed listens to the folders under the root that matter most, while
// the share lasts.
func (w *inotifier) seed(root string) {
	w.seeding.Store(true)
	defer w.seeding.Store(false)
	var first []string
	if home, err := os.UserHomeDir(); err == nil {
		home = filepath.Clean(home)
		if m, ok := mountOf(home); ok && filepath.Clean(m.Point) == root || home == root {
			first = append(first, home)
		}
		// The parts of this volume mounted in the user's folder, where
		// the volume has them.
		if at, ok := mountOf(root); ok && at.Point == root {
			for _, m := range mounts() {
				if m.Dev == at.Dev && m.Within != "/" && fsys.Within(m.Point, home) && at.Within == "/" {
					first = append(first, filepath.Join(root, m.Within))
				}
			}
		}
	}
	sort.Strings(first)
	for _, dir := range first {
		if rel, ok := w.relOf(dir); ok {
			w.add(rel)
			w.under(rel)
		}
	}
	w.under("")
}

func (w *inotifier) relOf(path string) (string, bool) {
	if path == w.abs("") {
		return "", true
	}
	if !strings.HasPrefix(path, w.root+"/") {
		return "", false
	}
	return path[len(w.root)+1:], true
}

// under listens to the folders under one listened to, those nearer it
// first, until the share is used up.
func (w *inotifier) under(rel string) {
	level := []string{rel}
	buf := make([]byte, 32<<10)
	for len(level) > 0 && w.room() && !w.closed.Load() {
		var next []string
		for _, dir := range level {
			for _, name := range w.folders(dir, buf) {
				child := name
				if dir != "" {
					child = dir + "/" + name
				}
				w.mu.Lock()
				_, known := w.wds[child]
				w.mu.Unlock()
				if !known && !w.add(child) {
					if !w.room() || w.closed.Load() {
						return
					}
					continue
				}
				next = append(next, child)
			}
		}
		level = next
	}
}

// folders are the names of the folders in one that are to be listened
// to: on the same mount, and not left out.
func (w *inotifier) folders(rel string, buf []byte) []string {
	path := w.abs(rel)
	fd, err := openFolder(path, rel == "")
	if err != nil {
		return nil
	}
	defer unix.Close(fd)
	var out []string
	var st unix.Statx_t
	for {
		n, err := unix.Getdents(fd, buf)
		if err == unix.EINTR {
			continue
		}
		if err != nil || n <= 0 {
			return out
		}
		for off := 0; off+direntName < n; {
			reclen := int(*(*uint16)(unsafe.Pointer(&buf[off+direntReclen])))
			if reclen == 0 || off+reclen > n {
				break
			}
			kind := buf[off+direntType]
			name := buf[off+direntName : off+reclen]
			off += reclen
			if kind != unix.DT_DIR && kind != unix.DT_UNKNOWN {
				continue
			}
			end := 0
			for end < len(name) && name[end] != 0 {
				end++
			}
			if end == 0 || name[0] == '.' {
				continue
			}
			if statx(fd, &name[0], unix.AT_SYMLINK_NOFOLLOW, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR {
				continue
			}
			if st.Attributes_mask&unix.STATX_ATTR_MOUNT_ROOT != 0 && st.Attributes&unix.STATX_ATTR_MOUNT_ROOT != 0 ||
				w.byMount && st.Mask&unix.STATX_MNT_ID != 0 && st.Mnt_id != w.mount {
				continue
			}
			s := string(name[:end])
			child := path + "/" + s
			if path == "/" {
				child = "/" + s
			}
			if w.heard(s, child) {
				out = append(out, s)
			}
		}
	}
}

// forget stops listening to a folder and to those under it.
func (w *inotifier) forget(rel string) {
	w.mu.Lock()
	var gone []int32
	for wd, dir := range w.dirs {
		if dir == rel || strings.HasPrefix(dir, rel+"/") {
			gone = append(gone, wd)
		}
	}
	if !w.closed.Load() {
		for _, wd := range gone {
			// The kernel says it is ignored, which takes it off the lists.
			unix.InotifyRmWatch(w.fd, uint32(wd))
		}
	}
	w.mu.Unlock()
}

// rename has the folders listened to under one path be under another.
func (w *inotifier) rename(from, to string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for wd, dir := range w.dirs {
		var now string
		switch {
		case dir == from:
			now = to
		case strings.HasPrefix(dir, from+"/"):
			now = to + dir[len(from):]
		default:
			continue
		}
		delete(w.wds, dir)
		w.dirs[wd] = now
		w.wds[now] = wd
	}
}

// settle ends a rename whose other half did not follow: the folder went
// where nothing is listened to, and is told of as removed.
func (w *inotifier) settle(out []pathEvent) []pathEvent {
	if !w.movedThere {
		return out
	}
	w.movedThere = false
	if w.movedDir {
		w.forget(w.moved)
	}
	return out
}

// read waits for changes and returns them: errLost when more happened
// than the kernel kept.
func (w *inotifier) read() ([]pathEvent, error) {
	for {
		if w.closed.Load() {
			w.release()
			return nil, os.ErrClosed
		}
		fds := []unix.PollFd{{Fd: int32(w.fd), Events: unix.POLLIN}, {Fd: int32(w.wake[0]), Events: unix.POLLIN}}
		timeout := -1
		if w.movedThere {
			// Half a rename is waiting for the other half.
			timeout = 20
		}
		n, err := unix.Poll(fds, timeout)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return nil, err
		}
		if w.closed.Load() || fds[1].Revents != 0 {
			w.release()
			return nil, os.ErrClosed
		}
		if n == 0 {
			w.settle(nil)
			continue
		}
		got, err := unix.Read(w.fd, w.buf)
		if err == unix.EAGAIN || err == unix.EINTR {
			continue
		}
		if err != nil {
			return nil, err
		}
		out, err := w.parse(w.buf[:got])
		if err != nil {
			return nil, err
		}
		if len(out) > 0 {
			return out, nil
		}
	}
}

// parse reads what the kernel told into changes by their paths.
func (w *inotifier) parse(buf []byte) ([]pathEvent, error) {
	var out []pathEvent
	var made []string
	for off := 0; off+unix.SizeofInotifyEvent <= len(buf); {
		ev := (*unix.InotifyEvent)(unsafe.Pointer(&buf[off]))
		nameAt := off + unix.SizeofInotifyEvent
		off = nameAt + int(ev.Len)
		if off > len(buf) {
			break
		}
		switch {
		case ev.Mask&unix.IN_Q_OVERFLOW != 0:
			return nil, errLost
		case ev.Mask&unix.IN_UNMOUNT != 0:
			return nil, errors.New("index: the volume was unmounted")
		case ev.Mask&unix.IN_IGNORED != 0:
			w.mu.Lock()
			if dir, ok := w.dirs[ev.Wd]; ok {
				delete(w.dirs, ev.Wd)
				if w.wds[dir] == ev.Wd {
					delete(w.wds, dir)
				}
				watchesLeft().Add(1)
			}
			w.mu.Unlock()
			continue
		}
		name := buf[nameAt:off]
		for len(name) > 0 && name[len(name)-1] == 0 {
			name = name[:len(name)-1]
		}
		if len(name) == 0 {
			continue
		}
		w.mu.Lock()
		dir, known := w.dirs[ev.Wd]
		w.mu.Unlock()
		if !known {
			continue
		}
		rel := string(name)
		if dir != "" {
			rel = dir + "/" + rel
		}
		isDir := ev.Mask&unix.IN_ISDIR != 0
		if ev.Mask&unix.IN_MOVED_TO != 0 && w.movedThere && w.movedKey == ev.Cookie {
			// The other half of a rename: the folders listened to under
			// the old path are under the new one.
			w.movedThere = false
			if isDir {
				w.rename(w.moved, rel)
			}
			out = append(out, pathEvent{rel, actRenamedNew})
			continue
		}
		out = w.settle(out)
		switch {
		case ev.Mask&unix.IN_MOVED_FROM != 0:
			w.moved, w.movedDir, w.movedKey, w.movedThere = rel, isDir, ev.Cookie, true
			out = append(out, pathEvent{rel, actRenamedOld})
		case ev.Mask&(unix.IN_CREATE|unix.IN_MOVED_TO) != 0:
			out = append(out, pathEvent{rel, actAdded})
			if isDir {
				made = append(made, rel)
			}
		case ev.Mask&unix.IN_DELETE != 0:
			out = append(out, pathEvent{rel, actRemoved})
		case ev.Mask&(unix.IN_CLOSE_WRITE|unix.IN_ATTRIB) != 0:
			out = append(out, pathEvent{rel, actModified})
		}
	}
	for _, rel := range made {
		// A folder made, or moved in: listened to with what it holds,
		// when it is one to listen to.
		name := rel
		if i := strings.LastIndexByte(rel, '/'); i >= 0 {
			name = rel[i+1:]
		}
		if w.heard(name, w.abs(rel)) && w.add(rel) {
			w.under(rel)
		}
	}
	return out, nil
}

// Close ends the listening. What the watcher has open is closed by the
// reader, which Close wakes: a watcher is always read, by its feed.
func (w *inotifier) Close() {
	w.once.Do(func() {
		w.closed.Store(true)
		unix.Write(w.wake[1], []byte{1})
	})
}

// release closes what the watcher has open, once nothing waits on it.
func (w *inotifier) release() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fd < 0 {
		return
	}
	watchesLeft().Add(int64(len(w.dirs)))
	w.dirs, w.wds = map[int32]string{}, map[string]int32{}
	unix.Close(w.fd)
	unix.Close(w.wake[0])
	unix.Close(w.wake[1])
	w.fd = -1
}

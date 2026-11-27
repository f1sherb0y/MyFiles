package index

import (
	"context"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The offsets of linux_dirent64's fields: the inode and the offset, eight
// bytes each, then the record's length, the type, and the name.
const (
	direntReclen = 16
	direntType   = 18
	direntName   = 19
)

// What a walk asks of each file: its kind, size and times, and the mount
// it is on.
const walkMask = unix.STATX_TYPE | unix.STATX_MODE | unix.STATX_SIZE | unix.STATX_MTIME |
	unix.STATX_ATIME | unix.STATX_BTIME | unix.STATX_MNT_ID

// statx asks about a name in an open folder, or by a path with AT_FDCWD.
// name ends in a NUL. AT_STATX_DONT_SYNC takes what the system knows of
// a file of another machine without asking the machine again.
func statx(dir int, name *byte, flags int, st *unix.Statx_t) error {
	for {
		_, _, errno := unix.Syscall6(unix.SYS_STATX, uintptr(dir), uintptr(unsafe.Pointer(name)),
			uintptr(flags|unix.AT_NO_AUTOMOUNT|unix.AT_STATX_DONT_SYNC), walkMask, uintptr(unsafe.Pointer(st)), 0)
		switch errno {
		case 0:
			return nil
		case unix.EINTR:
			continue
		}
		return errno
	}
}

func seconds(t unix.StatxTimestamp) uint32 {
	switch {
	case t.Sec <= 0:
		return 0
	case t.Sec > 1<<32-1:
		return 1<<32 - 1
	}
	return uint32(t.Sec)
}

// entryOf is a file as the index keeps it, of what the system said of it
// without following it. A link is noted as one, and as a folder when it
// leads to one, which costs one more question for each link: nothing is
// ever read through it. first is the first byte of its name.
func entryOf(dir int, name *byte, first byte, st *unix.Statx_t) Entry {
	e := Entry{Modified: seconds(st.Mtime), Accessed: seconds(st.Atime)}
	e.Created = e.Modified
	if st.Mask&unix.STATX_BTIME != 0 && st.Btime.Sec > 0 {
		e.Created = seconds(st.Btime)
	}
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFDIR:
		e.Flags |= FlagDir
	case unix.S_IFLNK:
		e.Flags |= FlagLink
		var to unix.Statx_t
		if statx(dir, name, 0, &to) == nil && to.Mode&unix.S_IFMT == unix.S_IFDIR {
			e.Flags |= FlagDir
		}
	default:
		e.Size = st.Size
	}
	if first == '.' {
		e.Flags |= FlagHidden
	}
	if st.Mode&0o222 == 0 {
		e.Flags |= FlagReadOnly
	}
	return e
}

// walkJob is a folder to read: its path, and what its entries name it
// by.
type walkJob struct {
	path string
	id   uint64
}

// Walk reads the folders under a root, several at once, and returns what
// it found with what it calls the root. A folder's names come from the
// kernel a buffer at a time (getdents64), and each entry's size and times
// are asked by the open folder and the name (statx): no path is walked
// twice, and nothing is opened but folders.
//
// It stays on the file system mounted at the root: a folder something
// else is mounted on is noted, and not read, by what the kernel says of
// the folder itself (a mount point, or of another mount), not by the
// device, which a part of the same file system mounted inside it shares
// and the subvolumes of one mount do not. Links are noted and never
// followed, folders that may not be read are left out, and so are those
// opts.Skip reports. The files are numbered as they are met: a file with
// several names is several files, as on the screen.
func Walk(ctx context.Context, root string, opts WalkOptions) ([]*Scan, uint64, error) {
	root = filepath.Clean(root)
	rootID := uint64(1) << 56
	// The root is read whatever it is, a link too: it was asked for.
	fd, err := openFolder(root, true)
	if err != nil {
		return nil, 0, err
	}
	var st unix.Statx_t
	empty := [1]byte{}
	err = statx(fd, &empty[0], unix.AT_EMPTY_PATH, &st)
	unix.Close(fd)
	if err != nil {
		return nil, 0, err
	}
	// What the kernel keeps of the files asked about is kept within
	// bounds while they are.
	defer keepCaches()()
	w := &walker{ctx: ctx, opts: opts}
	if st.Mask&unix.STATX_MNT_ID != 0 {
		w.mount, w.byMount = st.Mnt_id, true
	}

	workers := opts.Workers
	if workers <= 0 {
		// Asking about files is the system's work, and it does it for as
		// many at once as there are cores; past that the folders are
		// handed about more than read.
		workers = min(max(runtime.GOMAXPROCS(0), 4), 48)
	}
	w.cond = sync.NewCond(&w.mu)
	w.root = root
	w.stack = []walkJob{{path: root, id: rootID}}
	w.pending = 1
	// A folder's files are met together, and wanted together when the
	// index is made.
	opts.Scratch.Near()
	scans := make([]*Scan, workers)
	var wg sync.WaitGroup
	for wi := range workers {
		s := NewScan(opts.Scratch)
		s.sums = true
		scans[wi] = s
		wg.Go(func() { w.work(s) })
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	return scans, rootID, nil
}

type walker struct {
	ctx  context.Context
	opts WalkOptions
	// mount is the mount the root is on, as the kernel numbers it, when
	// byMount says the kernel told.
	mount   uint64
	byMount bool
	root    string

	mu       sync.Mutex
	cond     *sync.Cond
	stack    []walkJob
	pending  int
	numbered atomic.Uint64
}

// walkBuffer is how much of a folder's names is asked for at once.
const walkBuffer = 64 << 10

func (w *walker) work(s *Scan) {
	buf := make([]byte, walkBuffer)
	ids := numbers{from: &w.numbered}
	var kids []walkJob
	for {
		w.mu.Lock()
		for len(w.stack) == 0 && w.pending > 0 {
			w.cond.Wait()
		}
		if w.pending == 0 {
			w.mu.Unlock()
			w.cond.Broadcast()
			return
		}
		job := w.stack[len(w.stack)-1]
		w.stack = w.stack[:len(w.stack)-1]
		w.mu.Unlock()

		kids = kids[:0]
		if w.ctx.Err() == nil {
			before := s.n
			kids = w.list(job, s, buf, &ids, kids)
			if w.opts.Progress != nil {
				w.opts.Progress.Add(int64(s.n - before))
			}
		}
		w.mu.Lock()
		w.stack = append(w.stack, kids...)
		w.pending += len(kids) - 1
		w.mu.Unlock()
		if len(kids) > 1 || w.pending == 0 {
			w.cond.Broadcast()
		} else if len(kids) == 1 {
			w.cond.Signal()
		}
	}
}

// openFolder opens a folder to list it: not through a link, unless
// follow says the folder was asked for by that path.
func openFolder(path string, follow bool) (int, error) {
	flags := unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC
	if !follow {
		flags |= unix.O_NOFOLLOW
	}
	for {
		fd, err := unix.Open(path, flags, 0)
		if err != unix.EINTR {
			return fd, err
		}
	}
}

// list reads one folder into a scan, and appends the folders it holds
// that are to be read to kids.
func (w *walker) list(job walkJob, s *Scan, buf []byte, ids *numbers, kids []walkJob) []walkJob {
	fd, err := openFolder(job.path, job.path == w.root)
	if err != nil {
		return kids
	}
	defer unix.Close(fd)
	var st unix.Statx_t
	folder := hashString(job.path)
	for {
		// Not while the kernel holds more of the files asked about than
		// it may for the program.
		cacheRoom()
		n, err := unix.Getdents(fd, buf)
		if err == unix.EINTR {
			continue
		}
		if err != nil || n <= 0 {
			return kids
		}
		for off := 0; off+direntName < n; {
			reclen := int(*(*uint16)(unsafe.Pointer(&buf[off+direntReclen])))
			if reclen == 0 || off+reclen > n {
				break
			}
			name := buf[off+direntName : off+reclen]
			off += reclen
			end := 0
			for end < len(name) && name[end] != 0 {
				end++
			}
			if end == 0 || end == 1 && name[0] == '.' || end == 2 && name[0] == '.' && name[1] == '.' {
				continue
			}
			// The name ends in a NUL where it is: asked about in place.
			if statx(fd, &name[0], unix.AT_SYMLINK_NOFOLLOW, &st) != nil {
				// Gone since it was listed.
				continue
			}
			name = name[:end]
			e := entryOf(fd, &name[0], name[0], &st)
			e.ID, e.Parent = ids.next(), job.id
			s.sum += sumOf(folder, name, &e)
			if e.Flags&(FlagDir|FlagLink) == FlagDir && !w.elsewhere(&st) {
				child := job.path
				if len(child) > 1 {
					child += "/"
				}
				child += string(name)
				if w.opts.Skip == nil || !w.opts.Skip(child) {
					kids = append(kids, walkJob{child, e.ID})
				}
			}
			s.addBytes(e, name)
		}
	}
}

// elsewhere reports a folder something else is mounted on: what is under
// it is another file system's, or this one's again.
func (w *walker) elsewhere(st *unix.Statx_t) bool {
	if st.Attributes_mask&unix.STATX_ATTR_MOUNT_ROOT != 0 && st.Attributes&unix.STATX_ATTR_MOUNT_ROOT != 0 {
		return true
	}
	return w.byMount && st.Mask&unix.STATX_MNT_ID != 0 && st.Mnt_id != w.mount
}

// The sum of a reading is the sum of a number for each file, made of the
// folder it is in, its name, what it is, its size and when it was last
// written: the same whatever the order the files are met in, and another,
// as good as surely, when a file came, went, or changed. When a file was
// last read is no part of it.
const hashPrime = 1099511628211

func sumOf(folder uint64, name []byte, e *Entry) uint64 {
	h := folder
	for _, c := range name {
		h = (h ^ uint64(c)) * hashPrime
	}
	h = (h ^ e.Size) * hashPrime
	h = (h ^ uint64(e.Modified)<<16 ^ uint64(e.Flags)) * hashPrime
	// Never 0, which says that nothing was summed.
	return h | 1
}

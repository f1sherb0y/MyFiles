package fsys

import (
	"context"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// listBuffer is how much the kernel fills per call: large enough that
// most directories come in one call.
const listBuffer = 256 << 10

// parallelStat is the number of entries from which they are asked about
// on several threads: below it, starting them costs more than it saves.
const parallelStat = 1024

// The offsets of linux_dirent64's fields: the inode and the offset, eight
// bytes each, then the record's length, the type, and the name.
const (
	direntReclen = 16
	direntType   = 18
	direntName   = 19
)

var listBuffers = sync.Pool{New: func() any { b := make([]byte, listBuffer); return &b }}

// List reads a directory whole, unsorted. The names come from the kernel
// a buffer at a time (getdents64) and share one allocation; each entry's
// size and times are then asked by the directory's handle and the name
// (statx), with no path walked again, on several threads when there are
// many. ctx stops a listing nobody waits for any more.
func List(ctx context.Context, path string) (*Listing, error) {
	start := time.Now()
	fd, err := openDir(path)
	if err != nil {
		return nil, &PathError{Op: "open", Path: path, Err: err}
	}
	defer unix.Close(fd)

	bp := listBuffers.Get().(*[]byte)
	defer listBuffers.Put(bp)
	buf := *bp
	// names holds every name with its NUL, as statx takes them, and at
	// where each starts; kinds are the entries' types as the directory
	// has them.
	var names []byte
	var at []int32
	var kinds []byte
	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		n, err := unix.Getdents(fd, buf)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return nil, &PathError{Op: "read", Path: path, Err: err}
		}
		if n <= 0 {
			break
		}
		for off := 0; off+direntName < n; {
			reclen := int(*(*uint16)(unsafe.Pointer(&buf[off+direntReclen])))
			if reclen == 0 || off+reclen > n {
				break
			}
			name := buf[off+direntName : off+reclen]
			end := 0
			for end < len(name) && name[end] != 0 {
				end++
			}
			name = name[:end]
			if !(end == 1 && name[0] == '.' || end == 2 && name[0] == '.' && name[1] == '.') {
				at = append(at, int32(len(names)))
				names = append(names, name...)
				names = append(names, 0)
				kinds = append(kinds, buf[off+direntType])
			}
			off += reclen
		}
	}
	l := &Listing{Path: path, Entries: make([]Entry, len(at))}
	if len(at) == 0 {
		l.Took = time.Since(start)
		return l, nil
	}
	// The names are one string, and each entry's a part of it.
	all := string(names)
	fill := func(from, to int) {
		for i := from; i < to; i++ {
			a := int(at[i])
			b := len(all) - 1
			if i+1 < len(at) {
				b = int(at[i+1]) - 1
			}
			e := &l.Entries[i]
			e.Name = all[a:b]
			statAt(fd, &names[a], kinds[i], e)
			if e.Name[0] == '.' {
				e.Attr |= AttrHidden
			}
		}
	}
	if len(at) < parallelStat {
		fill(0, len(at))
	} else {
		workers := min(runtime.GOMAXPROCS(0), 8)
		chunk := (len(at) + workers - 1) / workers
		var wg sync.WaitGroup
		for from := 0; from < len(at); from += chunk {
			to := min(from+chunk, len(at))
			wg.Add(1)
			go func() {
				defer wg.Done()
				fill(from, to)
			}()
		}
		wg.Wait()
	}
	runtime.KeepAlive(names)
	hideListed(path, l.Entries)
	l.Took = time.Since(start)
	return l, nil
}

func openDir(path string) (int, error) {
	for {
		fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != unix.EINTR {
			return fd, err
		}
	}
}

const statMask = unix.STATX_TYPE | unix.STATX_MODE | unix.STATX_SIZE | unix.STATX_MTIME | unix.STATX_BTIME

// statx asks about a name in a directory, or about the directory itself
// with an empty name and AT_EMPTY_PATH. name ends in a NUL.
func statx(dir int, name *byte, flags int, st *unix.Statx_t) error {
	for {
		_, _, errno := unix.Syscall6(unix.SYS_STATX, uintptr(dir), uintptr(unsafe.Pointer(name)),
			uintptr(flags), statMask, uintptr(unsafe.Pointer(st)), 0)
		switch errno {
		case 0:
			return nil
		case unix.EINTR:
			continue
		}
		return errno
	}
}

// statAt fills an entry with what the system says of a name in an open
// directory. A link is described by what it leads to, and marked: a link
// to a directory is one, as a junction is on Windows. One that leads
// nowhere is described itself.
func statAt(dir int, name *byte, kind byte, e *Entry) {
	var st unix.Statx_t
	if statx(dir, name, unix.AT_SYMLINK_NOFOLLOW|unix.AT_NO_AUTOMOUNT, &st) != nil {
		// Gone since it was listed, or not ours to ask about: what the
		// directory said of it.
		if kind == unix.DT_DIR {
			e.Attr |= AttrDir
		}
		if kind == unix.DT_LNK {
			e.Attr |= AttrLink
		}
		return
	}
	if st.Mode&unix.S_IFMT == unix.S_IFLNK {
		var to unix.Statx_t
		if statx(dir, name, unix.AT_NO_AUTOMOUNT, &to) == nil {
			st = to
		}
		e.Attr |= AttrLink
	}
	fillEntry(e, &st)
}

func fillEntry(e *Entry, st *unix.Statx_t) {
	e.ModTime = st.Mtime.Sec*1e9 + int64(st.Mtime.Nsec)
	e.Created = e.ModTime
	if st.Mask&unix.STATX_BTIME != 0 && st.Btime.Sec > 0 {
		e.Created = st.Btime.Sec*1e9 + int64(st.Btime.Nsec)
	}
	if st.Mode&unix.S_IFMT == unix.S_IFDIR {
		e.Attr |= AttrDir
	} else {
		e.Size = int64(st.Size)
	}
	if st.Mode&0o222 == 0 {
		e.Attr |= AttrReadOnly
	}
}

// hideListed marks the entries a file named .hidden in the directory
// lists, one name a line, as the desktops' file managers do.
func hideListed(dir string, entries []Entry) {
	listed := false
	for i := range entries {
		if entries[i].Name == ".hidden" {
			listed = true
			break
		}
	}
	if !listed {
		return
	}
	data, err := os.ReadFile(Join(dir, ".hidden"))
	if err != nil || len(data) > 1<<20 {
		return
	}
	hide := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			hide[line] = true
		}
	}
	for i := range entries {
		if hide[entries[i].Name] {
			entries[i].Attr |= AttrHidden
		}
	}
}

// Stat describes one entry by its path: what a link leads to, as List
// does.
func Stat(path string) (Entry, error) {
	p, err := unix.BytePtrFromString(path)
	if err != nil {
		return Entry{}, &PathError{Op: "stat", Path: path, Err: err}
	}
	var st unix.Statx_t
	if err := statx(unix.AT_FDCWD, p, unix.AT_SYMLINK_NOFOLLOW, &st); err != nil {
		return Entry{}, &PathError{Op: "stat", Path: path, Err: err}
	}
	e := Entry{Name: Base(path)}
	if st.Mode&unix.S_IFMT == unix.S_IFLNK {
		var to unix.Statx_t
		if statx(unix.AT_FDCWD, p, 0, &to) == nil {
			st = to
		}
		e.Attr |= AttrLink
	}
	fillEntry(&e, &st)
	if strings.HasPrefix(e.Name, ".") {
		e.Attr |= AttrHidden
	}
	return e, nil
}

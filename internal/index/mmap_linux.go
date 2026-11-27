package index

import (
	"errors"
	"os"
	"sync"
	"unsafe"

	"golang.org/x/sys/unix"
)

// mapped are the stretches of memory that are files mapped, by where
// they start: rest and warm act on those alone. The same advice given of
// the program's own memory would empty it.
var mapped struct {
	sync.RWMutex
	spans map[uintptr]uintptr
}

func noteMapped(data []byte) {
	mapped.Lock()
	if mapped.spans == nil {
		mapped.spans = map[uintptr]uintptr{}
	}
	mapped.spans[uintptr(unsafe.Pointer(unsafe.SliceData(data)))] = uintptr(len(data))
	mapped.Unlock()
}

func unmap(data []byte) {
	mapped.Lock()
	delete(mapped.spans, uintptr(unsafe.Pointer(unsafe.SliceData(data))))
	mapped.Unlock()
	_ = unix.Munmap(data)
}

// inMapped reports whether a stretch of memory is inside a mapped file.
func inMapped(data []byte) bool {
	at := uintptr(unsafe.Pointer(unsafe.SliceData(data)))
	mapped.RLock()
	defer mapped.RUnlock()
	for start, size := range mapped.spans {
		if at >= start && at+uintptr(len(data)) <= start+size {
			return true
		}
	}
	return false
}

var pageSize = uintptr(os.Getpagesize())

// advise gives the system advice of the whole pages of a stretch of a
// mapped file: those inside it, or with out those it touches.
func advise(data []byte, advice int, out bool) {
	if len(data) == 0 || !inMapped(data) {
		return
	}
	at := uintptr(unsafe.Pointer(unsafe.SliceData(data)))
	lo, hi := (at+pageSize-1)&^(pageSize-1), (at+uintptr(len(data)))&^(pageSize-1)
	if out {
		lo, hi = at&^(pageSize-1), (at+uintptr(len(data))+pageSize-1)&^(pageSize-1)
	}
	if hi <= lo {
		return
	}
	_, _, _ = unix.Syscall(unix.SYS_MADVISE, lo, hi-lo, uintptr(advice))
}

// rest has the system take the pages of mapped memory out of what the
// program holds: they stay in the system's cache while there is room,
// those written to until the system has written them to the file, and
// come back as they are touched.
func rest(data []byte) { advise(data, unix.MADV_DONTNEED, false) }

// warm has the system bring stretches of mapped memory in at once, which
// costs less than having each page brought in as it is touched.
func warm(stretches ...[]byte) {
	for _, s := range stretches {
		advise(s, unix.MADV_WILLNEED, true)
	}
}

// mapFile maps a file to read, and returns what unmaps it. The file may
// be deleted while it is mapped: it goes when it is unmapped.
func mapFile(path string) ([]byte, func(), error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if info.Size() == 0 {
		return nil, nil, errors.New("empty file")
	}
	data, err := unix.Mmap(int(f.Fd()), 0, int(info.Size()), unix.PROT_READ, unix.MAP_SHARED)
	if err != nil {
		return nil, nil, err
	}
	noteMapped(data)
	return data, func() { unmap(data) }, nil
}

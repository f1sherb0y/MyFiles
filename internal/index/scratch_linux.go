package index

import (
	"os"

	"golang.org/x/sys/unix"
)

// scratchFile is a scratch's temporary file: one with no name, in the
// folder asked for, which goes when it is closed, or when the program
// ends however it ends.
type scratchFile struct {
	f     *os.File
	size  int64
	views [][]byte
}

// grow makes the file n bytes longer and maps what was added.
func (f *scratchFile) grow(dir string, n int) ([]byte, error) {
	if f.f == nil {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
		fd, err := unix.Open(dir, unix.O_TMPFILE|unix.O_RDWR|unix.O_CLOEXEC, 0o600)
		if err != nil {
			// A file system that makes no files without names: one with a
			// name, taken off at once.
			tmp, terr := os.CreateTemp(dir, "scratch-*.tmp")
			if terr != nil {
				return nil, terr
			}
			os.Remove(tmp.Name())
			f.f = tmp
		} else {
			f.f = os.NewFile(uintptr(fd), "scratch")
		}
	}
	end := f.size + int64(n)
	// The room is taken now: a disk that fills up later would end the
	// program where the memory is written.
	if err := unix.Fallocate(int(f.f.Fd()), 0, f.size, int64(n)); err != nil {
		if err := f.f.Truncate(end); err != nil {
			return nil, err
		}
	}
	data, err := unix.Mmap(int(f.f.Fd()), f.size, n, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		return nil, err
	}
	noteMapped(data)
	f.size = end
	f.views = append(f.views, data)
	return data, nil
}

func (f *scratchFile) close() {
	for _, v := range f.views {
		unmap(v)
	}
	f.views = nil
	if f.f != nil {
		f.f.Close()
		f.f = nil
	}
	f.size = 0
}

// createMapped makes a file of a size and maps it to write. done unmaps
// it and, with keep, has what was written be on the disk; without, the
// file is removed.
func createMapped(path string, size int64) (data []byte, done func(keep bool) error, err error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, nil, err
	}
	if err := unix.Fallocate(int(f.Fd()), 0, 0, size); err != nil {
		err = f.Truncate(size)
		if err != nil {
			f.Close()
			os.Remove(path)
			return nil, nil, err
		}
	}
	data, err = unix.Mmap(int(f.Fd()), 0, int(size), unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		f.Close()
		os.Remove(path)
		return nil, nil, err
	}
	noteMapped(data)
	done = func(keep bool) error {
		var err error
		if keep {
			err = unix.Msync(data, unix.MS_SYNC)
		}
		unmap(data)
		if keep && err == nil {
			err = f.Sync()
		}
		f.Close()
		if !keep || err != nil {
			os.Remove(path)
		}
		return err
	}
	return data, done, nil
}

package shell

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"myfiles/internal/fsys"
)

// No part of the desktop copies files for a program and shows how it
// goes, as Windows does: the files are copied here, and the program is
// told of the progress and asked about the names that are taken (Host).

// The system has neither a menu for files nor a window of their
// properties that a program can show.
const hasContextMenu, hasProperties = false, false

var opIDs atomic.Uint64

// op is a copy, a move or a deletion under way.
type op struct {
	id     uint64
	kind   OpKind
	to     string
	ctx    context.Context
	cancel context.CancelFunc

	bytes, total atomic.Int64
	files, count atomic.Int64
	// counted is set once total and count are all there is.
	mu   sync.Mutex
	name string
	told time.Time
	// always are the answers given for every conflict of a kind: of two
	// directories, and of the rest.
	always [2]*Answer
	// failed counts what could not be done, and first is why the first
	// could not.
	failed int
	first  error
}

func newOp(kind OpKind, to string) *op {
	o := &op{id: opIDs.Add(1), kind: kind, to: to}
	o.ctx, o.cancel = context.WithCancel(context.Background())
	return o
}

// tell reports the progress, a few times a second at most.
func (o *op) tell(name string, finished bool) {
	if host.Progress == nil {
		return
	}
	o.mu.Lock()
	if name != "" {
		o.name = name
	}
	if !finished && time.Since(o.told) < 100*time.Millisecond {
		o.mu.Unlock()
		return
	}
	o.told = time.Now()
	p := Progress{ID: o.id, Kind: o.kind, Name: o.name, To: o.to,
		Bytes: o.bytes.Load(), Total: o.total.Load(), Files: int(o.files.Load()), Count: int(o.count.Load()),
		Finished: finished, Cancel: o.cancel}
	o.mu.Unlock()
	host.Progress(p)
}

// fail notes something that could not be done: the rest goes on.
func (o *op) fail(err error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.failed++
	if o.first == nil {
		o.first = err
	}
}

// result is what the operation returns: nothing, that it was given up,
// or what went wrong, with how much else did.
func (o *op) result() error {
	if o.ctx.Err() != nil {
		return ErrCanceled
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	switch {
	case o.first == nil:
		return nil
	case o.failed == 1:
		return o.first
	}
	return fmt.Errorf("%w (and %d more)", o.first, o.failed-1)
}

// count adds up what the sources hold, while the copying has begun.
func (o *op) measure(sources []string) {
	for _, src := range sources {
		_ = filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
			if o.ctx.Err() != nil {
				return filepath.SkipAll
			}
			if err != nil {
				return nil
			}
			o.count.Add(1)
			if d.Type().IsRegular() {
				if info, err := d.Info(); err == nil {
					o.total.Add(info.Size())
				}
			}
			return nil
		})
	}
}

// resolve asks what to do about a name that is taken, unless an answer
// for all such was given.
func (o *op) resolve(c Conflict) Answer {
	kind := 0
	if c.Dir {
		kind = 1
	}
	if a := o.always[kind]; a != nil {
		return *a
	}
	if host.Conflict == nil {
		// Nobody to ask: nothing is ever replaced unasked.
		return AnswerKeepBoth
	}
	r := host.Conflict(c)
	if r.All && r.Answer != AnswerCancel {
		a := r.Answer
		o.always[kind] = &a
	}
	return r.Answer
}

func transfer(owner Window, sources []string, destDir string, move bool) error {
	if len(sources) == 0 {
		return nil
	}
	if info, err := os.Stat(destDir); err != nil {
		return err
	} else if !info.IsDir() {
		return errors.New("shell: " + destDir + " is no folder")
	}
	kind := OpCopy
	if move {
		kind = OpMove
	}
	o := newOp(kind, destDir)
	defer o.cancel()
	defer o.tell("", true)
	// A move within a file system takes no time a count would be worth:
	// its files are counted as they go.
	renames := move && sameDevice(sources, destDir)
	if renames {
		o.count.Store(int64(len(sources)))
	} else {
		go o.measure(sources)
	}
	for i, src := range sources {
		if o.ctx.Err() != nil {
			break
		}
		src = filepath.Clean(src)
		info, err := os.Lstat(src)
		if err != nil {
			o.fail(err)
			continue
		}
		name := filepath.Base(src)
		target := filepath.Join(destDir, name)
		if filepath.Dir(src) == filepath.Clean(destDir) {
			if move {
				continue
			}
			// A copy beside the original gets a name of its own.
			target = freeName(destDir, name, copyName)
		}
		if info.IsDir() && fsys.Within(filepath.Clean(destDir), src) {
			o.fail(errors.New("shell: " + name + " cannot go into itself"))
			continue
		}
		o.place(src, target, info, move, renames, i+1 < len(sources))
		if renames {
			o.files.Add(1)
		}
		o.tell(name, false)
	}
	return o.result()
}

// sameDevice reports whether every source is on the file system of dir.
func sameDevice(sources []string, dir string) bool {
	var st syscall.Stat_t
	if syscall.Stat(dir, &st) != nil {
		return false
	}
	dev := st.Dev
	for _, s := range sources {
		if syscall.Lstat(s, &st) != nil || st.Dev != dev {
			return false
		}
	}
	return true
}

// place puts a source at a target: copied, or moved. What is at the
// target already is asked about.
func (o *op) place(src, target string, info os.FileInfo, move, quick, more bool) {
	if was, err := os.Lstat(target); err == nil {
		both := info.IsDir() && was.IsDir()
		c := Conflict{Source: src, Target: target, Dir: both, More: more,
			SourceSize: info.Size(), TargetSize: was.Size(),
			SourceTime: info.ModTime().UnixNano(), TargetTime: was.ModTime().UnixNano()}
		switch o.resolve(c) {
		case AnswerCancel:
			o.cancel()
			return
		case AnswerSkip:
			o.skip(src, quick)
			return
		case AnswerKeepBoth:
			target = freeName(filepath.Dir(target), filepath.Base(target), numberName)
		case AnswerReplace:
			if both {
				o.merge(src, target, info, move, quick)
				return
			}
			if os.SameFile(info, was) {
				return
			}
			if info.IsDir() || was.IsDir() {
				// One kind in place of the other: nothing to write over.
				if err := removeAll(target); err != nil {
					o.fail(err)
					return
				}
			}
		}
	}
	if move {
		err := os.Rename(src, target)
		if err == nil {
			return
		}
		if !errors.Is(err, syscall.EXDEV) {
			o.fail(err)
			return
		}
	}
	if err := o.copyTree(src, target, info); err != nil {
		if o.ctx.Err() == nil {
			o.fail(err)
		}
		return
	}
	if move && o.ctx.Err() == nil {
		// Moved to another file system: copied whole, and only then gone
		// from where it was.
		if err := removeAll(src); err != nil {
			o.fail(err)
		}
	}
}

// skip counts a source left where it is as done.
func (o *op) skip(src string, quick bool) {
	if quick {
		return
	}
	_ = filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		o.files.Add(1)
		if d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				o.bytes.Add(info.Size())
			}
		}
		return nil
	})
}

// merge puts what a directory holds into one that is there already.
func (o *op) merge(src, target string, info os.FileInfo, move, quick bool) {
	entries, err := os.ReadDir(src)
	if err != nil {
		o.fail(err)
		return
	}
	if !quick {
		o.files.Add(1)
	}
	for i, e := range entries {
		if o.ctx.Err() != nil {
			return
		}
		child, err := e.Info()
		if err != nil {
			o.fail(err)
			continue
		}
		o.place(filepath.Join(src, e.Name()), filepath.Join(target, e.Name()), child, move, quick, i+1 < len(entries))
	}
	if move && o.ctx.Err() == nil {
		// Empty now, unless something of it was skipped.
		_ = os.Remove(src)
	}
}

// copyTree copies a file, a link or a directory with what it holds.
func (o *op) copyTree(src, target string, info os.FileInfo) error {
	if o.ctx.Err() != nil {
		return ErrCanceled
	}
	o.files.Add(1)
	o.tell(filepath.Base(src), false)
	mode := info.Mode()
	switch {
	case mode&os.ModeSymlink != 0:
		to, err := os.Readlink(src)
		if err != nil {
			return err
		}
		_ = os.Remove(target)
		return os.Symlink(to, target)
	case mode.IsDir():
		// Writable while it is filled, whatever the original is.
		if err := os.Mkdir(target, mode.Perm()|0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			child, err := e.Info()
			if err != nil {
				o.fail(err)
				continue
			}
			if err := o.copyTree(filepath.Join(src, e.Name()), filepath.Join(target, e.Name()), child); err != nil {
				if o.ctx.Err() != nil {
					return ErrCanceled
				}
				o.fail(err)
			}
		}
		_ = os.Chmod(target, mode.Perm())
		_ = os.Chtimes(target, time.Time{}, info.ModTime())
		return nil
	case mode.IsRegular():
		return o.copyFile(src, target, info)
	}
	// A pipe, a socket or a device: nothing of it is a file to copy.
	return errors.New("shell: " + filepath.Base(src) + " is no file that can be copied")
}

// copyChunk is how much of a file is copied between two looks at whether
// the operation was given up.
const copyChunk = 4 << 20

// copyFile copies a file's content, mode and time. It is written under
// another name beside the target and takes the target's name when whole:
// a copy cut short leaves nothing in the place of what was there.
func (o *op) copyFile(src, target string, info os.FileInfo) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	part := filepath.Join(filepath.Dir(target), "."+filepath.Base(target)+".part"+strconv.FormatUint(o.id, 36))
	out, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			out.Close()
			os.Remove(part)
		}
	}()
	size := info.Size()
	if unix.IoctlFileClone(int(out.Fd()), int(in.Fd())) == nil {
		// The file system shares the content: copied at once.
		o.bytes.Add(size)
	} else {
		for {
			if o.ctx.Err() != nil {
				return ErrCanceled
			}
			n, cerr := io.CopyN(out, in, copyChunk)
			o.bytes.Add(n)
			o.tell("", false)
			if cerr == io.EOF {
				break
			}
			if cerr != nil {
				return cerr
			}
		}
	}
	if err = out.Chmod(info.Mode().Perm()); err != nil && !errors.Is(err, os.ErrPermission) && !errors.Is(err, syscall.ENOTSUP) {
		return err
	}
	if err = out.Close(); err != nil {
		return err
	}
	_ = os.Chtimes(part, time.Time{}, info.ModTime())
	return os.Rename(part, target)
}

// copyName and numberName are how a name that is taken is told from the
// one there: the first of a copy made beside its original.
func copyName(name string, n int, file bool) string {
	stem, ext := splitName(name, file)
	if n == 1 {
		return stem + " (copy)" + ext
	}
	return stem + " (copy " + strconv.Itoa(n) + ")" + ext
}

func numberName(name string, n int, file bool) string { return numbered(name, n, file) }

// numbered is a name with a number before its extension: "name (2).txt",
// and the name itself for 1.
func numbered(name string, n int, file bool) string {
	if n <= 1 {
		return name
	}
	stem, ext := splitName(name, file)
	return stem + " (" + strconv.Itoa(n) + ")" + ext
}

// splitName takes a file's extension off its name: both of a name such
// as "notes.tar.gz", and none of a directory's.
func splitName(name string, file bool) (stem, ext string) {
	if !file {
		return name, ""
	}
	ext = filepath.Ext(name)
	if ext == name {
		return name, ""
	}
	stem = strings.TrimSuffix(name, ext)
	if strings.HasSuffix(stem, ".tar") && len(stem) > 4 {
		stem, ext = stem[:len(stem)-4], ".tar"+ext
	}
	return stem, ext
}

// freeName is a name no entry of a directory has, made of one that is
// taken.
func freeName(dir, name string, vary func(string, int, bool) string) string {
	file := true
	if info, err := os.Lstat(filepath.Join(dir, name)); err == nil {
		file = !info.IsDir()
	}
	for n := 1; ; n++ {
		path := filepath.Join(dir, vary(name, n, file))
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) || n > 9999 {
			return path
		}
	}
}

func remove(owner Window, paths []string, permanent bool) error {
	if len(paths) == 0 {
		return nil
	}
	kind := OpTrash
	if permanent {
		kind = OpDelete
	}
	o := newOp(kind, "")
	defer o.cancel()
	defer o.tell("", true)
	o.count.Store(int64(len(paths)))
	// What has no trash to go to is asked about once.
	forGood, asked := false, false
	for _, path := range paths {
		if o.ctx.Err() != nil {
			break
		}
		name := filepath.Base(path)
		o.tell(name, false)
		var err error
		if permanent {
			err = removeAll(path)
		} else if err = toTrash(path); errors.Is(err, errNoTrash) {
			if !asked {
				asked = true
				forGood = host.DeleteForGood != nil && host.DeleteForGood(name)
			}
			if !forGood {
				o.cancel()
				break
			}
			err = removeAll(path)
		}
		if err != nil {
			o.fail(err)
		}
		o.files.Add(1)
	}
	return o.result()
}

// renameNew gives a file another path, unless something has it.
func renameNew(from, to string) error {
	err := unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, unix.EEXIST):
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: os.ErrExist}
	case errors.Is(err, unix.EINVAL), errors.Is(err, unix.ENOSYS), errors.Is(err, unix.ENOTSUP):
		// A file system that cannot say no: looked at first.
		if _, serr := os.Lstat(to); serr == nil {
			return &os.LinkError{Op: "rename", Old: from, New: to, Err: os.ErrExist}
		}
		return os.Rename(from, to)
	}
	return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
}

func rename(owner Window, path, newName string) error {
	if newName == "" || newName == "." || newName == ".." || strings.ContainsAny(newName, "/\x00") {
		return errors.New("shell: “" + newName + "” is no name a file can have")
	}
	to := filepath.Join(filepath.Dir(path), newName)
	if to == path {
		return nil
	}
	a, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if b, err := os.Lstat(to); err == nil {
		if os.SameFile(a, b) {
			// The same file under a name that differs in case alone, on a
			// file system that takes them for one.
			return os.Rename(path, to)
		}
		return errors.New("shell: there is a “" + newName + "” here already")
	}
	if err := renameNew(path, to); err != nil {
		if errors.Is(err, os.ErrExist) {
			return errors.New("shell: there is a “" + newName + "” here already")
		}
		return err
	}
	return nil
}

func newFolder(dir, name string) (string, error) {
	for n := 1; n < 10000; n++ {
		path := filepath.Join(dir, numbered(name, n, false))
		err := os.Mkdir(path, 0o777)
		if err == nil {
			return path, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	return "", os.ErrExist
}

func newFile(dir, name string) (string, error) {
	for n := 1; n < 10000; n++ {
		path := filepath.Join(dir, numbered(name, n, true))
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
		if err == nil {
			return path, f.Close()
		}
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	return "", os.ErrExist
}

// properties: the desktop has no window of a file's properties for a
// program to show; this program shows its own, of what Describe tells.
func properties(Window, []string) error { return ErrUnsupported }

func describe(path string) (Details, error) {
	var st unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, path, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_BASIC_STATS|unix.STATX_BTIME, &st); err != nil {
		return Details{}, &fs.PathError{Op: "stat", Path: path, Err: err}
	}
	d := Details{Size: int64(st.Size)}
	if st.Mode&unix.S_IFMT == unix.S_IFLNK {
		d.Target, _ = os.Readlink(path)
		var to unix.Statx_t
		if unix.Statx(unix.AT_FDCWD, path, 0, unix.STATX_BASIC_STATS|unix.STATX_BTIME, &to) == nil {
			st = to
			d.Size = int64(st.Size)
		}
	}
	d.Dir = st.Mode&unix.S_IFMT == unix.S_IFDIR
	d.Mode = fs.FileMode(st.Mode & 0o777).String()[1:]
	d.Modified = st.Mtime.Sec*1e9 + int64(st.Mtime.Nsec)
	d.Accessed = st.Atime.Sec*1e9 + int64(st.Atime.Nsec)
	if st.Mask&unix.STATX_BTIME != 0 && st.Btime.Sec > 0 {
		d.Created = st.Btime.Sec*1e9 + int64(st.Btime.Nsec)
	}
	d.Owner = strconv.FormatUint(uint64(st.Uid), 10)
	if u, err := user.LookupId(d.Owner); err == nil {
		d.Owner = u.Username
	}
	d.Group = strconv.FormatUint(uint64(st.Gid), 10)
	if g, err := user.LookupGroupId(d.Group); err == nil {
		d.Group = g.Name
	}
	d.MIME = typeOf(path)
	if have() {
		d.Kind = capitalize(takeStr(gContentTypeGetDescription(cs(d.MIME))))
	}
	d.Volume = fsys.MountPoint(path)
	for _, m := range fsys.Mounts() {
		if m.Point == d.Volume {
			d.FileSystem = m.FileSystem
		}
	}
	var sf unix.Statfs_t
	if unix.Statfs(path, &sf) == nil {
		d.Total = int64(sf.Blocks) * sf.Bsize
		d.Free = int64(sf.Bavail) * sf.Bsize
	}
	return d, nil
}

func measure(path string, stop <-chan struct{}, progress func(int, int64)) (files int, bytes int64) {
	last := time.Now()
	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		select {
		case <-stop:
			return filepath.SkipAll
		default:
		}
		if err != nil {
			return nil
		}
		if p != path {
			files++
		}
		if d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				bytes += info.Size()
			}
		}
		if progress != nil && time.Since(last) > 150*time.Millisecond {
			last = time.Now()
			progress(files, bytes)
		}
		return nil
	})
	return files, bytes
}

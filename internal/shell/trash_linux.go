package shell

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"myfiles/internal/fsys"
)

// The trash is the desktops' own, as the freedesktop Trash Specification
// lays it out, so that what is deleted here is in the trash of every
// other file manager and the other way around. A trash is a directory
// with two in it: "files" holds what was deleted, under names that are
// free there, and "info" a note for each, "<name>.trashinfo", with the
// path it had and when it was deleted. The user has one at home; a file
// of another file system goes to a trash on that file system, at the top
// of it (".Trash/<uid>" where an administrator made one for everybody,
// else ".Trash-<uid>"), because moving it home would copy it.

// errNoTrash is returned for a file whose file system has no trash and
// can be given none.
var errNoTrash = errors.New("shell: there is no trash where the file is")

// homeTrash is the user's own trash.
func homeTrash() string {
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		data = filepath.Join(fsys.Home(), ".local", "share")
	}
	return filepath.Join(data, "Trash")
}

// devOf is the file system a path is on, by the nearest directory above
// it that is there.
func devOf(path string) (uint64, bool) {
	for {
		var st syscall.Stat_t
		if err := syscall.Lstat(path, &st); err == nil {
			return uint64(st.Dev), true
		}
		parent := filepath.Dir(path)
		if parent == path {
			return 0, false
		}
		path = parent
	}
}

// topOf is the top directory of the file system a directory is on: the
// highest one above it that is on the same.
func topOf(dir string) string {
	dev, ok := devOf(dir)
	if !ok {
		return ""
	}
	for {
		parent := filepath.Dir(dir)
		if parent == dir {
			return dir
		}
		var st syscall.Stat_t
		if syscall.Lstat(parent, &st) != nil || uint64(st.Dev) != dev {
			return dir
		}
		dir = parent
	}
}

// trashFor is the trash a file goes to, and the top directory the notes
// of that trash tell paths from: "" for the user's own, whose notes tell
// them whole. make creates the trash where there is none yet.
func trashFor(path string, make bool) (trash, top string, err error) {
	home := homeTrash()
	dir := filepath.Dir(path)
	fileDev, ok1 := devOf(dir)
	homeDev, ok2 := devOf(home)
	if !ok1 || !ok2 {
		return "", "", errNoTrash
	}
	if fileDev == homeDev {
		if make {
			if err := makeTrash(home); err != nil {
				return "", "", errNoTrash
			}
		}
		return home, "", nil
	}
	top = topOf(dir)
	if top == "" {
		return "", "", errNoTrash
	}
	uid := strconv.Itoa(os.Getuid())
	// One an administrator made for all users: a directory, no link, that
	// only a file's owner deletes from.
	shared := filepath.Join(top, ".Trash")
	if info, err := os.Lstat(shared); err == nil && info.IsDir() && info.Mode()&os.ModeSticky != 0 {
		own := filepath.Join(shared, uid)
		if !make || makeTrash(own) == nil {
			if _, err := os.Stat(own); err == nil {
				return own, top, nil
			}
		}
	}
	own := filepath.Join(top, ".Trash-"+uid)
	if make {
		if err := makeTrash(own); err != nil {
			return "", "", errNoTrash
		}
	}
	return own, top, nil
}

func makeTrash(dir string) error {
	if err := os.MkdirAll(filepath.Join(dir, "files"), 0o700); err != nil {
		return err
	}
	return os.MkdirAll(filepath.Join(dir, "info"), 0o700)
}

// escapePath writes a path as a note of the trash holds it: as in a URL,
// its slashes kept.
func escapePath(path string) string {
	return (&url.URL{Path: path}).EscapedPath()
}

// toTrash moves a file to the trash of its file system.
func toTrash(path string) error {
	if _, err := os.Lstat(path); err != nil {
		return err
	}
	dir, top, err := trashFor(path, true)
	if err != nil {
		return err
	}
	if fsys.Within(path, dir) {
		return errors.New("shell: " + filepath.Base(path) + " is in the trash already")
	}
	noted := path
	if top != "" {
		rel, err := filepath.Rel(top, path)
		if err != nil {
			return errNoTrash
		}
		noted = rel
	}
	note := "[Trash Info]\nPath=" + escapePath(noted) + "\nDeletionDate=" + time.Now().Format("2006-01-02T15:04:05") + "\n"
	base := filepath.Base(path)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	// The note is made first, and only where there is none of its name:
	// it is what reserves the name.
	for n := 1; n < 10000; n++ {
		name := base
		if n > 1 {
			name = stem + "." + strconv.Itoa(n) + ext
		}
		info := filepath.Join(dir, "info", name+".trashinfo")
		f, err := os.OpenFile(info, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return errNoTrash
		}
		_, werr := f.WriteString(note)
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr == nil {
			werr = os.Rename(path, filepath.Join(dir, "files", name))
		}
		if werr != nil {
			os.Remove(info)
			if errors.Is(werr, syscall.EXDEV) {
				return errNoTrash
			}
			return werr
		}
		return nil
	}
	return errNoTrash
}

// trashMounts lists the file systems that may have a trash: the tests
// have none but the user's own.
var trashMounts = fsys.Mounts

// trashes lists the trashes there are: the user's own, and the user's on
// every file system mounted.
func trashes() (dirs, tops []string) {
	seen := map[string]bool{}
	add := func(dir, top string) {
		if seen[dir] {
			return
		}
		if info, err := os.Stat(filepath.Join(dir, "info")); err == nil && info.IsDir() {
			seen[dir] = true
			dirs, tops = append(dirs, dir), append(tops, top)
		}
	}
	add(homeTrash(), "")
	uid := strconv.Itoa(os.Getuid())
	for _, m := range trashMounts() {
		switch m.FileSystem {
		case "proc", "sysfs", "devtmpfs", "devpts", "cgroup", "cgroup2", "overlay", "squashfs", "securityfs",
			"debugfs", "tracefs", "configfs", "bpf", "pstore", "efivarfs", "mqueue", "hugetlbfs", "autofs",
			"binfmt_misc", "fusectl", "nsfs", "fuse.portal", "fuse.gvfsd-fuse", "fuse.snapfuse":
			continue
		}
		add(filepath.Join(m.Point, ".Trash", uid), m.Point)
		add(filepath.Join(m.Point, ".Trash-"+uid), m.Point)
	}
	return dirs, tops
}

func trashFolders() []string {
	// The user's own is there to be watched before anything is in it.
	_ = makeTrash(homeTrash())
	dirs, _ := trashes()
	out := make([]string, 0, len(dirs))
	for _, d := range dirs {
		out = append(out, filepath.Join(d, "files"))
	}
	return out
}

// dirSizes reads the sizes a trash noted of the directories in it: a
// line each, "<bytes> <modified> <name, escaped>".
func dirSizes(trash string) map[string]int64 {
	data, err := os.ReadFile(filepath.Join(trash, "directorysizes"))
	if err != nil {
		return nil
	}
	out := map[string]int64{}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.SplitN(line, " ", 3)
		if len(f) != 3 {
			continue
		}
		size, err := strconv.ParseInt(f[0], 10, 64)
		if err != nil {
			continue
		}
		if name, err := url.PathUnescape(f[2]); err == nil {
			out[name] = size
		}
	}
	return out
}

func trash() ([]TrashItem, error) {
	var out []TrashItem
	dirs, tops := trashes()
	for i, dir := range dirs {
		notes, err := os.ReadDir(filepath.Join(dir, "info"))
		if err != nil {
			continue
		}
		var sizes map[string]int64
		read := false
		for _, n := range notes {
			name, ok := strings.CutSuffix(n.Name(), ".trashinfo")
			if !ok {
				continue
			}
			kept := filepath.Join(dir, "files", name)
			info, err := os.Lstat(kept)
			if err != nil {
				// A note of nothing: left over.
				continue
			}
			was, when := readNote(filepath.Join(dir, "info", n.Name()))
			if was == "" {
				was = name
			}
			if !filepath.IsAbs(was) {
				was = filepath.Join(tops[i], was)
				if tops[i] == "" {
					was = filepath.Join("/", was)
				}
			}
			was = filepath.Clean(was)
			item := TrashItem{Name: filepath.Base(was), From: filepath.Dir(was), Path: kept, Deleted: when, Dir: info.IsDir()}
			if item.Deleted == 0 {
				item.Deleted = info.ModTime().UnixNano()
			}
			if item.Dir {
				if !read {
					sizes, read = dirSizes(dir), true
				}
				item.Size = sizes[name]
			} else {
				item.Size = info.Size()
			}
			out = append(out, item)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Deleted > out[j].Deleted })
	return out, nil
}

// readNote reads where a file of the trash was, and when it was deleted,
// in nanoseconds since 1970.
func readNote(path string) (was string, when int64) {
	for _, kv := range iniGroup(path, "Trash Info") {
		switch kv[0] {
		case "Path":
			if p, err := url.PathUnescape(kv[1]); err == nil {
				was = p
			} else {
				was = kv[1]
			}
		case "DeletionDate":
			if t, err := time.ParseInLocation("2006-01-02T15:04:05", kv[1], time.Local); err == nil {
				when = t.UnixNano()
			}
		}
	}
	return was, when
}

// inTrash takes apart the path of something kept in a trash: the trash,
// and its name there. Paths that are of no trash are refused: nothing
// else is ever deleted or moved by them.
func inTrash(path string) (dir, name string, ok bool) {
	path = filepath.Clean(path)
	files := filepath.Dir(path)
	if filepath.Base(files) != "files" {
		return "", "", false
	}
	dir = filepath.Dir(files)
	dirs, _ := trashes()
	for _, d := range dirs {
		if d == dir {
			return dir, filepath.Base(path), true
		}
	}
	return "", "", false
}

func restoreTrash(paths []string) ([]string, error) {
	var first error
	var out []string
	_, tops := trashes()
	dirs, _ := trashes()
	for _, path := range paths {
		dir, name, ok := inTrash(path)
		if !ok {
			if first == nil {
				first = errors.New("shell: " + path + " is not in the trash")
			}
			continue
		}
		top := ""
		for i, d := range dirs {
			if d == dir {
				top = tops[i]
			}
		}
		note := filepath.Join(dir, "info", name+".trashinfo")
		was, _ := readNote(note)
		if was == "" {
			if first == nil {
				first = errors.New("shell: the trash does not say where " + name + " was")
			}
			continue
		}
		if !filepath.IsAbs(was) {
			was = filepath.Join(top, was)
		}
		was = filepath.Clean(was)
		if err := os.MkdirAll(filepath.Dir(was), 0o755); err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		// Never over what took its place meanwhile.
		to, err := moveNew(path, filepath.Dir(was), filepath.Base(was))
		if err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		os.Remove(note)
		forgetSize(dir, name)
		out = append(out, to)
	}
	return out, first
}

// moveNew moves a file into a directory under a name, or the name with a
// number when it is taken, and returns where it is.
func moveNew(from, dir, name string) (string, error) {
	for n := 1; n < 10000; n++ {
		to := filepath.Join(dir, numbered(name, n, true))
		err := renameNew(from, to)
		if err == nil {
			return to, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	return "", os.ErrExist
}

// forgetSize takes a directory's line out of what a trash notes of
// sizes.
func forgetSize(trash, name string) {
	path := filepath.Join(trash, "directorysizes")
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var kept []string
	changed := false
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.SplitN(line, " ", 3)
		if len(f) == 3 {
			if n, err := url.PathUnescape(f[2]); err == nil && n == name {
				changed = true
				continue
			}
		}
		kept = append(kept, line)
	}
	if changed {
		_ = os.WriteFile(path, []byte(strings.Join(kept, "\n")), 0o600)
	}
}

func deleteTrash(paths []string) error {
	var first error
	for _, path := range paths {
		dir, name, ok := inTrash(path)
		if !ok {
			if first == nil {
				first = errors.New("shell: " + path + " is not in the trash")
			}
			continue
		}
		if err := removeAll(path); err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		os.Remove(filepath.Join(dir, "info", name+".trashinfo"))
		forgetSize(dir, name)
	}
	return first
}

func emptyTrash(Window) error {
	var first error
	dirs, _ := trashes()
	for _, dir := range dirs {
		for _, sub := range [...]string{"files", "info"} {
			entries, err := os.ReadDir(filepath.Join(dir, sub))
			if err != nil {
				continue
			}
			for _, e := range entries {
				if err := removeAll(filepath.Join(dir, sub, e.Name())); err != nil && first == nil {
					first = err
				}
			}
		}
		os.Remove(filepath.Join(dir, "directorysizes"))
	}
	return first
}

// removeAll deletes a file, or a directory with what it holds: those of
// it that may not be written to as well, as what is copied out of a
// read-only place is.
func removeAll(path string) error {
	err := os.RemoveAll(path)
	if err == nil || !errors.Is(err, os.ErrPermission) {
		return err
	}
	_ = filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(p, 0o700)
		}
		return nil
	})
	return os.RemoveAll(path)
}

package index

import (
	"context"
	"hash/fnv"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"

	"myfiles/internal/fsys"
)

// On Linux a drive is a file system mounted somewhere: the root, and the
// other volumes fsys lists. One is mounted inside another, and parts of
// one may be mounted elsewhere again:
//
//   - a walk of a volume stops at every mount point, so each file is in
//     the index of the volume that holds it, once;
//   - a path is the business of the volume mounted nearest above it
//     (holder), whatever other roots it is under;
//   - a path that reaches a volume through a part of it bound elsewhere,
//     as ~/Documents bound from /mnt/shared/Documents, is searched where
//     the volume has it (realPath), and what is found is told of by the
//     path asked with.

// staleAfter is how old an index may be before its drive is read again.
// Nothing tells of all that changes on a drive here: only some of its
// folders are listened to (see watch_linux.go). Reading a drive of some
// millions of files takes seconds while the system has its folders in
// memory, which it has of small drives only (see cache_linux.go), and
// up to a minute or more when it has not, so it is done every couple of
// hours rather than every few minutes.
const staleAfter = 2 * time.Hour

// mountsFor is how long the list of what is mounted is trusted: a search
// asks with every key pressed.
const mountsFor = time.Second

var mountCache struct {
	sync.Mutex
	at     time.Time
	mounts []fsys.Mount
}

func mounts() []fsys.Mount {
	mountCache.Lock()
	defer mountCache.Unlock()
	if mountCache.mounts == nil || time.Since(mountCache.at) > mountsFor {
		mountCache.mounts, mountCache.at = fsys.Mounts(), time.Now()
	}
	return mountCache.mounts
}

// mountOf is the mount nearest above a path: of those at the same point,
// the one mounted last, which is the one that shows.
func mountOf(path string) (fsys.Mount, bool) {
	var best fsys.Mount
	found := false
	for _, m := range mounts() {
		if (!found || len(m.Point) >= len(best.Point)) && fsys.Within(path, m.Point) {
			best, found = m, true
		}
	}
	return best, found
}

// holder is where the file system holding a path is mounted.
func holder(path string) (string, bool) {
	m, ok := mountOf(filepath.Clean(path))
	return m.Point, ok
}

// realPath is a path as the volume holding it names it: a path under a
// part of a volume mounted somewhere becomes the path under the place the
// whole volume is mounted, when it is mounted whole somewhere too. It
// reports false for a path it cannot read.
func realPath(path string) (string, bool) {
	clean := filepath.Clean(path)
	m, ok := mountOf(clean)
	if !ok {
		return path, true
	}
	if m.Within == "/" || m.Point == "/" {
		return path, true
	}
	var whole string
	for _, o := range mounts() {
		if o.Dev == m.Dev && o.FileSystem == m.FileSystem && o.Within == "/" && (whole == "" || len(o.Point) < len(whole)) {
			whole = o.Point
		}
	}
	if whole == "" {
		// Reached this way only: no index has it, which holding tells.
		return path, true
	}
	rest := clean[len(m.Point):]
	return filepath.Clean(whole + m.Within + rest), true
}

// presentRoots are the roots of the volumes there are now.
func presentRoots() []string {
	vols := fsys.Volumes()
	out := make([]string, 0, len(vols))
	for _, v := range vols {
		out = append(out, withSep(v.Root))
	}
	return out
}

func withSep(root string) string {
	if strings.HasSuffix(root, "/") {
		return root
	}
	return root + "/"
}

// localDrives lists the volumes that hold files.
func localDrives() []DriveInfo {
	var out []DriveInfo
	for _, v := range fsys.Volumes() {
		if info, ok := infoOf(v, withSep(v.Root)); ok {
			out = append(out, info)
		}
	}
	return out
}

// driveInfo tells of the volume of a root, or of a folder to index as
// one.
func driveInfo(root string) (DriveInfo, bool) {
	root = withSep(filepath.Clean(root))
	clean := filepath.Clean(root)
	for _, v := range fsys.Volumes() {
		if v.Root == clean {
			return infoOf(v, root)
		}
	}
	// A folder: of the file system it is on, but never taken up unasked.
	info := DriveInfo{Root: root}
	st, err := os.Stat(clean)
	if err != nil || !st.IsDir() {
		return info, false
	}
	if m, ok := mountOf(clean); ok {
		info.FileSystem = m.FileSystem
	}
	info.Serial = serialOf(clean)
	return info, true
}

func infoOf(v fsys.Volume, root string) (DriveInfo, bool) {
	if !v.Ready {
		return DriveInfo{}, false
	}
	info := DriveInfo{Root: root, FileSystem: v.FileSystem, Serial: serialOf(v.Root)}
	info.Fixed = v.Kind == fsys.VolumeFixed
	return info, true
}

// serialOf tells one file system from another that may be mounted at the
// same place later: by what the file system says it is, which for those
// on disks comes of the identifier it was made with.
func serialOf(path string) uint32 {
	h := fnv.New32a()
	var st unix.Statfs_t
	if unix.Statfs(path, &st) == nil && (st.Fsid.Val[0] != 0 || st.Fsid.Val[1] != 0) {
		h.Write([]byte(strconv.FormatInt(int64(st.Fsid.Val[0]), 16) + ":" + strconv.FormatInt(int64(st.Fsid.Val[1]), 16)))
	} else if m, ok := mountOf(path); ok {
		h.Write([]byte(m.Device))
	}
	if s := h.Sum32(); s != 0 {
		return s
	}
	return 1
}

// readDrive reads all a volume holds, folder by folder.
func readDrive(ctx context.Context, info DriveInfo, seen *atomic.Int64, sc *Scratch, rules *Rules) ([]*Scan, uint64, bool, error) {
	scans, rootID, err := Walk(ctx, info.Root, WalkOptions{Progress: seen, Scratch: sc, Skip: skipOf(info.Root, rules)})
	return scans, rootID, false, err
}

// unread tells the folders the program leaves unread whatever the rules,
// unless a rule names the very folder. They are few, and hold nothing a
// search for files is after:
//
//   - /proc, /sys, /dev and /run, where the kernel and the running system
//     show themselves. They are file systems of their own wherever the
//     system is up, and so not walked into anyway; this covers the rest,
//     as a root looked at from outside;
//   - the trash: ~/.local/share/Trash, and .Trash and .Trash-<user> at
//     the top of a volume, whose files show in the Trash and nowhere else;
//   - lost+found at the top of a volume;
//   - the layers containers are put together of: every folder a mounted
//     overlay names as a layer, the folder the layers of one overlay
//     share, and the folder several overlays are mounted in. A layer
//     store holds each file of each image once more, by the hundred
//     thousand.
//
// What else is big and not the user's (caches, package stores) is left to
// the rules of a first run, which the user sees and may change.
func unread() func(path string) bool {
	paths := map[string]bool{"/proc": true, "/sys": true, "/dev": true, "/run": true}
	if home, err := os.UserHomeDir(); err == nil {
		data := os.Getenv("XDG_DATA_HOME")
		if data == "" {
			data = filepath.Join(home, ".local", "share")
		}
		paths[filepath.Join(data, "Trash")] = true
	}
	tops := map[string]bool{}
	for _, m := range mounts() {
		tops[m.Point] = true
	}
	for _, p := range layerStores() {
		paths[p] = true
	}
	return func(path string) bool {
		if paths[path] {
			return true
		}
		i := strings.LastIndexByte(path, '/')
		if i < 0 {
			return false
		}
		name := path[i+1:]
		if name == "lost+found" || name == ".Trash" || strings.HasPrefix(name, ".Trash-") {
			top := path[:i]
			if top == "" {
				top = "/"
			}
			return tops[top]
		}
		return false
	}
}

// layerStores are the folders mounted overlays are made of, and those
// they are mounted in by the several.
func layerStores() []string {
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil
	}
	var out []string
	held := map[string]int{}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		dash := 6
		for dash < len(f) && f[dash] != "-" {
			dash++
		}
		if dash+3 >= len(f) || f[dash+1] != "overlay" {
			continue
		}
		held[filepath.Dir(f[4])]++
		var layers []string
		for _, opt := range strings.Split(f[dash+3], ",") {
			name, value, _ := strings.Cut(opt, "=")
			switch name {
			case "lowerdir", "upperdir", "workdir":
				for _, dir := range strings.Split(value, ":") {
					if strings.HasPrefix(dir, "/") {
						layers = append(layers, filepath.Clean(dir))
					}
				}
			}
		}
		out = append(out, layers...)
		// The folder the layers are kept in: what all of them are under,
		// when that is a folder of layers and not the root of everything.
		if len(layers) > 1 {
			common := filepath.Dir(layers[0])
			for _, l := range layers[1:] {
				for common != "/" && !fsys.Within(l, common) {
					common = filepath.Dir(common)
				}
			}
			if strings.Count(common, "/") >= 3 {
				out = append(out, common)
			}
		}
	}
	for dir, n := range held {
		if n > 1 && strings.Count(dir, "/") >= 2 {
			out = append(out, dir)
		}
	}
	return out
}

// statPath is a file as it is now, by its path: false for one that is
// not there.
func statPath(path string) (Change, bool) {
	p, err := unix.BytePtrFromString(path)
	if err != nil {
		return Change{}, false
	}
	var st unix.Statx_t
	if statx(unix.AT_FDCWD, p, unix.AT_SYMLINK_NOFOLLOW, &st) != nil {
		return Change{}, false
	}
	c := Change{Name: filepath.Base(path)}
	c.Entry = entryOf(unix.AT_FDCWD, p, c.Name[0], &st)
	return c, true
}

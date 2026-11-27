package fsys

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// Mount is a file system mounted somewhere, as /proc/self/mountinfo
// tells of it.
type Mount struct {
	// Point is where it is mounted, and Within the directory of the file
	// system that is: "/" for all of it, another for a part bound
	// somewhere.
	Point, Within string
	// Device is what it is on, as "/dev/nvme0n1p2" or "server:/export",
	// and Dev the numbers the kernel knows that by, as "259:5".
	Device, Dev string
	FileSystem  string
	ReadOnly    bool
}

// Mounts lists what is mounted, in the order mounted: every file system,
// those of the kernel's own among them.
func Mounts() []Mount {
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil
	}
	var out []Mount
	for _, line := range strings.Split(string(data), "\n") {
		// 36 35 98:0 /mnt1 /mnt2 rw,noatime master:1 - ext3 /dev/root rw
		f := strings.Fields(line)
		if len(f) < 10 {
			continue
		}
		dash := 6
		for dash < len(f) && f[dash] != "-" {
			dash++
		}
		if dash+2 >= len(f) {
			continue
		}
		m := Mount{Point: unescapeMount(f[4]), Within: unescapeMount(f[3]), Dev: f[2],
			FileSystem: f[dash+1], Device: unescapeMount(f[dash+2])}
		for _, o := range strings.Split(f[5], ",") {
			if o == "ro" {
				m.ReadOnly = true
			}
		}
		out = append(out, m)
	}
	return out
}

// unescapeMount reads the octal escapes mountinfo writes spaces and the
// like as: "\040".
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b = append(b, byte(v))
				i += 3
				continue
			}
		}
		b = append(b, s[i])
	}
	return string(b)
}

// MountPoint is where the file system holding a path is mounted: the
// longest mount point the path is under.
func MountPoint(path string) string {
	best := "/"
	for _, m := range Mounts() {
		if len(m.Point) > len(best) && Within(path, m.Point) {
			best = m.Point
		}
	}
	return best
}

// The file systems that hold no files of the user's: the kernel's own
// views of itself, memory, images mounted to run programs from, and the
// layers of containers.
var pseudoFS = map[string]bool{
	"proc": true, "sysfs": true, "devtmpfs": true, "devpts": true, "tmpfs": true, "ramfs": true,
	"cgroup": true, "cgroup2": true, "securityfs": true, "pstore": true, "efivarfs": true, "bpf": true,
	"tracefs": true, "debugfs": true, "configfs": true, "fusectl": true, "mqueue": true, "hugetlbfs": true,
	"autofs": true, "binfmt_misc": true, "nsfs": true, "rpc_pipefs": true, "overlay": true, "squashfs": true,
	"selinuxfs": true, "fuse.portal": true, "fuse.gvfsd-fuse": true, "fuse.snapfuse": true, "nfsd": true,
	"fuse.lxcfs": true, "erofs": true, "swap": true, "rootfs": true, "sockfs": true, "pipefs": true,
}

// networkFS are the file systems of other machines.
func networkFS(fs string) bool {
	switch fs {
	case "nfs", "nfs4", "cifs", "smb3", "smbfs", "9p", "afs", "ceph", "davfs", "fuse.sshfs", "fuse.rclone", "fuse.davfs2", "virtiofs":
		return true
	}
	return false
}

// shown reports whether a mount is a volume of the user's rather than a
// part of the system: on a disk or another machine, and not where the
// system keeps what it starts from.
func (m *Mount) shown() bool {
	if pseudoFS[m.FileSystem] {
		return false
	}
	if !strings.HasPrefix(m.Device, "/dev/") && !networkFS(m.FileSystem) && !strings.HasPrefix(m.FileSystem, "fuse") {
		return false
	}
	if strings.HasPrefix(m.Device, "/dev/loop") && !removablePoint(m.Point) {
		return false
	}
	for _, sys := range []string{"/boot", "/proc", "/sys", "/dev", "/snap", "/var/lib/docker", "/var/lib/containers", "/var/snap", "/nix"} {
		if Within(m.Point, sys) {
			return false
		}
	}
	if Within(m.Point, "/run") && !removablePoint(m.Point) && !strings.Contains(m.Point, "/gvfs") {
		return false
	}
	return true
}

// removablePoint tells the places the desktops mount what is plugged in.
func removablePoint(point string) bool {
	return Within(point, "/media") || Within(point, "/run/media")
}

// Volumes lists the file systems mounted that hold the user's files: the
// root, the other disks and their partitions, what is plugged in, and
// what other machines share. A file system mounted in several places is
// listed once, where all of it is; one of which only parts are mounted,
// as a folder of it bound over one of the user's, not at all.
func Volumes() []Volume {
	mounts := Mounts()
	// The last mount on a point is the one that shows there.
	over := map[string]int{}
	for i, m := range mounts {
		over[m.Point] = i
	}
	labels := diskLabels()
	seen := map[string]int{}
	var out []Volume
	for i, m := range mounts {
		if over[m.Point] != i || !m.shown() {
			continue
		}
		if m.Within != "/" && m.Point != "/" {
			continue
		}
		if at, dup := seen[m.Dev]; dup {
			// The same file system again: the shorter path names it.
			if len(m.Point) >= len(out[at].Root) {
				continue
			}
			out[at].Root, out[at].Name = m.Point, m.Point
			continue
		}
		v := Volume{Root: m.Point, Name: m.Point, FileSystem: m.FileSystem, Device: m.Device, Ready: true}
		switch {
		case networkFS(m.FileSystem):
			v.Kind = VolumeNetwork
		case m.FileSystem == "iso9660" || m.FileSystem == "udf":
			v.Kind = VolumeOptical
		case removablePoint(m.Point) || removableDisk(m.Dev):
			v.Kind = VolumeRemovable
		}
		if dev, err := filepath.EvalSymlinks(m.Device); err == nil {
			v.Label = labels[dev]
		}
		if v.Label == "" && v.Kind != VolumeFixed && m.Point != "/" {
			// What is plugged in is mounted under its name.
			v.Label = Base(m.Point)
		}
		seen[m.Dev] = len(out)
		out = append(out, v)
	}
	for i := range out {
		var st unix.Statfs_t
		if unix.Statfs(out[i].Root, &st) == nil {
			out[i].Total = int64(st.Blocks) * st.Bsize
			out[i].Free = int64(st.Bavail) * st.Bsize
		} else {
			out[i].Ready = false
		}
	}
	// The root first, then by path.
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].Root == "/") != (out[j].Root == "/") {
			return out[i].Root == "/"
		}
		return out[i].Root < out[j].Root
	})
	return out
}

// diskLabels are the names the partitions were given, by their devices.
func diskLabels() map[string]string {
	const dir = "/dev/disk/by-label"
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	out := make(map[string]string, len(entries))
	for _, e := range entries {
		if dev, err := filepath.EvalSymlinks(filepath.Join(dir, e.Name())); err == nil {
			out[dev] = unescapeLabel(e.Name())
		}
	}
	return out
}

// unescapeLabel reads the escapes udev writes in a label's file name:
// "\x20" for a space.
func unescapeLabel(s string) string {
	if !strings.Contains(s, `\x`) {
		return s
	}
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && s[i+1] == 'x' {
			if v, err := strconv.ParseUint(s[i+2:i+4], 16, 8); err == nil {
				b = append(b, byte(v))
				i += 3
				continue
			}
		}
		b = append(b, s[i])
	}
	return string(b)
}

// removableDisk reports whether the disk of a device, by its numbers,
// says it can be taken out.
func removableDisk(dev string) bool {
	path, err := filepath.EvalSymlinks("/sys/dev/block/" + dev)
	if err != nil {
		return false
	}
	if _, err := os.Stat(filepath.Join(path, "partition")); err == nil {
		path = filepath.Dir(path)
	}
	data, err := os.ReadFile(filepath.Join(path, "removable"))
	return err == nil && strings.TrimSpace(string(data)) == "1"
}

// userDirs are the user's folders as the desktop names them in
// ~/.config/user-dirs.dirs, by their names there: "DOWNLOAD", "DESKTOP".
func userDirs() map[string]string {
	home := Home()
	out := map[string]string{}
	config := os.Getenv("XDG_CONFIG_HOME")
	if config == "" {
		config = filepath.Join(home, ".config")
	}
	data, _ := os.ReadFile(filepath.Join(config, "user-dirs.dirs"))
	for _, line := range strings.Split(string(data), "\n") {
		// XDG_DOWNLOAD_DIR="$HOME/Downloads"
		line = strings.TrimSpace(line)
		name, value, ok := strings.Cut(line, "=")
		if !ok || !strings.HasPrefix(name, "XDG_") || !strings.HasSuffix(name, "_DIR") {
			continue
		}
		value = strings.Trim(value, `"`)
		switch {
		case value == "$HOME" || strings.HasPrefix(value, "$HOME/"):
			value = home + value[len("$HOME"):]
		case !strings.HasPrefix(value, "/"):
			continue
		}
		value = filepath.Clean(value)
		if value == home {
			// How the desktop says the user has no such folder.
			continue
		}
		out[name[len("XDG_"):len(name)-len("_DIR")]] = value
	}
	for name, dir := range map[string]string{"DESKTOP": "Desktop", "DOWNLOAD": "Downloads", "DOCUMENTS": "Documents",
		"PICTURES": "Pictures", "MUSIC": "Music", "VIDEOS": "Videos", "TEMPLATES": "Templates", "PUBLICSHARE": "Public"} {
		if out[name] == "" && len(data) == 0 {
			out[name] = filepath.Join(home, dir)
		}
	}
	return out
}

// Places lists the user's folders a sidebar shows, those that exist.
func Places() []Place {
	home := Home()
	dirs := userDirs()
	out := []Place{{Kind: PlaceHome, Name: Base(home), Path: home}}
	for _, p := range []struct {
		kind PlaceKind
		name string
	}{
		{PlaceDesktop, "DESKTOP"}, {PlaceDownloads, "DOWNLOAD"}, {PlaceDocuments, "DOCUMENTS"},
		{PlacePictures, "PICTURES"}, {PlaceMusic, "MUSIC"}, {PlaceVideos, "VIDEOS"},
	} {
		path := dirs[p.name]
		if path == "" {
			continue
		}
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			out = append(out, Place{Kind: p.kind, Name: Base(path), Path: path})
		}
	}
	return out
}

// PlaceOf tells which of the user's folders a path is, and false for
// another.
func PlaceOf(path string) (PlaceKind, bool) {
	if path == Home() {
		return PlaceHome, true
	}
	for name, dir := range userDirs() {
		if dir != path {
			continue
		}
		switch name {
		case "DESKTOP":
			return PlaceDesktop, true
		case "DOWNLOAD":
			return PlaceDownloads, true
		case "DOCUMENTS":
			return PlaceDocuments, true
		case "PICTURES":
			return PlacePictures, true
		case "MUSIC":
			return PlaceMusic, true
		case "VIDEOS":
			return PlaceVideos, true
		}
	}
	return 0, false
}

// knownFolders are the names "shell:" paths take, in lower case, with the
// desktop's name for each.
var knownFolders = map[string]string{
	"desktop": "DESKTOP", "downloads": "DOWNLOAD", "personal": "DOCUMENTS", "documents": "DOCUMENTS",
	"my pictures": "PICTURES", "pictures": "PICTURES", "my music": "MUSIC", "music": "MUSIC",
	"my video": "VIDEOS", "videos": "VIDEOS", "templates": "TEMPLATES", "public": "PUBLICSHARE",
}

// KnownFolder is the path of a folder by the name "shell:" paths give
// it, as "shell:Downloads", and false for names it does not know.
func KnownFolder(name string) (string, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	switch name {
	case "profile", "home":
		return Home(), true
	}
	if dir := userDirs()[knownFolders[name]]; dir != "" {
		return dir, true
	}
	return "", false
}

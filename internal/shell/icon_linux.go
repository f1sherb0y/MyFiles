package shell

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"myfiles/internal/fsys"
)

// The places that are no paths.
const placeRecycleBin, placeComputer, placeNetwork, placeLinux = "::trash", "::computer", "::network", "::linux"

// appPrefix starts the Path of a Program: what follows is the ID of its
// desktop entry.
const appPrefix = "::app:"

// The type of what is no file, and of files nothing is known of.
const (
	mimeDir     = "inode/directory"
	mimeUnknown = "application/octet-stream"
)

// typeByName is the content type a file's name tells, without looking at
// the file: what its extension says, or its whole name, as "Makefile".
func typeByName(name string) string {
	if !have() {
		return mimeUnknown
	}
	return takeStr(gContentTypeGuess(cs(name), nil, 0, nil))
}

// typeOf is the content type of a file as the system finds it, by its
// name and its first bytes: inode/directory for a directory. Of what is
// not there it is what the name tells.
func typeOf(path string) string {
	if !have() {
		return mimeUnknown
	}
	f := gFileNewForPath(cs(path))
	info := gFileQueryInfo(f, cs("standard::content-type"), 0, 0, nil)
	gObjectUnref(f)
	if info == 0 {
		return typeByName(filepath.Base(path))
	}
	defer gObjectUnref(info)
	if t := goStr(gFileInfoGetContentType(info)); t != "" {
		return t
	}
	return mimeUnknown
}

// typeIcons are the names of the icons of a content type, the most
// particular first: "text-x-go", "text-x-generic".
func typeIcons(mime string) []string {
	if !have() {
		return nil
	}
	icon := gContentTypeGetIcon(cs(mime))
	if icon == 0 {
		return nil
	}
	defer gObjectUnref(icon)
	names := strv(gThemedIconGetNames(icon))
	out := make([]string, 0, len(names)+1)
	for _, n := range names {
		// The symbolic ones are drawn in one colour, for toolbars.
		if !strings.HasSuffix(n, "-symbolic") {
			out = append(out, n)
		}
	}
	return out
}

// The user's folders the desktop draws with icons of their own, by what
// fsys calls them.
var placeIcons = map[fsys.PlaceKind][]string{
	fsys.PlaceHome:      {"user-home", "folder-home"},
	fsys.PlaceDesktop:   {"user-desktop", "folder-desktop"},
	fsys.PlaceDownloads: {"folder-download", "folder-downloads"},
	fsys.PlaceDocuments: {"folder-documents"},
	fsys.PlacePictures:  {"folder-pictures"},
	fsys.PlaceMusic:     {"folder-music"},
	fsys.PlaceVideos:    {"folder-videos"},
}

// ownNames are the names of the user's own folders, which have icons of
// their own, and when they were read.
var ownNames struct {
	sync.Mutex
	names map[string]bool
}

func ownFolderName(name string) bool {
	o := &ownNames
	o.Lock()
	defer o.Unlock()
	if o.names == nil {
		o.names = map[string]bool{}
		for _, p := range fsys.Places() {
			o.names[fsys.Base(p.Path)] = true
		}
	}
	return o.names[name]
}

// ownIcon tells the entries that may have an icon other than their
// extension's: the user's own folders, which the desktop draws apart;
// desktop entries, which show their program's; and files with no
// extension, whose type only their whole name or their content tells.
func ownIcon(name string, attr fsys.Attr) bool {
	if attr&fsys.AttrDir != 0 {
		return ownFolderName(name)
	}
	ext := fsys.ExtOf(name)
	return ext == "" || ext == ".desktop"
}

func icon(path string, attr fsys.Attr, px int, byType bool) (*image.RGBA, error) {
	if px <= 0 {
		px = 16
	}
	var names []string
	switch {
	case path == placeRecycleBin:
		names = []string{"user-trash"}
		if items, _ := trash(); len(items) > 0 {
			names = []string{"user-trash-full", "user-trash"}
		}
	case path == placeComputer:
		names = []string{"computer"}
	case path == placeNetwork:
		names = []string{"network-workgroup", "folder-remote", "network-server"}
	case path == placeLinux:
		names = []string{"computer"}
	case strings.HasPrefix(path, appPrefix):
		names = programIcons(path)
	case byType && attr&fsys.AttrDir != 0:
		names = []string{"folder", "inode-directory"}
	case byType:
		names = typeIcons(typeByName(filepath.Base(path)))
	case attr&fsys.AttrDir != 0:
		names = folderIcons(path)
	default:
		names = fileIcons(path)
	}
	if attr&fsys.AttrDir != 0 {
		names = append(names, "folder", "inode-directory")
	} else if !strings.HasPrefix(path, "::") {
		names = append(names, "text-x-generic", "unknown", "application-x-generic")
	}
	if img := themeIcon(px, names...); img != nil {
		return img, nil
	}
	return nil, ErrUnsupported
}

// folderIcons are the names of the icons of a directory, by its path: a
// volume, one of the user's own folders, or a folder.
func folderIcons(path string) []string {
	if kind, ok := fsys.PlaceOf(path); ok {
		return placeIcons[kind]
	}
	for _, v := range fsys.Volumes() {
		if v.Root != path {
			continue
		}
		switch v.Kind {
		case fsys.VolumeRemovable:
			return []string{"drive-removable-media", "drive-harddisk"}
		case fsys.VolumeNetwork:
			return []string{"folder-remote", "network-server", "drive-harddisk"}
		case fsys.VolumeOptical:
			return []string{"drive-optical", "media-optical"}
		}
		return []string{"drive-harddisk"}
	}
	if strings.Contains(path, "/gvfs/") {
		return []string{"folder-remote", "network-server"}
	}
	return nil
}

// fileIcons are the names of the icons of a file, by its path: a desktop
// entry's program's, else its type's, which is found by looking at the
// file.
func fileIcons(path string) []string {
	if strings.HasSuffix(path, ".desktop") {
		if kv := iniGroup(path, "Desktop Entry"); kv != nil {
			for _, e := range kv {
				if e[0] == "Icon" && e[1] != "" {
					return append([]string{e[1]}, typeIcons("application/x-desktop")...)
				}
			}
		}
	}
	return typeIcons(typeOf(path))
}

// typeName is what the desktop calls files of an extension: the
// description of the content type such a name tells. Of an extension no
// type is known for it is "", and the program names the files by it.
func typeName(ext string, dir bool) string {
	if !have() {
		return ""
	}
	mime := mimeDir
	if !dir {
		if mime = typeByName("file" + ext); mime == mimeUnknown {
			return ""
		}
	}
	return capitalize(takeStr(gContentTypeGetDescription(cs(mime))))
}

// capitalize gives a description a capital first letter, as a column of
// them reads: the system writes "plain text document".
func capitalize(s string) string {
	if s == "" || s[0] < 'a' || s[0] > 'z' {
		return s
	}
	return string(s[0]-'a'+'A') + s[1:]
}

// displayName is what the desktop calls a folder where it is not by its
// name: a share another machine gives, mounted under a name that spells
// out how.
func displayName(path string) string {
	if i := strings.LastIndex(path, "/gvfs/"); i >= 0 && !strings.Contains(path[i+6:], "/") {
		return gvfsName(path[i+6:])
	}
	return ""
}

// gvfsName reads the name the desktop mounts a share under,
// "smb-share:server=nas,share=media", as "media on nas".
func gvfsName(name string) string {
	kind, rest, ok := strings.Cut(name, ":")
	if !ok {
		return name
	}
	keys := map[string]string{}
	for _, kv := range strings.Split(rest, ",") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			keys[k] = v
		}
	}
	host := keys["host"]
	if host == "" {
		host = keys["server"]
	}
	switch {
	case keys["share"] != "" && host != "":
		return keys["share"] + " on " + host
	case host != "":
		return host + " (" + strings.TrimSuffix(kind, "-share") + ")"
	}
	return name
}

// quickAccess lists the user's own folders and the trash, as the
// desktop's file managers show them on top, then the folders they keep
// as bookmarks.
func quickAccess() []QuickFolder {
	var out []QuickFolder
	seen := map[string]bool{}
	for _, p := range fsys.Places() {
		out = append(out, QuickFolder{Path: p.Path, Pinned: true})
		seen[p.Path] = true
	}
	out = append(out, QuickFolder{Path: placeRecycleBin, Pinned: true})
	for _, file := range []string{configPath("gtk-3.0", "bookmarks"), filepath.Join(fsys.Home(), ".gtk-bookmarks")} {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			uri, _, _ := strings.Cut(strings.TrimSpace(line), " ")
			path, ok := pathOfURI(uri)
			if !ok || seen[path] {
				continue
			}
			seen[path] = true
			if info, err := os.Stat(path); err == nil && info.IsDir() {
				out = append(out, QuickFolder{Path: path, Pinned: true})
			}
		}
	}
	return out
}

// distros lists nothing: the system is the Linux there is.
func distros() []string { return nil }

// computers lists what the network shows: the shares of other machines
// the desktop has mounted, which are folders.
func computers() []string {
	var out []string
	dir := filepath.Join("/run/user", itoa(os.Getuid()), "gvfs")
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	for _, v := range fsys.Volumes() {
		if v.Kind == fsys.VolumeNetwork {
			out = append(out, v.Root)
		}
	}
	return out
}

func shares(string) ([]string, error) { return nil, ErrUnsupported }

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for ; n > 0; n /= 10 {
		i--
		b[i] = byte('0' + n%10)
	}
	return string(b[i:])
}

// warm reads the icon theme and draws one icon of it, a folder's, which
// the first folder shown has.
func warm() { themeIcon(16, "folder", "inode-directory") }

// There is no sound of the system's to turn off.
func quiet() {}

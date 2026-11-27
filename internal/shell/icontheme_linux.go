package shell

import (
	"bufio"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// The desktop's icons are files of an icon theme, found as the
// freedesktop Icon Theme Specification says: a theme is a directory of
// that name under one of the icon directories, its index.theme lists
// subdirectories of icons drawn for a size and says which themes it
// falls back on, and every theme ends in "hicolor". GTK has all of this,
// but on its own thread only, and icons are asked for on several.

// themeDir is a subdirectory of a theme: icons of one size.
type themeDir struct {
	// path is it under the theme's directories, as "16x16/mimetypes".
	path string
	// px is the size its icons are drawn for, in pixels (the size times
	// the scale), and min and max the sizes they suit.
	px, min, max int
	scalable     bool
}

// iconTheme is a theme: where it is, and its subdirectories.
type iconTheme struct {
	// roots are the directories of the theme's name, of every icon
	// directory that has one.
	roots    []string
	dirs     []themeDir
	inherits []string
}

// iconThemes is the themes read, and the icons found.
type iconThemes struct {
	mu sync.Mutex
	// name is the theme the desktop uses, and chain it with the themes
	// it falls back on, in order.
	name   string
	chain  []*iconTheme
	bases  []string
	found  map[iconKey]string
	images map[iconKey]*image.RGBA
	// listed are the names of the files of the directories looked in.
	listed map[string]map[string]bool
}

type iconKey struct {
	name string
	px   int
}

var themes = &iconThemes{}

// iconBases are the directories themes are in, the user's first.
func iconBases() []string {
	home, _ := os.UserHomeDir()
	bases := []string{filepath.Join(home, ".icons")}
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		data = filepath.Join(home, ".local", "share")
	}
	bases = append(bases, filepath.Join(data, "icons"))
	dirs := os.Getenv("XDG_DATA_DIRS")
	if dirs == "" {
		dirs = "/usr/local/share:/usr/share"
	}
	for _, d := range strings.Split(dirs, ":") {
		if d != "" {
			bases = append(bases, filepath.Join(d, "icons"))
		}
	}
	return bases
}

// iconThemeName is the theme the desktop is set to: MYFILES_ICON_THEME
// for trying one, then what the desktops keep it as.
func iconThemeName() string {
	if name := os.Getenv("MYFILES_ICON_THEME"); name != "" {
		return name
	}
	desktop := strings.ToUpper(os.Getenv("XDG_CURRENT_DESKTOP"))
	if strings.Contains(desktop, "XFCE") {
		// Xfce keeps it in its own settings, which it copies to the others
		// only while its settings daemon runs.
		if out, err := exec.Command("xfconf-query", "-c", "xsettings", "-p", "/Net/IconThemeName").Output(); err == nil {
			if name := strings.TrimSpace(string(out)); name != "" {
				return name
			}
		}
	}
	if strings.Contains(desktop, "KDE") {
		if name := iniValue(configPath("kdeglobals"), "Icons", "Theme"); name != "" {
			return name
		}
	}
	for _, schema := range []string{"org.gnome.desktop.interface", "org.cinnamon.desktop.interface", "org.mate.interface"} {
		if name := setting(schema, "icon-theme"); name != "" {
			return name
		}
	}
	if name := iniValue(configPath("gtk-3.0", "settings.ini"), "Settings", "gtk-icon-theme-name"); name != "" {
		return name
	}
	if name := iniValue(configPath("kdeglobals"), "Icons", "Theme"); name != "" {
		return name
	}
	return "Adwaita"
}

// configPath is a file of the user's configuration.
func configPath(parts ...string) string {
	config := os.Getenv("XDG_CONFIG_HOME")
	if config == "" {
		home, _ := os.UserHomeDir()
		config = filepath.Join(home, ".config")
	}
	return filepath.Join(append([]string{config}, parts...)...)
}

// iniValue reads a key of a group of a file of the desktop's kind.
func iniValue(path, group, key string) string {
	for _, kv := range iniGroup(path, group) {
		if kv[0] == key {
			return kv[1]
		}
	}
	return ""
}

// iniGroup lists the keys of a group, with their values, in order.
func iniGroup(path, group string) [][2]string {
	groups := iniGroups(path, func(name string) bool { return name == group })
	return groups[group]
}

// iniGroups reads the groups of a file that want lets through.
func iniGroups(path string, want func(group string) bool) map[string][][2]string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	out := map[string][][2]string{}
	in, cur := false, ""
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case line == "" || line[0] == '#':
		case line[0] == '[' && line[len(line)-1] == ']':
			cur = line[1 : len(line)-1]
			in = want(cur)
		case in:
			if k, v, ok := strings.Cut(line, "="); ok {
				out[cur] = append(out[cur], [2]string{strings.TrimSpace(k), strings.TrimSpace(v)})
			}
		}
	}
	return out
}

// load reads the theme the desktop uses, and those it falls back on.
// t.mu is held.
func (t *iconThemes) load() {
	if t.chain != nil {
		return
	}
	t.bases = iconBases()
	t.name = iconThemeName()
	t.found = map[iconKey]string{}
	t.images = map[iconKey]*image.RGBA{}
	t.listed = map[string]map[string]bool{}
	seen := map[string]bool{}
	var add func(name string, depth int)
	add = func(name string, depth int) {
		if name == "" || seen[name] || depth > 8 {
			return
		}
		seen[name] = true
		th := readTheme(t.bases, name)
		if th == nil {
			return
		}
		t.chain = append(t.chain, th)
		for _, parent := range th.inherits {
			if parent != "hicolor" {
				add(parent, depth+1)
			}
		}
	}
	add(t.name, 0)
	// What the desktops ship with, for a theme that says nothing of what
	// it falls back on, and the theme every program's own icons are in.
	add("Adwaita", 0)
	add("breeze", 0)
	add("gnome", 0)
	add("hicolor", 0)
	if t.chain == nil {
		t.chain = []*iconTheme{}
	}
}

// readTheme reads a theme's index, nil for a theme that is nowhere.
func readTheme(bases []string, name string) *iconTheme {
	th := &iconTheme{}
	index := ""
	for _, base := range bases {
		root := filepath.Join(base, name)
		if info, err := os.Stat(root); err != nil || !info.IsDir() {
			continue
		}
		th.roots = append(th.roots, root)
		if index == "" {
			if _, err := os.Stat(filepath.Join(root, "index.theme")); err == nil {
				index = filepath.Join(root, "index.theme")
			}
		}
	}
	if len(th.roots) == 0 || index == "" {
		return nil
	}
	groups := iniGroups(index, func(string) bool { return true })
	for _, kv := range groups["Icon Theme"] {
		if kv[0] == "Inherits" {
			for _, p := range strings.Split(kv[1], ",") {
				if p = strings.TrimSpace(p); p != "" {
					th.inherits = append(th.inherits, p)
				}
			}
		}
	}
	for group, keys := range groups {
		if group == "Icon Theme" {
			continue
		}
		d := themeDir{path: group}
		size, scale, threshold, kind := 0, 1, 2, "Threshold"
		min, max := 0, 0
		for _, kv := range keys {
			n, _ := strconv.Atoi(kv[1])
			switch kv[0] {
			case "Size":
				size = n
			case "Scale":
				scale = max2(n, 1)
			case "MinSize":
				min = n
			case "MaxSize":
				max = n
			case "Threshold":
				threshold = n
			case "Type":
				kind = kv[1]
			}
		}
		if size == 0 {
			continue
		}
		switch kind {
		case "Fixed":
			min, max = size, size
		case "Scalable":
			if min == 0 {
				min = size
			}
			if max == 0 {
				max = size
			}
			d.scalable = true
		default:
			min, max = size-threshold, size+threshold
		}
		d.px, d.min, d.max = size*scale, min*scale, max*scale
		th.dirs = append(th.dirs, d)
	}
	sort.Slice(th.dirs, func(i, j int) bool { return th.dirs[i].path < th.dirs[j].path })
	return th
}

func max2(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// distance is how far a directory's icons are from a size, 0 for those
// drawn for it.
func (d *themeDir) distance(px int) int {
	switch {
	case px < d.min:
		return d.min - px
	case px > d.max:
		return px - d.max
	}
	return 0
}

// has reports whether a directory has a file, reading the directory's
// names once.
func (t *iconThemes) has(dir, file string) bool {
	names, ok := t.listed[dir]
	if !ok {
		names = map[string]bool{}
		if entries, err := os.ReadDir(dir); err == nil {
			for _, e := range entries {
				names[e.Name()] = true
			}
		}
		t.listed[dir] = names
	}
	return names[file]
}

// lookup finds the file of the first of names a theme has, at a size:
// each theme in turn, the desktop's first, and in it the directory whose
// icons are nearest the size. t.mu is held.
func (t *iconThemes) lookup(names []string, px int) string {
	for _, th := range t.chain {
		order := make([]int, len(th.dirs))
		for i := range order {
			order[i] = i
		}
		sort.SliceStable(order, func(a, b int) bool {
			da, db := th.dirs[order[a]].distance(px), th.dirs[order[b]].distance(px)
			if da != db {
				return da < db
			}
			// Of two as far: the larger, which shrinks well.
			return th.dirs[order[a]].px > th.dirs[order[b]].px
		})
		for _, name := range names {
			for _, i := range order {
				d := &th.dirs[i]
				for _, root := range th.roots {
					dir := filepath.Join(root, d.path)
					for _, ext := range [...]string{".svg", ".png", ".xpm"} {
						if t.has(dir, name+ext) {
							return filepath.Join(dir, name+ext)
						}
					}
				}
			}
		}
	}
	// Icons that are in no theme: beside the themes, and where programs
	// used to put theirs.
	for _, name := range names {
		for _, dir := range append(append([]string{}, t.bases...), "/usr/share/pixmaps") {
			for _, ext := range [...]string{".svg", ".png", ".xpm"} {
				if t.has(dir, name+ext) {
					return filepath.Join(dir, name+ext)
				}
			}
		}
	}
	return ""
}

// themeIcon is the icon of the first of names the themes have, px pixels
// wide, nil for names they have none of. An icon named by a path is that
// file. The same icon asked for again is the same image.
func themeIcon(px int, names ...string) *image.RGBA {
	if len(names) == 0 || px <= 0 {
		return nil
	}
	t := themes
	t.mu.Lock()
	t.load()
	key := iconKey{strings.Join(names, "\x00"), px}
	file, known := t.found[key]
	if !known {
		if filepath.IsAbs(names[0]) {
			file = names[0]
		} else {
			file = t.lookup(names, px)
		}
		t.found[key] = file
	}
	fkey := iconKey{file, px}
	img, loaded := t.images[fkey]
	t.mu.Unlock()
	if file == "" {
		return nil
	}
	if loaded {
		return img
	}
	img, _ = loadPicture(file, px, true)
	t.mu.Lock()
	defer t.mu.Unlock()
	if first, ok := t.images[fkey]; ok {
		return first
	}
	t.images[fkey] = img
	return img
}

// forgetIcons has the themes read again, as when the desktop's changed.
func forgetIcons() {
	themes.mu.Lock()
	defer themes.mu.Unlock()
	themes.chain, themes.found, themes.images, themes.listed = nil, nil, nil, nil
}

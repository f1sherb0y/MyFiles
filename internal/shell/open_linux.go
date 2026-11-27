package shell

import (
	"errors"
	"image"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"

	"myfiles/internal/fsys"
)

// uriOfPath is a path as a file: URL, as programs are handed files.
func uriOfPath(path string) string {
	return (&url.URL{Scheme: "file", Path: path}).String()
}

// pathOfURI is the path a file: URL names, clean, and false for another
// kind of URL.
func pathOfURI(uri string) (string, bool) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" || u.Host != "" && u.Host != "localhost" {
		return "", false
	}
	return fsys.Clean(u.Path)
}

var (
	gdkOnce                       sync.Once
	gdkDisplayGetDefault          func() ptr
	gdkDisplayGetAppLaunchContext func(display ptr) ptr
)

// launchContext is what gives a program started the right to come to the
// front, as one started by the user's click has: the display's, where the
// program has a display, and 0 where it has none. It is asked of the main
// thread.
func launchContext() ptr {
	gdkOnce.Do(func() {
		// Loaded by the program's windows already: found, not loaded.
		if lib, err := dlopen("libgdk-3.so.0"); err == nil {
			if !bind(lib, &gdkDisplayGetDefault, "gdk_display_get_default") ||
				!bind(lib, &gdkDisplayGetAppLaunchContext, "gdk_display_get_app_launch_context") {
				gdkDisplayGetDefault = nil
			}
		}
	})
	if gdkDisplayGetDefault == nil || os.Getenv("MYFILES_NO_DISPLAY") != "" {
		return 0
	}
	if display := gdkDisplayGetDefault(); display != 0 {
		return gdkDisplayGetAppLaunchContext(display)
	}
	return 0
}

// start launches a program of the desktop's with files, by their paths.
func start(info ptr, paths []string) error {
	var err error
	onMain(func() {
		var list ptr
		// The strings must stay where they are until the call is over.
		keep := make([]*byte, len(paths))
		for i, p := range paths {
			keep[i] = cs(uriOfPath(p))
			list = gListAppend(list, ptrOf(keep[i]))
		}
		ctx := launchContext()
		var gerr ptr
		if !gAppInfoLaunchURIs(info, list, ctx, &gerr) {
			err = gErr(gerr)
		}
		if ctx != 0 {
			gObjectUnref(ctx)
		}
		if list != 0 {
			gListFree(list)
		}
		_ = keep
	})
	return err
}

// self reports whether a program of the desktop's is this one: asked to
// open what it was asked to open, it would ask itself again.
func self(info ptr) bool {
	id := goStr(gAppInfoGetID(info))
	return id == desktopID || id == "myfiles.desktop"
}

// open opens a file with the program the desktop has for its type. A
// program is run: a desktop entry that may be, and a binary that is
// marked to be. A script is opened as the text it is, as the desktop's
// file managers do unless asked: running one is in the menu.
func open(owner Window, path, dir string) error {
	if !have() {
		return gioErr
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	mime := typeOf(path)
	if !info.IsDir() {
		switch {
		case mime == "application/x-desktop" && trusted(path, info):
			return launchEntry(path)
		case runnable(mime) && info.Mode()&0o111 != 0:
			return run(path, dir)
		}
	}
	app := gAppInfoGetDefaultForType(cs(mime), false)
	if app == 0 {
		return ErrChoose
	}
	defer gObjectUnref(app)
	if self(app) && !info.IsDir() {
		return ErrChoose
	}
	return start(app, []string{path})
}

// runnable tells the types that are programs in themselves, not text a
// program reads.
func runnable(mime string) bool {
	switch mime {
	case "application/x-executable", "application/x-pie-executable", "application/x-sharedlib",
		"application/vnd.appimage", "application/x-iso9660-appimage", "application/x-elf":
		return true
	}
	return false
}

// trusted reports whether a desktop entry may be started by opening it:
// one of the folders programs are installed to, or one the user marked
// as a program.
func trusted(path string, info os.FileInfo) bool {
	if info.Mode()&0o111 != 0 {
		return true
	}
	for _, dir := range dataDirs() {
		if fsys.Within(path, filepath.Join(dir, "applications")) {
			return true
		}
	}
	return false
}

// dataDirs are the directories the desktop's data is in, the user's
// first.
func dataDirs() []string {
	home, _ := os.UserHomeDir()
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		data = filepath.Join(home, ".local", "share")
	}
	out := []string{data}
	dirs := os.Getenv("XDG_DATA_DIRS")
	if dirs == "" {
		dirs = "/usr/local/share:/usr/share"
	}
	for _, d := range strings.Split(dirs, ":") {
		if d != "" {
			out = append(out, d)
		}
	}
	return out
}

func launchEntry(path string) error {
	app := gDesktopAppInfoNewFromFile(cs(path))
	if app == 0 {
		return errors.New("shell: " + filepath.Base(path) + " starts no program")
	}
	defer gObjectUnref(app)
	return start(app, nil)
}

// run starts a program by its file, in a directory, as nobody's child:
// it outlives this program, and its end is waited for by no one here.
func run(path, dir string, args ...string) error {
	cmd := exec.Command(path, args...)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

// appOf describes a program of the desktop's, with its icon.
func appOf(info ptr) App {
	a := App{Name: goStr(gAppInfoGetDisplayName(info)), ID: goStr(gAppInfoGetID(info))}
	if name := takeStr(gDesktopAppInfoGetString(info, cs("Icon"))); name != "" {
		a.Icon = themeIcon(32, name)
	}
	return a
}

// apps lists the programs the desktop recommends for a file's type, the
// one set to open it first; with all, then those that open the kinds of
// file its type is one of, and then every program that opens files.
func apps(path string, all bool) []App {
	if !have() {
		return nil
	}
	mime := typeOf(path)
	var out []App
	seen := map[string]bool{}
	add := func(info ptr) {
		if id := goStr(gAppInfoGetID(info)); id != "" && !seen[id] && !self(info) {
			seen[id] = true
			out = append(out, appOf(info))
		}
		gObjectUnref(info)
	}
	if def := gAppInfoGetDefaultForType(cs(mime), false); def != 0 {
		add(def)
	}
	each(gAppInfoGetRecommendedForType(cs(mime)), add)
	if !all {
		return out
	}
	each(gAppInfoGetAllForType(cs(mime)), add)
	n := len(out)
	each(gAppInfoGetAll(), func(info ptr) {
		// Those the menus show, which take files.
		if gAppInfoShouldShow(info) && takesFiles(info) {
			add(info)
		} else {
			gObjectUnref(info)
		}
	})
	rest := out[n:]
	sort.SliceStable(rest, func(i, j int) bool { return strings.ToLower(rest[i].Name) < strings.ToLower(rest[j].Name) })
	return out
}

// takesFiles reports whether a program's command line has a place for
// files.
func takesFiles(info ptr) bool {
	line := takeStr(gDesktopAppInfoGetString(info, cs("Exec")))
	for _, code := range [...]string{"%f", "%F", "%u", "%U"} {
		if strings.Contains(line, code) {
			return true
		}
	}
	return false
}

func openIn(owner Window, path string, app App) error {
	if !have() {
		return gioErr
	}
	info := gDesktopAppInfoNew(cs(app.ID))
	if info == 0 {
		return ErrChoose
	}
	defer gObjectUnref(info)
	return start(info, []string{path})
}

func setDefaultApp(path string, app App) error {
	if !have() {
		return gioErr
	}
	info := gDesktopAppInfoNew(cs(app.ID))
	if info == 0 {
		return ErrChoose
	}
	defer gObjectUnref(info)
	var gerr ptr
	if !gAppInfoSetAsDefaultForType(info, cs(typeOf(path)), &gerr) {
		return gErr(gerr)
	}
	return nil
}

// programs lists the programs the desktop's menus show: those of its
// settings apart, as a search tells them.
func programs() []Program {
	if !have() {
		return nil
	}
	var out []Program
	each(gAppInfoGetAll(), func(info ptr) {
		defer gObjectUnref(info)
		id := goStr(gAppInfoGetID(info))
		if id == "" || !gAppInfoShouldShow(info) {
			return
		}
		p := Program{Name: goStr(gAppInfoGetDisplayName(info)), Path: appPrefix + id}
		for _, c := range strings.Split(goStr(gDesktopAppInfoGetCategories(info)), ";") {
			if c == "Settings" {
				p.Setting = true
			}
		}
		out = append(out, p)
	})
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// A program is found by its Path alone here: nothing more is kept.
func programID(string) []byte { return nil }

func keepProgram(string, []byte) {}

func hideWindow(*exec.Cmd) {}

// programIcons are the names of the icon of a program, by its Path.
func programIcons(path string) []string {
	if !have() {
		return nil
	}
	info := gDesktopAppInfoNew(cs(strings.TrimPrefix(path, appPrefix)))
	if info == 0 {
		return nil
	}
	defer gObjectUnref(info)
	names := []string{"application-x-executable"}
	if name := takeStr(gDesktopAppInfoGetString(info, cs("Icon"))); name != "" {
		names = append([]string{name}, names...)
	}
	return names
}

func launch(owner Window, path string) error {
	if !have() {
		return gioErr
	}
	info := gDesktopAppInfoNew(cs(strings.TrimPrefix(path, appPrefix)))
	if info == 0 {
		return errors.New("shell: the program is not installed any more")
	}
	defer gObjectUnref(info)
	return start(info, nil)
}

// openInSystem hands a place this program does not show to whatever the
// desktop opens such addresses with.
func openInSystem(place string) error {
	if _, err := exec.LookPath("xdg-open"); err != nil {
		return ErrUnsupported
	}
	return run("xdg-open", "", place)
}

var _ = image.Rect

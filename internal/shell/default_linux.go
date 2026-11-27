package shell

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// The program is the desktop's file manager in two ways, both the
// user's own and neither needing root:
//
//   - Folders: it is the program for the type inode/directory, as the
//     desktop's list of default programs has it (mimeapps.list), which is
//     what "open this folder" asks, from any program;
//   - Shortcut: it is started for org.freedesktop.FileManager1, the name
//     programs call to show a file in its folder, and, on Xfce, it is the
//     preferred file manager, which the desktop's key for one starts.
//
// What was there before is noted in the program's own configuration, and
// put back when the program stops being either.

// desktopID is the desktop entry the program is installed with.
const desktopID = "myfiles.desktop"

// defaultBackup is what the desktop had before the program took it.
type defaultBackup struct {
	// Folders is the desktop entry that opened folders, Service the
	// content of the file that said who is started for the bus name, and
	// Helper Xfce's preferred file manager; each with whether it is
	// noted.
	Folders    string `json:"folders,omitempty"`
	HasFolders bool   `json:"hasFolders,omitempty"`
	Service    string `json:"service,omitempty"`
	HasService bool   `json:"hasService,omitempty"`
	Helper     string `json:"helper,omitempty"`
	HasHelper  bool   `json:"hasHelper,omitempty"`
	// Keys are Xfce's keys that started Thunar by its name, a line each:
	// the key's property, a tab, and the command it had.
	Keys       string `json:"keys,omitempty"`
	MadeEntry  bool   `json:"madeEntry,omitempty"`
	MadeHelper bool   `json:"madeHelper,omitempty"`
}

func backupPath() string {
	if dir := os.Getenv("MYFILES_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, "default-backup.json")
	}
	return configPath("MyFiles", "default-backup.json")
}

func readBackup() defaultBackup {
	var b defaultBackup
	if data, err := os.ReadFile(backupPath()); err == nil {
		_ = json.Unmarshal(data, &b)
	}
	return b
}

func (b defaultBackup) write() {
	path := backupPath()
	if b == (defaultBackup{}) {
		os.Remove(path)
		return
	}
	if data, err := json.MarshalIndent(b, "", "  "); err == nil && os.MkdirAll(filepath.Dir(path), 0o755) == nil {
		_ = os.WriteFile(path, data, 0o644)
	}
}

func servicePath() string {
	return filepath.Join(dataDirs()[0], "dbus-1", "services", busName+".service")
}

func helperPath() string   { return filepath.Join(dataDirs()[0], "xfce4", "helpers", "myfiles.desktop") }
func helpersRC() string    { return configPath("xfce4", "helpers.rc") }
func ownEntryPath() string { return filepath.Join(dataDirs()[0], "applications", desktopID) }

func xfce() bool {
	return strings.Contains(strings.ToUpper(os.Getenv("XDG_CURRENT_DESKTOP")), "XFCE")
}

// Xfce's keys start programs by commands it keeps in its own settings,
// and the keys for a file manager, Super+E among them, name Thunar
// itself rather than the preferred file manager.
const (
	keysChannel = "xfce4-keyboard-shortcuts"
	keysCustom  = "/commands/custom/"
)

// xfconf asks Xfce's settings: tests put their own in its place.
var xfconf = func(args ...string) (string, error) {
	out, err := exec.Command("xfconf-query", args...).Output()
	return string(out), err
}

// takeKeys has the keys that start Thunar start the program, and returns
// what they had, as defaultBackup.Keys keeps it. They start it by its
// path: "exo-open --launch FileManager" starts the preferred file manager
// too, a twentieth of a second later, which is how long exo-open takes.
func takeKeys(exe string) string {
	keysCommand := quoteExec(exe)
	out, err := xfconf("-c", keysChannel, "-l", "-v")
	if err != nil {
		return ""
	}
	var had strings.Builder
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) != 2 || !strings.HasPrefix(f[0], keysCustom) || !strings.EqualFold(f[1], "thunar") {
			continue
		}
		if _, err := xfconf("-c", keysChannel, "-p", f[0], "-s", keysCommand); err == nil {
			had.WriteString(f[0] + "\t" + f[1] + "\n")
		}
	}
	return had.String()
}

// giveKeys gives the keys taken what they had, those that still start
// the preferred file manager.
func giveKeys(exe, keys string) {
	keysCommand := quoteExec(exe)
	for _, line := range strings.Split(keys, "\n") {
		prop, command, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		if cur, err := xfconf("-c", keysChannel, "-p", prop); err == nil && (strings.TrimSpace(cur) == keysCommand || strings.TrimSpace(cur) == "exo-open --launch FileManager") {
			xfconf("-c", keysChannel, "-p", prop, "-s", command)
		}
	}
}

const hasBackground = true

func autostartPath() string { return configPath("autostart", "myfiles-background.desktop") }

// setAutostart writes the entry the desktop starts as the user logs in,
// or removes it.
func setAutostart(exe string, on bool) error {
	path := autostartPath()
	if !on {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	entry := "[Desktop Entry]\nType=Application\nName=MyFiles\nComment=Keeps MyFiles ready to open at once\nExec=" +
		quoteExec(exe) + " --background\nIcon=myfiles\nTerminal=false\nNoDisplay=true\nX-GNOME-Autostart-enabled=true\n"
	if data, err := os.ReadFile(path); err == nil && string(data) == entry {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(entry), 0o644)
}

// folderDefault is the desktop entry that opens folders now.
func folderDefault() string {
	if !have() {
		return ""
	}
	app := gAppInfoGetDefaultForType(cs(mimeDir), false)
	if app == 0 {
		return ""
	}
	defer gObjectUnref(app)
	return goStr(gAppInfoGetID(app))
}

func defaultFileManager(exe string) Default {
	var d Default
	d.Folders = folderDefault() == desktopID
	if data, err := os.ReadFile(servicePath()); err == nil {
		d.Shortcut = strings.Contains(string(data), "--file-manager-service")
	}
	return d
}

// rcValue reads a key of a file of lines "key=value", and rcSet writes
// one, or takes it out when the value is empty.
func rcValue(path, key string) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(string(data), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok && strings.TrimSpace(k) == key {
			return strings.TrimSpace(v), true
		}
	}
	return "", false
}

func rcSet(path, key, value string, keep bool) error {
	data, _ := os.ReadFile(path)
	var out []string
	done := false
	for _, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		if k, _, ok := strings.Cut(line, "="); ok && strings.TrimSpace(k) == key {
			if keep && !done {
				out = append(out, key+"="+value)
			}
			done = true
			continue
		}
		if line != "" || len(out) > 0 {
			out = append(out, line)
		}
	}
	if keep && !done {
		out = append(out, key+"="+value)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(strings.Join(out, "\n")+"\n"), 0o644)
}

// ensureEntry has the program a desktop entry to be registered by: the
// one it was installed with, or, for a copy that was not installed, one
// written for it.
func ensureEntry(exe string, b *defaultBackup) error {
	if have() {
		if app := gDesktopAppInfoNew(cs(desktopID)); app != 0 {
			gObjectUnref(app)
			return nil
		}
	}
	path := ownEntryPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	entry := "[Desktop Entry]\nType=Application\nName=MyFiles\nComment=File manager\nExec=" + quoteExec(exe) +
		" %U\nIcon=myfiles\nTerminal=false\nCategories=System;FileTools;FileManager;\nMimeType=inode/directory;\nStartupWMClass=myfiles\n"
	if err := os.WriteFile(path, []byte(entry), 0o644); err != nil {
		return err
	}
	b.MadeEntry = true
	return nil
}

// quoteExec writes a path as a desktop entry's command takes it.
func quoteExec(path string) string {
	if !strings.ContainsAny(path, " \t\"'\\$`") {
		return path
	}
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `\$`, "`", "\\`")
	return `"` + r.Replace(path) + `"`
}

func setDefaultFileManager(exe string, d Default) error {
	if !have() {
		return gioErr
	}
	b := readBackup()
	now := defaultFileManager(exe)
	var first error
	note := func(err error) {
		if err != nil && first == nil {
			first = err
		}
	}
	if d.Folders && !now.Folders {
		if !b.HasFolders {
			b.Folders, b.HasFolders = folderDefault(), true
		}
		err := ensureEntry(exe, &b)
		if err == nil {
			app := gDesktopAppInfoNew(cs(desktopID))
			if app == 0 {
				app = gDesktopAppInfoNewFromFile(cs(ownEntryPath()))
			}
			if app == 0 {
				err = errors.New("shell: the program has no desktop entry to register")
			} else {
				var gerr ptr
				if !gAppInfoSetAsDefaultForType(app, cs(mimeDir), &gerr) {
					err = gErr(gerr)
				}
				gObjectUnref(app)
			}
		}
		note(err)
	}
	if !d.Folders && now.Folders {
		// Whoever had folders before has them again; nobody, when that
		// program is gone: the desktop then chooses as it does.
		var prev ptr
		if b.HasFolders && b.Folders != "" && b.Folders != desktopID {
			prev = gDesktopAppInfoNew(cs(b.Folders))
		}
		if prev == 0 {
			each(gAppInfoGetAllForType(cs(mimeDir)), func(info ptr) {
				if prev == 0 && !self(info) {
					prev = info
					return
				}
				gObjectUnref(info)
			})
		}
		if prev != 0 {
			var gerr ptr
			if !gAppInfoSetAsDefaultForType(prev, cs(mimeDir), &gerr) {
				note(gErr(gerr))
			}
			gObjectUnref(prev)
		}
		b.Folders, b.HasFolders = "", false
		if b.MadeEntry {
			os.Remove(ownEntryPath())
			b.MadeEntry = false
		}
	}
	if d.Shortcut && !now.Shortcut {
		path := servicePath()
		if !b.HasService {
			if data, err := os.ReadFile(path); err == nil {
				b.Service = string(data)
			}
			b.HasService = true
		}
		err := os.MkdirAll(filepath.Dir(path), 0o755)
		if err == nil {
			err = os.WriteFile(path, []byte("[D-BUS Service]\nName="+busName+"\nExec="+quoteExec(exe)+" --file-manager-service\n"), 0o644)
		}
		note(err)
		if err == nil && xfce() {
			if !b.HasHelper {
				b.Helper, _ = rcValue(helpersRC(), "FileManager")
				b.HasHelper = true
			}
			helper := "[Desktop Entry]\nVersion=1.0\nType=X-XFCE-Helper\nName=MyFiles\nIcon=myfiles\nNoDisplay=true\n" +
				"StartupNotify=true\nX-XFCE-Category=FileManager\nX-XFCE-Binaries=" + filepath.Base(exe) + ";\n" +
				"X-XFCE-Commands=" + quoteExec(exe) + ";\nX-XFCE-CommandsWithParameter=" + quoteExec(exe) + " \"%s\";\n"
			if os.MkdirAll(filepath.Dir(helperPath()), 0o755) == nil && os.WriteFile(helperPath(), []byte(helper), 0o644) == nil {
				b.MadeHelper = true
				note(rcSet(helpersRC(), "FileManager", "myfiles", true))
				b.Keys += takeKeys(exe)
			}
		}
		busReload()
	}
	if !d.Shortcut && now.Shortcut {
		path := servicePath()
		if b.HasService && b.Service != "" {
			note(os.WriteFile(path, []byte(b.Service), 0o644))
		} else {
			os.Remove(path)
		}
		b.Service, b.HasService = "", false
		if b.MadeHelper {
			os.Remove(helperPath())
			b.MadeHelper = false
		}
		if b.HasHelper {
			if cur, _ := rcValue(helpersRC(), "FileManager"); cur == "myfiles" {
				note(rcSet(helpersRC(), "FileManager", b.Helper, b.Helper != ""))
			}
			b.Helper, b.HasHelper = "", false
		}
		giveKeys(exe, b.Keys)
		b.Keys = ""
		busReload()
	}
	b.write()
	return first
}

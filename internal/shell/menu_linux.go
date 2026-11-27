package shell

import (
	"encoding/xml"
	"errors"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"myfiles/internal/fsys"
)

// The desktop has no one menu for files that programs add to, as
// Windows has. What stands for it here is what its file managers let the
// user add to theirs, and what they have that this program's own menu
// has not:
//
//   - running a file that is a program;
//   - packing files into an archive and unpacking one, by the archive
//     manager installed, or by tar, unzip, zip and 7z where there is
//     none;
//   - Thunar's custom actions (~/.config/Thunar/uca.xml);
//   - Nautilus's scripts (~/.local/share/nautilus/scripts).
//
// The items made here carry a Verb, by which the program names them in
// the user's language: "run", "extract", "extract-to", "compress".

// menuDo is what an item of the menu does.
type menuDo func() error

type systemMenu struct {
	items []MenuItem
	subs  map[int][]MenuItem
	do    map[int]menuDo
	next  int
}

func contextMenu(Window, []string, string, int, int) (MenuAction, error) {
	return MenuDone, ErrUnsupported
}

func (s *systemMenu) add(list *[]MenuItem, it MenuItem, do menuDo) {
	s.next++
	it.ID = s.next
	s.do[it.ID] = do
	*list = append(*list, it)
}

func loadMenu(owner Window, paths []string, background string) (*SystemMenu, error) {
	s := &systemMenu{subs: map[int][]MenuItem{}, do: map[int]menuDo{}}
	dir := background
	if len(paths) > 0 {
		dir = filepath.Dir(paths[0])
	}
	targets := paths
	if len(targets) == 0 && background != "" {
		targets = []string{background}
	}
	if len(paths) == 1 {
		if info, err := os.Stat(paths[0]); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			p := paths[0]
			mime := typeOf(p)
			if runnable(mime) || executableText(mime) {
				s.add(&s.items, MenuItem{Text: "Run as a Program", Verb: "run", Icon: themeIcon(16, "system-run", "application-x-executable")},
					func() error { return run(p, dir) })
			}
		}
	}
	s.archives(paths, dir)
	if len(s.items) > 0 {
		s.items = append(s.items, MenuItem{Separator: true})
	}
	s.thunarActions(targets, dir, len(paths) == 0)
	s.scripts(paths, dir)
	return &SystemMenu{s}, nil
}

// executableText tells the types that are text an interpreter runs.
func executableText(mime string) bool {
	return have() && gContentTypeCanBeExecutable(cs(mime)) && mime != "application/x-desktop"
}

func (s *systemMenu) sub(id int) []MenuItem { return s.subs[id] }

func (s *systemMenu) invoke(id int) (MenuAction, error) {
	do := s.do[id]
	if do == nil {
		return MenuDone, errors.New("shell: the menu has no such item")
	}
	return MenuDone, do()
}

func (s *systemMenu) close() {}

// archiveExts are the endings of the files that are archives.
var archiveExts = []string{".zip", ".tar", ".tar.gz", ".tgz", ".tar.bz2", ".tbz2", ".tar.xz", ".txz", ".tar.zst",
	".7z", ".rar", ".gz", ".bz2", ".xz", ".zst", ".jar", ".iso", ".cab", ".deb", ".rpm"}

func archiveStem(name string) (string, bool) {
	lower := strings.ToLower(name)
	for _, ext := range archiveExts {
		if strings.HasSuffix(lower, ext) && len(name) > len(ext) {
			stem := name[:len(name)-len(ext)]
			if lower2 := strings.ToLower(stem); strings.HasSuffix(lower2, ".tar") && len(stem) > 4 {
				stem = stem[:len(stem)-4]
			}
			return stem, true
		}
	}
	return "", false
}

func look(name string) string {
	p, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	return p
}

// archives adds the items that unpack archives and pack files.
func (s *systemMenu) archives(paths []string, dir string) {
	if len(paths) == 0 {
		return
	}
	all := true
	for _, p := range paths {
		if _, ok := archiveStem(filepath.Base(p)); !ok {
			all = false
		}
		if info, err := os.Stat(p); err != nil || info.IsDir() {
			all = false
		}
	}
	icon := themeIcon(16, "package-x-generic", "application-x-archive")
	if all {
		ps := append([]string(nil), paths...)
		s.add(&s.items, MenuItem{Text: "Extract Here", Verb: "extract", Icon: icon}, func() error {
			var first error
			for _, p := range ps {
				if err := extract(p, dir); err != nil && first == nil {
					first = err
				}
			}
			return first
		})
	}
	ps := append([]string(nil), paths...)
	name := filepath.Base(paths[0])
	if len(paths) > 1 {
		name = filepath.Base(dir)
	}
	if look("zip") != "" || look("7z") != "" {
		s.add(&s.items, MenuItem{Text: "Compress to “" + name + ".zip”", Verb: "compress-zip", Icon: icon},
			func() error { return compress(ps, dir, name, ".zip") })
	}
	if look("tar") != "" {
		s.add(&s.items, MenuItem{Text: "Compress to “" + name + ".tar.gz”", Verb: "compress-tar", Icon: icon},
			func() error { return compress(ps, dir, name, ".tar.gz") })
	}
}

// extract unpacks an archive into a folder of its name beside it: a
// folder of its own, whatever the archive holds.
func extract(archive, dir string) error {
	stem, _ := archiveStem(filepath.Base(archive))
	to, err := newFolder(dir, stem)
	if err != nil {
		return err
	}
	lower := strings.ToLower(archive)
	var cmd *exec.Cmd
	switch {
	case strings.Contains(lower, ".tar") || strings.HasSuffix(lower, ".tgz") || strings.HasSuffix(lower, ".tbz2") || strings.HasSuffix(lower, ".txz"):
		cmd = exec.Command("tar", "-xf", archive, "-C", to)
	case strings.HasSuffix(lower, ".zip") && look("unzip") != "":
		cmd = exec.Command("unzip", "-q", "-o", archive, "-d", to)
	case look("7z") != "":
		cmd = exec.Command("7z", "x", "-y", "-o"+to, archive)
	case look("bsdtar") != "":
		cmd = exec.Command("bsdtar", "-xf", archive, "-C", to)
	default:
		os.Remove(to)
		return errors.New("shell: no program here unpacks " + filepath.Base(archive))
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		if left, _ := os.ReadDir(to); len(left) == 0 {
			os.Remove(to)
		}
		return errors.New("shell: " + filepath.Base(archive) + " could not be unpacked: " + lastLine(out, err))
	}
	return nil
}

// compress packs files of a directory into an archive beside them.
func compress(paths []string, dir, name, ext string) error {
	target := freeName(dir, name+ext, numberName)
	names := make([]string, len(paths))
	for i, p := range paths {
		names[i] = filepath.Base(p)
	}
	var cmd *exec.Cmd
	switch {
	case ext == ".tar.gz":
		cmd = exec.Command("tar", append([]string{"-czf", target, "--"}, names...)...)
	case look("zip") != "":
		cmd = exec.Command("zip", append([]string{"-r", "-q", target, "--"}, names...)...)
	default:
		cmd = exec.Command("7z", append([]string{"a", "-tzip", target, "--"}, names...)...)
	}
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		os.Remove(target)
		return errors.New("shell: the files could not be packed: " + lastLine(out, err))
	}
	return nil
}

func lastLine(out []byte, err error) string {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if last := strings.TrimSpace(lines[len(lines)-1]); last != "" {
		return last
	}
	return err.Error()
}

// ucaAction is an action of Thunar's.
type ucaAction struct {
	Icon        string    `xml:"icon"`
	Name        string    `xml:"name"`
	Submenu     string    `xml:"submenu"`
	Command     string    `xml:"command"`
	Patterns    string    `xml:"patterns"`
	Range       string    `xml:"range"`
	Directories *struct{} `xml:"directories"`
	Audio       *struct{} `xml:"audio-files"`
	Image       *struct{} `xml:"image-files"`
	Other       *struct{} `xml:"other-files"`
	Text        *struct{} `xml:"text-files"`
	Video       *struct{} `xml:"video-files"`
}

// suits reports whether an action is for a file: of a kind it takes, and
// named as one of its patterns says.
func (a *ucaAction) suits(p string) bool {
	info, err := os.Stat(p)
	if err != nil {
		return false
	}
	kind := false
	if info.IsDir() {
		kind = a.Directories != nil
	} else {
		mime := typeByName(filepath.Base(p))
		switch {
		case strings.HasPrefix(mime, "audio/"):
			kind = a.Audio != nil
		case strings.HasPrefix(mime, "image/"):
			kind = a.Image != nil
		case strings.HasPrefix(mime, "video/"):
			kind = a.Video != nil
		case strings.HasPrefix(mime, "text/"):
			kind = a.Text != nil
		default:
			kind = a.Other != nil
		}
	}
	if !kind {
		return false
	}
	for _, pat := range strings.Split(a.Patterns, ";") {
		if pat = strings.TrimSpace(pat); pat == "" {
			continue
		}
		if ok, _ := path.Match(pat, filepath.Base(p)); ok || pat == "*" {
			return true
		}
	}
	return false
}

func (s *systemMenu) thunarActions(targets []string, dir string, background bool) {
	if len(targets) == 0 {
		return
	}
	data, err := os.ReadFile(configPath("Thunar", "uca.xml"))
	if err != nil {
		return
	}
	var doc struct {
		Actions []ucaAction `xml:"action"`
	}
	if xml.Unmarshal(data, &doc) != nil {
		return
	}
	groups := map[string]int{}
	for i := range doc.Actions {
		a := &doc.Actions[i]
		if a.Name == "" || a.Command == "" {
			continue
		}
		ok := true
		for _, p := range targets {
			ok = ok && a.suits(p)
		}
		if !ok {
			continue
		}
		command, ts := a.Command, append([]string(nil), targets...)
		it := MenuItem{Text: a.Name}
		if a.Icon != "" {
			it.Icon = themeIcon(16, a.Icon)
		}
		do := func() error { return runAction(command, ts, dir) }
		if a.Submenu == "" {
			s.add(&s.items, it, do)
			continue
		}
		sub, ok := groups[a.Submenu]
		if !ok {
			s.next++
			sub = s.next
			groups[a.Submenu] = sub
			s.items = append(s.items, MenuItem{Text: a.Submenu, Sub: sub})
		}
		list := s.subs[sub]
		s.add(&list, it, do)
		s.subs[sub] = list
	}
}

// quote writes a string as a shell takes it for one word.
func quote(sv string) string {
	return "'" + strings.ReplaceAll(sv, "'", `'\''`) + "'"
}

// runAction runs a command of Thunar's with its codes filled in: %f and
// %F the paths, %d and %D their folders, %n and %N their names, %u and %U
// their URLs.
func runAction(command string, paths []string, dir string) error {
	list := func(of func(string) string, all bool) string {
		if !all {
			return quote(of(paths[0]))
		}
		parts := make([]string, len(paths))
		for i, p := range paths {
			parts[i] = quote(of(p))
		}
		return strings.Join(parts, " ")
	}
	same := func(p string) string { return p }
	var b strings.Builder
	for i := 0; i < len(command); i++ {
		if command[i] != '%' || i+1 == len(command) {
			b.WriteByte(command[i])
			continue
		}
		i++
		switch command[i] {
		case 'f':
			b.WriteString(list(same, false))
		case 'F':
			b.WriteString(list(same, true))
		case 'd':
			b.WriteString(list(filepath.Dir, false))
		case 'D':
			b.WriteString(list(filepath.Dir, true))
		case 'n':
			b.WriteString(list(filepath.Base, false))
		case 'N':
			b.WriteString(list(filepath.Base, true))
		case 'u':
			b.WriteString(list(uriOfPath, false))
		case 'U':
			b.WriteString(list(uriOfPath, true))
		case '%':
			b.WriteByte('%')
		default:
			b.WriteByte('%')
			b.WriteByte(command[i])
		}
	}
	return run("/bin/sh", dir, "-c", b.String())
}

// scripts adds Nautilus's scripts, in a submenu: each is run in the
// folder with the files chosen as its arguments.
func (s *systemMenu) scripts(paths []string, dir string) {
	root := filepath.Join(dataDirs()[0], "nautilus", "scripts")
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	var list []MenuItem
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, e := range entries {
		p := filepath.Join(root, e.Name())
		info, err := os.Stat(p)
		if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
			continue
		}
		args := append([]string(nil), paths...)
		s.add(&list, MenuItem{Text: e.Name()}, func() error {
			cmd := exec.Command(p, args...)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(),
				"NAUTILUS_SCRIPT_SELECTED_FILE_PATHS="+strings.Join(args, "\n")+"\n",
				"NAUTILUS_SCRIPT_CURRENT_URI="+uriOfPath(dir))
			if err := cmd.Start(); err != nil {
				return err
			}
			go cmd.Wait()
			return nil
		})
	}
	if len(list) == 0 {
		return
	}
	s.next++
	s.subs[s.next] = list
	s.items = append(s.items, MenuItem{Text: "Scripts", Verb: "scripts", Sub: s.next})
}

var _ = fsys.Join

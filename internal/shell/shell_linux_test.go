package shell

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"myfiles/internal/fsys"
)

// The tests keep to folders of their own: the trash, the thumbnails and
// the desktop's lists of programs they write are not the user's.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "myfiles-shell-")
	if err != nil {
		panic(err)
	}
	os.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))
	os.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	os.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	os.Setenv("MYFILES_CONFIG_DIR", filepath.Join(dir, "config", "MyFiles"))
	os.Setenv("MYFILES_NO_DISPLAY", "1")
	// The trashes of the machine's disks are the user's: never listed, and never emptied.
	trashMounts = func() []fsys.Mount { return nil }
	// Xfce's settings are the user's own, whatever the directories: the
	// tests have keys of their own.
	xfconf = fakeXfconf
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func write(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestTypesAndIcons(t *testing.T) {
	if !have() {
		t.Skip("the desktop's libraries are not here: ", gioErr)
	}
	if got := typeByName("notes.txt"); got != "text/plain" {
		t.Errorf("notes.txt is %q", got)
	}
	if got := TypeName(".txt", false); got == "" || got[0] < 'A' || got[0] > 'Z' {
		t.Errorf("the type of .txt is called %q", got)
	}
	if got := TypeName("", true); got == "" {
		t.Error("folders have no type name")
	}
	if got := TypeName(".nosuchtype123", false); got != "" {
		t.Errorf("an unknown extension is called %q", got)
	}
	dir := t.TempDir()
	script := write(t, filepath.Join(dir, "run"), "#!/bin/sh\necho hi\n")
	if got := typeOf(script); got != "application/x-shellscript" {
		t.Errorf("a script without extension is %q", got)
	}
	if !OwnIcon("run", 0) || !OwnIcon("a.desktop", 0) || OwnIcon("a.txt", 0) {
		t.Error("OwnIcon tells files wrong")
	}
	if !havePixbuf() {
		t.Skip("gdk-pixbuf is not here: ", pixbufErr)
	}
	themes.mu.Lock()
	themes.load()
	t.Logf("icon theme %q, %d themes in its chain", themes.name, len(themes.chain))
	themes.mu.Unlock()
	for _, tc := range []struct {
		path   string
		attr   fsys.Attr
		byType bool
	}{
		{"file.txt", 0, true}, {"folder", fsys.AttrDir, true}, {"file", 0, true}, {"file.pdf", 0, true},
		{script, 0, false}, {dir, fsys.AttrDir, false}, {RecycleBin, fsys.AttrDir, false},
		{ThisPC, fsys.AttrDir, false}, {"/", fsys.AttrDir, false}, {fsys.Home(), fsys.AttrDir, false},
	} {
		for _, px := range []int{16, 19, 48, 256} {
			img, err := Icon(tc.path, tc.attr, px, tc.byType)
			if err != nil {
				t.Errorf("the icon of %s at %d: %v", tc.path, px, err)
				continue
			}
			if img.Rect.Dx() != px || img.Rect.Dy() != px {
				t.Errorf("the icon of %s at %d is %v", tc.path, px, img.Rect)
			}
			again, _ := Icon(tc.path, tc.attr, px, tc.byType)
			if again != img {
				t.Errorf("the icon of %s at %d is another image the second time", tc.path, px)
			}
			solid := 0
			for i := 3; i < len(img.Pix); i += 4 {
				if img.Pix[i] > 0 {
					solid++
				}
			}
			if solid < px {
				t.Errorf("the icon of %s at %d shows nothing", tc.path, px)
			}
		}
	}
	a, _ := Icon("file.txt", 0, 32, true)
	b, _ := Icon("folder", fsys.AttrDir, 32, true)
	if a == b {
		t.Error("a text file and a folder have one icon")
	}
}

func TestApps(t *testing.T) {
	if !have() {
		t.Skip("the desktop's libraries are not here")
	}
	file := write(t, filepath.Join(t.TempDir(), "a.txt"), "text")
	apps := AllApps(file)
	t.Logf("%d programs open a text file; %d are recommended", len(apps), len(Apps(file)))
	seen := map[string]bool{}
	for _, a := range apps {
		if a.ID == "" || a.Name == "" || seen[a.ID] {
			t.Errorf("a program listed wrong, or twice: %+v", a.ID)
		}
		seen[a.ID] = true
	}
	if err := OpenIn(0, file, App{ID: "no-such-program.desktop"}); err != ErrChoose {
		t.Errorf("opening with a program that is not there: %v", err)
	}
	progs := Programs()
	t.Logf("%d programs in the menus", len(progs))
	for _, p := range progs {
		if !strings.HasPrefix(p.Path, appPrefix) || p.Name == "" {
			t.Errorf("a program listed wrong: %+v", p)
		}
	}
}

func TestTrash(t *testing.T) {
	dir := t.TempDir()
	if a, _ := devOf(dir); func() bool { b, _ := devOf(homeTrash()); return a != b }() {
		t.Skip("the temporary folder is not on the file system of the test's trash")
	}
	a := write(t, filepath.Join(dir, "a b.txt"), "one")
	sub := filepath.Join(dir, "sub")
	write(t, filepath.Join(sub, "in.txt"), "inside")
	if err := Delete(0, []string{a, sub}, false); err != nil {
		t.Fatal(err)
	}
	if left := names(t, dir); len(left) != 0 {
		t.Fatalf("left in the folder: %v", left)
	}
	// One of the same name, deleted after.
	write(t, a, "two")
	if err := Delete(0, []string{a}, false); err != nil {
		t.Fatal(err)
	}
	items, err := Trash()
	if err != nil || len(items) != 3 {
		t.Fatalf("the trash holds %d items: %v", len(items), err)
	}
	var files []TrashItem
	for _, it := range items {
		if it.From != dir || it.Deleted == 0 {
			t.Errorf("an item of the trash: %+v", it)
		}
		if it.Name == "a b.txt" {
			files = append(files, it)
		} else if it.Name != "sub" || !it.Dir {
			t.Errorf("an item of the trash: %+v", it)
		}
	}
	if len(files) != 2 || files[0].Path == files[1].Path {
		t.Fatalf("the two files of one name: %+v", files)
	}
	if got := TrashFolders(); len(got) != 1 || got[0] != filepath.Join(homeTrash(), "files") {
		t.Errorf("the trash's folders: %v", got)
	}
	// Put back: the second finds the first's place taken.
	back, err := RestoreTrash([]string{files[0].Path, files[1].Path})
	if err != nil || len(back) != 2 {
		t.Fatalf("restored %v: %v", back, err)
	}
	if back[0] != a || back[1] != filepath.Join(dir, "a b (2).txt") {
		t.Errorf("restored to %v", back)
	}
	if got := read(t, back[0]) + read(t, back[1]); got != "onetwo" && got != "twoone" {
		t.Errorf("restored files hold %q", got)
	}
	// What is not in the trash is not deleted by its commands.
	if err := DeleteTrash([]string{a}); err == nil {
		t.Error("DeleteTrash took a path outside the trash")
	}
	if _, err := os.Stat(a); err != nil {
		t.Fatal("DeleteTrash deleted a file outside the trash")
	}
	items, _ = Trash()
	if len(items) != 1 {
		t.Fatalf("the trash holds %d items after restoring", len(items))
	}
	if err := DeleteTrash([]string{items[0].Path}); err != nil {
		t.Fatal(err)
	}
	if items, _ = Trash(); len(items) != 0 {
		t.Errorf("the trash holds %d items after deleting", len(items))
	}
	if left := names(t, filepath.Join(homeTrash(), "info")); len(left) != 0 {
		t.Errorf("notes left in the trash: %v", left)
	}
	_ = Delete(0, []string{back[0], back[1]}, false)
	if err := EmptyTrash(0); err != nil {
		t.Fatal(err)
	}
	if items, _ = Trash(); len(items) != 0 {
		t.Errorf("the trash holds %d items after emptying", len(items))
	}
}

// A file of another file system than the user's home goes to a trash at
// the top of its own, and comes back from there. It writes to the real
// disk's own trash: run when asked.
func TestTrashOfAnotherDisk(t *testing.T) {
	root := os.Getenv("MYFILES_TRASH_TEST")
	if root == "" {
		t.Skip("set MYFILES_TRASH_TEST to a folder on another file system than the temporary one")
	}
	trashMounts = fsys.Mounts
	defer func() { trashMounts = func() []fsys.Mount { return nil } }()
	dir, err := os.MkdirTemp(root, "trash-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	a := write(t, filepath.Join(dir, "far.txt"), "far")
	if err := Delete(0, []string{a}, false); err != nil {
		t.Fatal(err)
	}
	var mine *TrashItem
	items, _ := Trash()
	for i := range items {
		if items[i].From == dir {
			mine = &items[i]
		}
	}
	if mine == nil || mine.Name != "far.txt" {
		t.Fatalf("the file is not in the trash: %+v", items)
	}
	if strings.HasPrefix(mine.Path, homeTrash()) {
		t.Errorf("kept in the home's trash: %s", mine.Path)
	}
	t.Logf("kept as %s", mine.Path)
	back, err := RestoreTrash([]string{mine.Path})
	if err != nil || len(back) != 1 || back[0] != a || read(t, a) != "far" {
		t.Fatalf("restored %v: %v", back, err)
	}
}

func TestTransfer(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	write(t, filepath.Join(src, "a.txt"), "aaa")
	write(t, filepath.Join(src, "dir", "b.txt"), "bbb")
	write(t, filepath.Join(src, "dir", "deep", "c.txt"), "ccc")
	if err := os.Symlink("b.txt", filepath.Join(src, "dir", "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(src, "a.txt"), 0o600); err != nil {
		t.Fatal(err)
	}
	var asked []Conflict
	var last Progress
	answer := Resolution{Answer: AnswerSkip}
	SetHost(Host{
		Conflict: func(c Conflict) Resolution { asked = append(asked, c); return answer },
		Progress: func(p Progress) { last = p },
	})
	defer SetHost(Host{})
	sources := []string{filepath.Join(src, "a.txt"), filepath.Join(src, "dir")}
	if err := Copy(0, sources, dst); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(dst, "a.txt")) != "aaa" || read(t, filepath.Join(dst, "dir", "deep", "c.txt")) != "ccc" {
		t.Fatal("the copies do not hold what the originals do")
	}
	if to, _ := os.Readlink(filepath.Join(dst, "dir", "link")); to != "b.txt" {
		t.Errorf("a link was copied as %q", to)
	}
	if info, _ := os.Stat(filepath.Join(dst, "a.txt")); info.Mode().Perm() != 0o600 {
		t.Errorf("the copy's mode is %v", info.Mode())
	}
	if !last.Finished || last.Kind != OpCopy || last.Bytes != 9 {
		t.Errorf("the last progress: %+v", last)
	}
	if len(asked) != 0 {
		t.Errorf("asked about %d conflicts where there were none", len(asked))
	}
	for _, e := range names(t, dst) {
		if strings.Contains(e, ".part") {
			t.Errorf("a part of a copy was left: %s", e)
		}
	}

	// Again: both names are taken. Skipped, the targets stay.
	write(t, filepath.Join(src, "a.txt"), "new")
	if err := Copy(0, sources, dst); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 2 || asked[0].Dir || !asked[1].Dir || !asked[0].More || asked[1].More {
		t.Fatalf("asked: %+v", asked)
	}
	if read(t, filepath.Join(dst, "a.txt")) != "aaa" {
		t.Error("a skipped file was replaced")
	}
	// Replaced, and merged: asked about what is inside the folder too.
	asked, answer = nil, Resolution{Answer: AnswerReplace}
	write(t, filepath.Join(src, "dir", "new.txt"), "nnn")
	if err := Copy(0, sources, dst); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(dst, "a.txt")) != "new" || read(t, filepath.Join(dst, "dir", "new.txt")) != "nnn" {
		t.Error("replacing did not replace, or merging did not merge")
	}
	if len(asked) < 4 {
		t.Errorf("asked about %d conflicts of a merge", len(asked))
	}
	// For all: asked once for files, once for folders.
	asked, answer = nil, Resolution{Answer: AnswerReplace, All: true}
	if err := Copy(0, sources, dst); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 2 {
		t.Errorf("asked %d times with an answer for all", len(asked))
	}
	// Both kept.
	asked, answer = nil, Resolution{Answer: AnswerKeepBoth}
	if err := Copy(0, sources[:1], dst); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(dst, "a (2).txt")) != "new" {
		t.Errorf("keeping both: %v", names(t, dst))
	}
	// Given up.
	answer = Resolution{Answer: AnswerCancel}
	if err := Copy(0, sources, dst); err != ErrCanceled {
		t.Errorf("a copy given up returned %v", err)
	}
	// A copy beside the original.
	if err := Copy(0, sources, src); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(src, "a (copy).txt")) != "new" || read(t, filepath.Join(src, "dir (copy)", "b.txt")) != "bbb" {
		t.Errorf("copies beside the originals: %v", names(t, src))
	}
	if err := Copy(0, sources[:1], src); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(src, "a (copy 2).txt")); err != nil {
		t.Errorf("a second copy beside the original: %v", names(t, src))
	}
	// Into itself.
	if err := Copy(0, sources[1:], filepath.Join(src, "dir", "deep")); err == nil {
		t.Error("a folder was copied into itself")
	}

	// Moved: gone from where it was.
	away := t.TempDir()
	if err := Move(0, sources, away); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(away, "dir", "deep", "c.txt")) != "ccc" {
		t.Error("the moved folder does not hold its files")
	}
	if _, err := os.Stat(sources[0]); err == nil {
		t.Error("a moved file is still where it was")
	}
	// Moved onto a folder of its name: merged, and gone.
	write(t, filepath.Join(src, "dir", "more.txt"), "mmm")
	answer = Resolution{Answer: AnswerReplace, All: true}
	if err := Move(0, []string{filepath.Join(src, "dir")}, away); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(away, "dir", "more.txt")) != "mmm" {
		t.Error("a folder moved onto another was not merged")
	}
	if _, err := os.Stat(filepath.Join(src, "dir")); err == nil {
		t.Error("a folder merged away is still there")
	}
}

func TestRenameAndNew(t *testing.T) {
	dir := t.TempDir()
	a := write(t, filepath.Join(dir, "a.txt"), "a")
	write(t, filepath.Join(dir, "b.txt"), "b")
	if err := Rename(0, a, "b.txt"); err == nil {
		t.Error("renamed over another file")
	}
	if read(t, filepath.Join(dir, "b.txt")) != "b" {
		t.Fatal("renaming replaced a file")
	}
	if err := Rename(0, a, "c/d"); err == nil {
		t.Error("renamed to a name with a slash")
	}
	if err := Rename(0, a, "c.txt"); err != nil || read(t, filepath.Join(dir, "c.txt")) != "a" {
		t.Errorf("renaming: %v", err)
	}
	var made []string
	for range 3 {
		p, err := NewFolder(dir, "New folder")
		if err != nil {
			t.Fatal(err)
		}
		made = append(made, filepath.Base(p))
	}
	for range 2 {
		p, err := NewFile(dir, "New file.txt")
		if err != nil {
			t.Fatal(err)
		}
		made = append(made, filepath.Base(p))
	}
	want := []string{"New folder", "New folder (2)", "New folder (3)", "New file.txt", "New file (2).txt"}
	if !reflect.DeepEqual(made, want) {
		t.Errorf("made %v", made)
	}
	if err := Delete(0, []string{filepath.Join(dir, "New folder"), filepath.Join(dir, "c.txt")}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "c.txt")); err == nil {
		t.Error("a file deleted for good is there")
	}
	d, err := Describe(filepath.Join(dir, "b.txt"))
	if err != nil || d.Size != 1 || d.Mode != "rw-r--r--" || d.Owner == "" || d.Modified == 0 || d.Volume == "" {
		t.Errorf("Describe: %+v, %v", d, err)
	}
	files, size := Measure(dir, nil, nil)
	if files != 5 || size != 1 {
		t.Errorf("Measure: %d files, %d bytes", files, size)
	}
}

func TestCutMarks(t *testing.T) {
	marks := CutMarks([]string{"/tmp/a b", "/tmp/名"}, true)
	got := map[string]string{}
	for _, m := range marks {
		got[m.Format] = string(m.Data)
	}
	if got[gnomeCopied] != "cut\nfile:///tmp/a%20b\nfile:///tmp/%E5%90%8D" || got[kdeCut] != "1" {
		t.Errorf("the marks of a cut: %q", got)
	}
	reader := func(marks []Mark) func(string) []byte {
		return func(f string) []byte {
			for _, m := range marks {
				if m.Format == f {
					return m.Data
				}
			}
			return nil
		}
	}
	if !WasCut(reader(marks)) || WasCut(reader(CutMarks([]string{"/a"}, false))) || WasCut(reader(nil)) {
		t.Error("WasCut tells cuts wrong")
	}
	if !WasCut(reader([]Mark{{kdeCut, []byte("1")}})) {
		t.Error("KDE's mark of a cut is not read")
	}
	if p, ok := pathOfURI("file:///tmp/a%20b"); !ok || p != "/tmp/a b" {
		t.Errorf("pathOfURI: %q", p)
	}
	if _, ok := pathOfURI("https://example.com/x"); ok {
		t.Error("a web address was taken for a file")
	}
}

func TestThumbnail(t *testing.T) {
	if !havePixbuf() {
		t.Skip("gdk-pixbuf is not here")
	}
	dir := t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 800, 400))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Set(i/4%800, i/4/800, color.RGBA{200, 40, 40, 255})
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "red.png")
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	th, err := Thumbnail(path, 96)
	if err != nil {
		t.Fatal(err)
	}
	if th.Rect.Dx() != 96 || th.Rect.Dy() != 48 {
		t.Errorf("the thumbnail is %v", th.Rect)
	}
	if c := th.RGBAAt(40, 20); c.R < 190 || c.G > 50 || c.A != 255 {
		t.Errorf("the thumbnail's colour is %v", c)
	}
	kept, _ := filepath.Glob(filepath.Join(thumbCache(), "normal", "*.png"))
	if len(kept) != 1 {
		t.Fatalf("%d thumbnails kept", len(kept))
	}
	notes := thumbText(kept[0])
	if notes["Thumb::URI"] != uriOfPath(path) || notes["Thumb::MTime"] == "" {
		t.Errorf("the kept thumbnail notes %v", notes)
	}
	// From what was kept: the file itself is not read again.
	before, _ := os.Stat(kept[0])
	if _, err := Thumbnail(path, 96); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.Stat(kept[0]); !after.ModTime().Equal(before.ModTime()) {
		t.Error("the thumbnail was made again")
	}
	// The file changed: made anew.
	os.Chtimes(path, time.Time{}, time.Now().Add(-time.Hour))
	if _, err := Thumbnail(path, 96); err != nil {
		t.Fatal(err)
	}
	if now := thumbText(kept[0]); now["Thumb::MTime"] == notes["Thumb::MTime"] {
		t.Error("the thumbnail of a changed file was kept")
	}
	// No picture of what is none, and no second try.
	text := write(t, filepath.Join(dir, "a.txt"), "text")
	if _, err := Thumbnail(text, 96); err == nil {
		t.Error("a text file has a thumbnail")
	}
}

func TestMenu(t *testing.T) {
	if look("tar") == "" {
		t.Skip("there is no tar")
	}
	dir := t.TempDir()
	a := write(t, filepath.Join(dir, "a.txt"), "aaa")
	b := write(t, filepath.Join(dir, "b.txt"), "bbb")
	write(t, filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "Thunar", "uca.xml"), `<?xml version="1.0"?><actions>
<action><icon>x</icon><name>Touch</name><command>touch %d/touched-%n</command><patterns>*.txt</patterns><text-files/></action>
<action><name>Folders only</name><command>true</command><patterns>*</patterns><directories/></action>
<action><name>Grouped</name><submenu>Group</submenu><command>touch %F.g</command><patterns>*</patterns><text-files/><other-files/></action>
</actions>`)
	m, err := LoadMenu(0, []string{a, b}, "")
	if err != nil {
		t.Fatal(err)
	}
	find := func(items []MenuItem, text string) *MenuItem {
		for i := range items {
			if strings.HasPrefix(items[i].Text, text) || items[i].Verb == text {
				return &items[i]
			}
		}
		return nil
	}
	if find(m.Items(), "Folders only") != nil {
		t.Error("an action for folders shows for files")
	}
	tar := find(m.Items(), "compress-tar")
	if tar == nil {
		t.Fatalf("no item packs files: %+v", m.Items())
	}
	if _, err := m.Invoke(tar.ID); err != nil {
		t.Fatal(err)
	}
	packed := filepath.Join(dir, filepath.Base(dir)+".tar.gz")
	if _, err := os.Stat(packed); err != nil {
		t.Fatalf("no archive: %v", names(t, dir))
	}
	touch := find(m.Items(), "Touch")
	if touch == nil {
		t.Fatal("Thunar's action is not in the menu")
	}
	if _, err := m.Invoke(touch.ID); err != nil {
		t.Fatal(err)
	}
	group := find(m.Items(), "Group")
	if group == nil || group.Sub == 0 || len(m.Submenu(group.Sub)) != 1 {
		t.Fatalf("the action's submenu: %+v", group)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(dir, "touched-a.txt")); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Join(dir, "touched-a.txt")); err != nil {
		t.Errorf("the action did not run: %v", names(t, dir))
	}
	m.Close()

	m, _ = LoadMenu(0, []string{packed}, "")
	ex := find(m.Items(), "extract")
	if ex == nil {
		t.Fatalf("no item unpacks an archive: %+v", m.Items())
	}
	if _, err := m.Invoke(ex.ID); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(dir, filepath.Base(dir), "a.txt")); got != "aaa" {
		t.Errorf("unpacked: %q", got)
	}
	// Of a folder's background: the folder's own actions.
	m, _ = LoadMenu(0, nil, dir)
	if find(m.Items(), "Folders only") == nil {
		t.Errorf("a folder's menu lacks the action for folders: %+v", m.Items())
	}
	if _, err := ContextMenu(0, nil, dir, 0, 0); err != ErrUnsupported {
		t.Errorf("ContextMenu: %v", err)
	}
}

// Another program's call over the session's bus reaches the program.
func TestServe(t *testing.T) {
	if _, err := exec.LookPath("gdbus"); err != nil || os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		t.Skip("there is no session bus to call over")
	}
	if _, err := sessionBus(); err != nil {
		t.Skip(err)
	}
	glib, _ := dlopen("libglib-2.0.so.0")
	var iterate func(ctx ptr, block bool) bool
	if !bind(glib, &iterate, "g_main_context_iteration") {
		t.Skip("no main loop to run")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	got := make(chan []string, 4)
	stop := Serve(Requests{
		ShowItems:   func(paths []string) { got <- append([]string{"items"}, paths...) },
		ShowFolders: func(paths []string) { got <- append([]string{"folders"}, paths...) },
	})
	defer stop()
	// The bus's messages are read by a main loop, which the program's
	// windows run and the test runs here. Whoever has the name answers:
	// asked by our own unique name, it is us.
	conn, _ := sessionBus()
	var uniqueName func(conn ptr) ptr
	gio, _ := dlopen("libgio-2.0.so.0")
	bind(gio, &uniqueName, "g_dbus_connection_get_unique_name")
	dest := goStr(uniqueName(conn))
	done := make(chan error, 1)
	go func() {
		out, err := exec.Command("gdbus", "call", "--session", "--dest", dest, "--object-path", busPath,
			"--method", busName+".ShowItems", "['file:///tmp/a%20b', 'https://x/y']", "").CombinedOutput()
		if err != nil {
			err = &exec.Error{Name: string(out), Err: err}
		}
		done <- err
	}()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		iterate(0, false)
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			select {
			case call := <-got:
				if !reflect.DeepEqual(call, []string{"items", "/tmp/a b"}) {
					t.Errorf("the call came as %q", call)
				}
			default:
				t.Error("the call was answered, and told to nobody")
			}
			return
		default:
			time.Sleep(5 * time.Millisecond)
		}
	}
	t.Error("the call was not answered")
}

func TestDefaultFileManager(t *testing.T) {
	if !have() {
		t.Skip("the desktop's libraries are not here")
	}
	exe, _ := os.Executable()
	before := DefaultFileManager(exe)
	if before.Folders || before.Shortcut {
		t.Fatalf("registered before anything was: %+v", before)
	}
	was := folderDefault()
	if err := SetDefaultFileManager(exe, Default{Folders: true, Shortcut: true}); err != nil {
		t.Fatal(err)
	}
	if got := DefaultFileManager(exe); !got.Folders || !got.Shortcut {
		t.Errorf("after registering: %+v", got)
	}
	if got := folderDefault(); got != desktopID {
		t.Errorf("folders open with %q", got)
	}
	service := read(t, servicePath())
	if !strings.Contains(service, "Exec="+quoteExec(exe)+" --file-manager-service") {
		t.Errorf("the bus starts: %s", service)
	}
	if err := SetDefaultFileManager(exe, Default{}); err != nil {
		t.Fatal(err)
	}
	if got := DefaultFileManager(exe); got.Folders || got.Shortcut {
		t.Errorf("after giving it back: %+v", got)
	}
	if got := folderDefault(); got != was {
		t.Errorf("folders open with %q, and did with %q", got, was)
	}
	for _, path := range []string{servicePath(), ownEntryPath(), backupPath()} {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("%s was left", path)
		}
	}
}

// xfKeys are the keys of the Xfce the tests have.
var xfKeys = map[string]string{}

func fakeXfconf(args ...string) (string, error) {
	var prop, set string
	list := false
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-l":
			list = true
		case "-p":
			i++
			prop = args[i]
		case "-s":
			i++
			set = args[i]
		case "-c":
			i++
		}
	}
	switch {
	case list:
		out := ""
		for k, v := range xfKeys {
			out += k + "  " + v + "\n"
		}
		return out, nil
	case set != "":
		xfKeys[prop] = set
		return "", nil
	}
	v, ok := xfKeys[prop]
	if !ok {
		return "", os.ErrNotExist
	}
	return v + "\n", nil
}

// On Xfce the keys that start Thunar by its name start the preferred
// file manager while the program is it, and Thunar again after; a key
// the user set since to something else is left.
func TestXfceKeys(t *testing.T) {
	xfKeys = map[string]string{
		"/commands/custom/<Super>e":        "thunar",
		"/commands/custom/<Primary><Alt>f": "thunar",
		"/commands/custom/<Primary><Alt>t": "exo-open --launch TerminalEmulator",
		"/commands/default/<Super>e":       "thunar",
		"/commands/custom/override":        "true",
	}
	keysCommand := quoteExec("/opt/my/files")
	keys := takeKeys("/opt/my/files")
	if xfKeys["/commands/custom/<Super>e"] != keysCommand || xfKeys["/commands/custom/<Primary><Alt>f"] != keysCommand {
		t.Fatalf("the keys: %v", xfKeys)
	}
	if xfKeys["/commands/default/<Super>e"] != "thunar" || xfKeys["/commands/custom/<Primary><Alt>t"] != "exo-open --launch TerminalEmulator" {
		t.Fatalf("keys that were not Thunar's own changed: %v", xfKeys)
	}
	xfKeys["/commands/custom/<Primary><Alt>f"] = "nautilus"
	giveKeys("/opt/my/files", keys)
	if xfKeys["/commands/custom/<Super>e"] != "thunar" || xfKeys["/commands/custom/<Primary><Alt>f"] != "nautilus" {
		t.Fatalf("the keys given back: %v", xfKeys)
	}
}

package index

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"myfiles/internal/fsys"
	"myfiles/internal/search"
)

// walked is the paths a walk of a folder finds, under the folder, sorted,
// with what each is beside a file.
func walked(t *testing.T, root string, skip func(string) bool) []string {
	t.Helper()
	sc := NewScratch(t.TempDir())
	defer sc.Close()
	scans, rootID, err := Walk(context.Background(), root, WalkOptions{Scratch: sc, Skip: skip})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, s := range scans {
		n += s.Len()
	}
	ix := Build(root+"/", rootID, scans, false)
	if ix.Len() != n+1 {
		t.Errorf("%d files met, %d rows: a folder was read twice", n, ix.Len()-1)
	}
	var out []string
	for r := 1; r < ix.Len(); r++ {
		p := strings.TrimPrefix(string(ix.appendPath(nil, Row(r))), root+"/")
		if ix.flags[r]&FlagDir != 0 {
			p += "/"
		}
		if ix.flags[r]&FlagLink != 0 {
			p += " (link)"
		}
		if ix.flags[r]&FlagHidden != 0 {
			p += " (hidden)"
		}
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// A walk reads each folder once, goes through no link, tells names that
// differ in case apart, and leaves unread what it is told to.
func TestWalkLinux(t *testing.T) {
	root := realDir(t)
	for _, f := range []string{"real/a.txt", "real/deep/b.txt", "other/c.txt", "top.txt", ".config/x", "Docs/upper.txt", "docs/lower.txt", "cache/big/blob"} {
		os.MkdirAll(filepath.Join(root, filepath.Dir(f)), 0o755)
		os.WriteFile(filepath.Join(root, f), []byte("xyz"), 0o644)
	}
	os.Symlink("real", filepath.Join(root, "link"))
	os.Symlink("top.txt", filepath.Join(root, "file-link"))
	os.Symlink("nowhere", filepath.Join(root, "dangling"))
	// A link to the folder above: followed, it would never end.
	os.Symlink("..", filepath.Join(root, "real", "up"))
	os.Mkdir(filepath.Join(root, "locked"), 0o000)
	defer os.Chmod(filepath.Join(root, "locked"), 0o755)
	got := walked(t, root, func(path string) bool { return path == filepath.Join(root, "cache") })
	wanted := []string{
		".config/ (hidden)", ".config/x", "Docs/", "Docs/upper.txt", "cache/", "dangling (link)",
		"docs/", "docs/lower.txt", "file-link (link)", "link/ (link)", "locked/",
		"other/", "other/c.txt", "real/", "real/a.txt", "real/deep/", "real/deep/b.txt", "real/up/ (link)", "top.txt",
	}
	if !slices.Equal(got, wanted) {
		t.Errorf("the walk finds\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(wanted, "\n"))
	}
	// A folder that is itself a link is read: it was asked for.
	if got := walked(t, filepath.Join(root, "link"), nil); !slices.Equal(got, []string{"a.txt", "deep/", "deep/b.txt", "up/ (link)"}) {
		t.Errorf("a walk of the link finds %v", got)
	}
	// Sizes and times.
	scans, rootID, err := Walk(context.Background(), filepath.Join(root, "other"), WalkOptions{})
	if err != nil || len(scans) == 0 {
		t.Fatal(err)
	}
	ix := Build(root+"/other/", rootID, scans, false)
	if ix.Len() != 2 || ix.size[1] != 3 || time.Since(time.Unix(int64(ix.mtime[1]), 0)) > time.Minute || ix.ctime[1] == 0 || ix.atime[1] == 0 {
		t.Errorf("c.txt: %d rows, size %d, times %d %d %d", ix.Len(), ix.size[1], ix.mtime[1], ix.ctime[1], ix.atime[1])
	}
}

// A walk of the root stays on the root's file system: what is mounted in
// it is noted, and not read.
func TestWalkStopsAtMounts(t *testing.T) {
	var inner string
	for _, m := range fsys.Mounts() {
		// A mount directly in the root, as /proc.
		if m.Point != "/" && filepath.Dir(m.Point) == "/" && m.Point == "/proc" {
			inner = m.Point
		}
	}
	if inner == "" {
		t.Skip("nothing is mounted at /proc")
	}
	w := &walker{ctx: context.Background()}
	p := []byte("/\x00")
	var st unix.Statx_t
	if statx(unix.AT_FDCWD, &p[0], 0, &st) != nil {
		t.Skip("the root cannot be asked about")
	}
	w.mount, w.byMount = st.Mnt_id, true
	q := []byte(inner + "\x00")
	var in unix.Statx_t
	if err := statx(unix.AT_FDCWD, &q[0], 0, &in); err != nil {
		t.Fatal(err)
	}
	if !w.elsewhere(&in) {
		t.Errorf("%s is not told to be a mount", inner)
	}
}

// Names that differ in case only are two files, found each by its path.
func TestCaseTellsNamesApart(t *testing.T) {
	tr := newTree()
	tr.scan.AddString(Entry{ID: 200, Parent: treeRoot, Flags: FlagDir}, "Docs")
	tr.scan.AddString(Entry{ID: 201, Parent: treeRoot, Flags: FlagDir}, "docs")
	tr.scan.AddString(Entry{ID: 202, Parent: 200}, "Readme.md")
	tr.scan.AddString(Entry{ID: 203, Parent: 201}, "readme.md")
	v := tr.view(nil)
	want(t, find(t, v, "readme", "/d/Docs"), "/d/Docs/Readme.md")
	want(t, find(t, v, "readme", "/d/docs"), "/d/docs/readme.md")
	if _, ok := v.Resolve("/d/DOCS"); ok {
		t.Error("a path in another case names a folder")
	}
	// A file made beside one whose name differs in case is another file.
	v.Apply(Change{Entry{ID: 300, Parent: 201}, "README.md"}, nil)
	want(t, find(t, v, "readme", "/d/docs"), "/d/docs/README.md", "/d/docs/readme.md")
	want(t, find(t, v, "/d/docs/", ""), "/d/docs/README.md", "/d/docs/readme.md")
	want(t, find(t, v, "/d/Docs/read", ""), "/d/Docs/Readme.md")
	got := find(t, v, "docs/readme", "")
	sort.Strings(got)
	want(t, got, "/d/Docs/Readme.md", "/d/docs/README.md", "/d/docs/readme.md")
}

// The rules as paths with slashes write them, and those that keep
// folders from being read.
func TestRulesLinux(t *testing.T) {
	home, _ := os.UserHomeDir()
	t.Setenv("MYFILES_TEST_DIR", "/d/work")
	rs := NewRules([]Rule{
		{Pattern: "/d/cache/", Effect: Skip},
		{Pattern: "~/.cache", Effect: Skip},
		{Pattern: "$MYFILES_TEST_DIR/2024", Effect: Skip},
		{Pattern: "$MYFILES_NOT_SET/x", Effect: Skip},
		{Pattern: "node_modules", Effect: Skip},
		{Pattern: "*.bak", Effect: Skip},
		{Pattern: "src/gen", Effect: Skip},
		{Pattern: `/^tmp-/`, Effect: Skip},
		{Pattern: "/d/proc", Effect: Low},
	}, nil)
	skip := skipOf("/d/", rs)
	for path, want := range map[string]bool{
		"/d/cache": true, "/d/cache2": false, "/d/work/cache": false,
		home + "/.cache": true, "/d/work/2024": true, "/d/work": false,
		"/d/a/node_modules": true, "/d/a/Node_Modules": true, "/d/x.bak": true,
		"/d/src/gen": true, "/d/other/src/gen": false, "/d/a/tmp-1": true, "/d/a/tmp": false,
	} {
		if got := skip(path); got != want {
			t.Errorf("%s: left unread %v, want %v", path, got, want)
		}
	}
	// What the program leaves unread by itself, a rule of the folder
	// brings back.
	if !rs.Skips("/d/sys", "sys", true) || rs.Skips("/d/proc", "proc", true) {
		t.Error("a rule of a folder does not bring back what is left unread unasked")
	}
	// A rule between slashes is a path unless it reads as an expression.
	v := sample().view([]Rule{{Pattern: "/d/Windows/", Effect: Exclude}, {Pattern: `/^old /`, Effect: Exclude}})
	want(t, find(t, v, "report", ""), "/d/work/report.docx", "/d/work/2024/report-final.docx")
	// Left unread is left out, where it was read all the same.
	v = sample().view([]Rule{{Pattern: "/d/work/2024", Effect: Skip}})
	want(t, find(t, v, "report", ""), "/d/Windows/System32/report.dll", "/d/work/report.docx")
	if def := NewRules(DefaultRules(), nil); !def.Skips("/tmp", "tmp", false) || !def.Skips(home+"/.cache", "", false) || def.Skips(home, "", false) {
		t.Error("the rules of a first run leave unread what they should not, or not what they should")
	}
}

// What is left unread by the program itself: the trash and lost+found at
// the top of a volume, and nowhere else.
func TestUnread(t *testing.T) {
	skip := unread()
	home, _ := os.UserHomeDir()
	for path, want := range map[string]bool{
		"/proc": true, "/sys": true, "/lost+found": true, "/.Trash-1000": true,
		home + "/.local/share/Trash": true, home + "/lost+found": false, home + "/proc": false,
		"/usr": false, home: false,
	} {
		if os.Getenv("XDG_DATA_HOME") != "" && strings.Contains(path, "Trash") && path != "/.Trash-1000" {
			continue
		}
		if got := skip(path); got != want {
			t.Errorf("%s: left unread %v, want %v", path, got, want)
		}
	}
}

// A search in a folder the index does not read is told to be of a folder
// no index covers, and reads the folder.
func TestSearchInUnread(t *testing.T) {
	dir := realDir(t)
	os.MkdirAll(filepath.Join(dir, "kept"), 0o755)
	os.MkdirAll(filepath.Join(dir, "blobs", "deep"), 0o755)
	os.WriteFile(filepath.Join(dir, "kept", "wombat-a.txt"), nil, 0o644)
	os.WriteFile(filepath.Join(dir, "blobs", "deep", "wombat-b.txt"), nil, 0o644)
	changed := make(chan struct{}, 1)
	m := NewManager(Config{Dir: t.TempDir(), Extra: []string{dir}, Rules: []Rule{{Pattern: filepath.Join(dir, "blobs"), Effect: Skip}},
		Changed: func() {
			select {
			case changed <- struct{}{}:
			default:
			}
		}})
	for _, d := range localDrives() {
		m.cfg.Off = append(m.cfg.Off, d.Root)
	}
	m.Start()
	t.Cleanup(m.Close)
	eventuallyAll(t, m, changed, "wombat", dir, filepath.Join(dir, "kept", "wombat-a.txt"))
	req := &Request{Query: search.ParseQuery("wombat", search.DefaultOptions(), ':', nil), Scope: filepath.Join(dir, "blobs"), Limit: 10}
	if f := m.Search(context.Background(), req); !f.Uncovered {
		t.Fatalf("a folder left unread is said to be covered: %+v", f)
	}
	f, err := m.SearchFolder(context.Background(), req)
	if err != nil || len(f.Results) != 1 || f.Results[0].Path != filepath.Join(dir, "blobs", "deep", "wombat-b.txt") {
		t.Fatalf("found %+v, %v", f.Results, err)
	}
	// The folder itself is in the index, as a folder the rules leave
	// out: found when they are set aside.
	req = &Request{Query: search.ParseQuery("*blobs", search.DefaultOptions(), ':', nil), Scope: dir, Limit: 10}
	if f := m.Search(context.Background(), req); len(f.Results) != 1 {
		t.Fatalf("the folder left unread is found %d times", len(f.Results))
	}
}

// A path under a part of a volume mounted elsewhere is the volume's own
// path, where the volume is mounted whole too.
func TestRealPath(t *testing.T) {
	for _, m := range fsys.Mounts() {
		if m.Within == "/" || m.Point == "/" {
			continue
		}
		var whole string
		for _, o := range fsys.Mounts() {
			if o.Dev == m.Dev && o.FileSystem == m.FileSystem && o.Within == "/" {
				whole = o.Point
			}
		}
		if whole == "" {
			continue
		}
		if at, _ := mountOf(m.Point); at.Point != m.Point || at.Within != m.Within {
			// Something else is mounted over it.
			continue
		}
		got, ok := realPath(m.Point + "/some/file")
		if !ok || !strings.HasSuffix(got, m.Within+"/some/file") || got == m.Point+"/some/file" {
			t.Errorf("%s (%s of %s): its files are said to be at %q", m.Point, m.Within, m.Device, got)
		}
		t.Logf("%s is %s", m.Point, strings.TrimSuffix(got, "/some/file"))
		return
	}
	if got, ok := realPath("/usr/lib"); !ok || got != "/usr/lib" {
		t.Errorf("/usr/lib is said to be at %q", got)
	}
	t.Log("no part of a volume is mounted beside the whole of it here")
}

// The files of an index are mapped, and what building takes is not the
// program's own memory.
func TestMappedLinux(t *testing.T) {
	dir := t.TempDir()
	sc := NewScratch(dir)
	b := sc.Bytes(1 << 20)
	if !inMapped(b) {
		t.Fatal("a scratch's memory is the program's own")
	}
	for i := range b {
		b[i] = byte(i)
	}
	rest(b)
	if b[12345] != byte(12345%256) {
		t.Fatal("memory given back did not come back as it was")
	}
	heap := make([]byte, 1<<16)
	heap[100] = 7
	rest(heap)
	if heap[100] != 7 {
		t.Fatal("the program's own memory was emptied")
	}
	sc.Close()
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("a scratch left %d files", len(left))
	}
}

// A drive read again and found as it was keeps its index's file.
func TestRereadUnchanged(t *testing.T) {
	dir := realDir(t)
	os.MkdirAll(filepath.Join(dir, "sub"), 0o755)
	os.WriteFile(filepath.Join(dir, "sub", "numbat.txt"), nil, 0o644)
	changed := make(chan struct{}, 1)
	m := NewManager(Config{Dir: t.TempDir(), Extra: []string{dir}, Changed: func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	}})
	for _, d := range localDrives() {
		m.cfg.Off = append(m.cfg.Off, d.Root)
	}
	m.Start()
	t.Cleanup(m.Close)
	eventuallyAll(t, m, changed, "numbat", dir, filepath.Join(dir, "sub", "numbat.txt"))
	files := func() []string {
		got, _ := filepath.Glob(filepath.Join(m.cfg.Dir, "*.idx"))
		return got
	}
	built := func() time.Time {
		for _, d := range m.Drives() {
			if rootKey(d.Root) == rootKey(dir) {
				return d.Built
			}
		}
		return time.Time{}
	}
	before, was := files(), built()
	if len(before) != 1 {
		t.Fatalf("the index's files: %v", before)
	}
	// Read again a second later, with nothing changed.
	time.Sleep(1100 * time.Millisecond)
	m.Rebuild(dir)
	for deadline := time.Now().Add(10 * time.Second); !built().After(was); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the folder was not read again")
		}
	}
	if after := files(); !slices.Equal(after, before) {
		t.Errorf("read again and found the same, the index was written anew: %v, then %v", before, after)
	}
	// With something changed where nothing listens... the folder is
	// listened to, so the change comes by itself.
	os.WriteFile(filepath.Join(dir, "sub", "numbat-2.txt"), nil, 0o644)
	eventuallyAll(t, m, changed, "numbat", dir, filepath.Join(dir, "sub", "numbat.txt"), filepath.Join(dir, "sub", "numbat-2.txt"))
}

// The machine's own volumes, read, followed and searched as the program
// does: MYFILES_INDEX_LIVE_TEST=1 asks for it, as it reads every volume.
func TestLiveVolumes(t *testing.T) {
	if os.Getenv("MYFILES_INDEX_LIVE_TEST") == "" {
		t.Skip("set MYFILES_INDEX_LIVE_TEST=1 to read and follow the machine's volumes")
	}
	changed := make(chan struct{}, 1)
	m := NewManager(Config{Dir: t.TempDir(), Rules: DefaultRules(), Changed: func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	}})
	start := time.Now()
	m.Start()
	t.Cleanup(m.Close)
	for deadline := time.Now().Add(5 * time.Minute); ; time.Sleep(100 * time.Millisecond) {
		ready, drives := true, m.Drives()
		for _, d := range drives {
			ready = ready && (d.State == StateReady && d.Live || d.State == StateOff || d.State == StateFailed)
		}
		if ready && len(drives) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the volumes are not read: %+v", drives)
		}
	}
	t.Logf("all volumes ready %v after the start", time.Since(start).Round(time.Millisecond))
	for _, d := range m.Drives() {
		t.Logf("%-14s %-6s state %d files %d dirs %d took %v live %v partial %v %s", d.Root, d.FileSystem, d.State, d.Files, d.Dirs, d.Took, d.Live, d.Partial, d.Err)
	}
	t.Logf("folders listened to yet: %d left of the share", watchesLeft().Load())
	search := func(query, scope string) Found {
		req := &Request{Query: search.ParseQuery(query, search.DefaultOptions(), ':', nil), Scope: scope, Limit: 5}
		at := time.Now()
		f := m.Search(context.Background(), req)
		t.Logf("%q in %q: %d of %d in %v, uncovered %v", query, scope, len(f.Results), f.Total, time.Since(at).Round(time.Microsecond), f.Uncovered)
		for _, r := range f.Results {
			t.Logf("    %s", r.Path)
		}
		return f
	}
	home, _ := os.UserHomeDir()
	search("readme", "")
	search("readme", home)
	if f := search("e", filepath.Join(home, ".cache")); !f.Uncovered {
		t.Error("the cache is said to be covered")
	}
	if f := search("e", "/proc"); !f.Uncovered {
		t.Error("/proc is said to be covered")
	}
	// A part of a volume mounted in the user's folder is searched where
	// the volume has it, and told of by the path asked with.
	for _, mt := range fsys.Mounts() {
		if mt.Within == "/" || !fsys.Within(mt.Point, home) {
			continue
		}
		if real, _ := realPath(mt.Point); real == mt.Point {
			continue
		}
		f := search("e", mt.Point)
		if f.Uncovered {
			t.Errorf("%s is not covered", mt.Point)
		}
		for _, r := range f.Results {
			if !fsys.Within(r.Path, mt.Point) {
				t.Errorf("found %s when asked in %s", r.Path, mt.Point)
			}
		}
		if len(f.Results) > 0 {
			if r, _, ok := m.Lookup(f.Results[0].Path); !ok || r.Path != f.Results[0].Path {
				t.Errorf("%s is not looked up by the path it was found by: %+v %v", f.Results[0].Path, r, ok)
			}
		}
		break
	}
	// A file made in the user's folder is found at once.
	name := "myfiles-live-test-" + time.Now().Format("150405.000") + ".tmp"
	path := filepath.Join(home, name)
	if err := os.WriteFile(path, nil, 0o644); err == nil {
		defer os.Remove(path)
		eventuallyAll(t, m, changed, strings.TrimSuffix(name, ".tmp"), home, path)
		os.Remove(path)
		eventuallyAll(t, m, changed, strings.TrimSuffix(name, ".tmp"), home)
	}
}

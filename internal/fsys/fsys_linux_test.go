package fsys

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestSplitUnix(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want []string
	}{
		{`/`, []string{`/`}},
		{`/home/fish`, []string{`/`, `/home`, `/home/fish`}},
	} {
		parts := Split(tc.in)
		if len(parts) != len(tc.want) {
			t.Fatalf("%s: %v", tc.in, parts)
		}
		for i, p := range parts {
			if p.Path != tc.want[i] {
				t.Errorf("%s: part %d is %q, want %q", tc.in, i, p.Path, tc.want[i])
			}
		}
	}
	for in, want := range map[string]string{
		`/home/fish/`:   `/home/fish`,
		`/a/../b/./c`:   `/b/c`,
		`//usr//lib`:    `/usr/lib`,
		`relative/path`: ``,
	} {
		if got, _ := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
	if p, ok := Parent("/usr"); !ok || p != "/" {
		t.Errorf("the parent of /usr is %q", p)
	}
	if _, ok := Parent("/"); ok {
		t.Error("the root has a parent")
	}
	if !Within("/usr/lib", "/usr") || !Within("/usr", "/") || Within("/usrx", "/usr") {
		t.Error("Within tells folders wrong")
	}
}

// A listing tells files, folders, links by what they lead to, hidden
// names and those a .hidden file lists.
func TestListLinux(t *testing.T) {
	dir := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(filepath.Join(dir, "file.txt"), []byte("12345"), 0o644))
	must(os.Mkdir(filepath.Join(dir, "folder"), 0o755))
	must(os.Symlink("folder", filepath.Join(dir, "to-folder")))
	must(os.Symlink("file.txt", filepath.Join(dir, "to-file")))
	must(os.Symlink("nowhere", filepath.Join(dir, "dangling")))
	must(os.WriteFile(filepath.Join(dir, ".dot"), nil, 0o644))
	must(os.WriteFile(filepath.Join(dir, "listed"), nil, 0o644))
	must(os.WriteFile(filepath.Join(dir, ".hidden"), []byte("listed\n"), 0o644))
	must(os.WriteFile(filepath.Join(dir, "名字 with space"), nil, 0o444))
	l, err := List(context.Background(), dir)
	must(err)
	got := map[string]Entry{}
	for _, e := range l.Entries {
		got[e.Name] = e
	}
	if len(got) != 9 {
		t.Fatalf("%d entries: %v", len(got), l.Entries)
	}
	for name, want := range map[string]Attr{
		"file.txt": 0, "folder": AttrDir, "to-folder": AttrDir | AttrLink, "to-file": AttrLink,
		"dangling": AttrLink, ".dot": AttrHidden, "listed": AttrHidden, ".hidden": AttrHidden,
		"名字 with space": AttrReadOnly,
	} {
		e, ok := got[name]
		if !ok {
			t.Errorf("%s is not listed", name)
		} else if e.Attr != want {
			t.Errorf("%s: attributes %b, want %b", name, e.Attr, want)
		}
	}
	if e := got["file.txt"]; e.Size != 5 || e.ModTime == 0 || e.Created == 0 {
		t.Errorf("file.txt: %+v", e)
	}
	if e := got["to-file"]; e.Size != 5 {
		t.Errorf("a link to a file has the size %d", e.Size)
	}
	if e, err := Stat(filepath.Join(dir, "to-folder")); err != nil || !e.IsDir() || e.Attr&AttrLink == 0 {
		t.Errorf("Stat of a link to a folder: %+v, %v", e, err)
	}
	if _, err := Stat(filepath.Join(dir, "none")); err == nil {
		t.Error("Stat of nothing passed")
	}
	if _, err := List(context.Background(), filepath.Join(dir, "none")); err == nil {
		t.Error("List of nothing passed")
	}
	// Many entries, read on several threads.
	big := t.TempDir()
	for i := range 3000 {
		must(os.WriteFile(filepath.Join(big, "f"+string(rune('a'+i%26))+filepath.Base(t.Name())+itoa(i)), []byte{1}, 0o644))
	}
	l, err = List(context.Background(), big)
	must(err)
	if len(l.Entries) != 3000 {
		t.Fatalf("%d entries of 3000", len(l.Entries))
	}
	for _, e := range l.Entries {
		if e.Size != 1 || e.Name == "" {
			t.Fatalf("an entry of many: %+v", e)
		}
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for ; i > 0; i /= 10 {
		b = append([]byte{byte('0' + i%10)}, b...)
	}
	return string(b)
}

func TestVolumesLinux(t *testing.T) {
	vols := Volumes()
	if len(vols) == 0 || vols[0].Root != "/" {
		t.Fatalf("the root is not the first volume: %+v", vols)
	}
	for _, v := range vols {
		t.Logf("%-28s %-8s kind %d label %q %s  %d/%d GB", v.Root, v.FileSystem, v.Kind, v.Label, v.Device, v.Free>>30, v.Total>>30)
	}
	for _, p := range Places() {
		t.Logf("place %d %s", p.Kind, p.Path)
	}
	if MountPoint("/proc/self") != "/proc" {
		t.Errorf("/proc/self is on %q", MountPoint("/proc/self"))
	}
	if home, ok := KnownFolder("Profile"); !ok || home != Home() {
		t.Errorf("shell:Profile is %q", home)
	}
}

//go:build !windows

package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"myfiles/internal/fsys"
	"myfiles/internal/shell"
)

func TestParse(t *testing.T) {
	home := fsys.Home()
	for _, tc := range []struct {
		name string
		args []string
		want Command
	}{
		{"a path", []string{"/usr/lib"}, Command{Targets: []Target{{Path: "/usr/lib"}}}},
		{"several paths", []string{"/usr/", "/etc//x/.."}, Command{Targets: []Target{{Path: "/usr"}, {Path: "/etc"}}}},
		{"relative", []string{"sub/dir", "..", "."}, Command{Targets: []Target{{Path: "/work/here/sub/dir"}, {Path: "/work"}, {Path: "/work/here"}}}},
		// The names of explorer.exe's switches are folders here.
		{"root", []string{"/root", "/n", "/e"}, Command{Targets: []Target{{Path: "/root"}, {Path: "/n"}, {Path: "/e"}}}},
		{"select", []string{"--select", "/usr/bin/env"}, Command{Targets: []Target{{Path: "/usr/bin", Select: "env"}}}},
		{"select=", []string{"--select=/usr/bin/env", "-n"}, Command{NewWindow: true, Targets: []Target{{Path: "/usr/bin", Select: "env"}}}},
		{"split", []string{"--split", "down", "/a", "/b"}, Command{Split: SplitDown, Targets: []Target{{Path: "/a"}, {Path: "/b"}}}},
		{"file url", []string{"file:///tmp/a%20b/x"}, Command{Targets: []Target{{Path: "/tmp/a b/x"}}}},
		{"file url of this host", []string{"file://localhost/tmp/x"}, Command{Targets: []Target{{Path: "/tmp/x"}}}},
		{"home", []string{"~", "~/x"}, Command{Targets: []Target{{Path: home}, {Path: home + "/x"}}}},
		{"env", []string{"$HOME/x"}, Command{Targets: []Target{{Path: home + "/x"}}}},
		{"shell folder", []string{"shell:Profile/x"}, Command{Targets: []Target{{Path: home + "/x"}}}},
		{"trash", []string{"trash:///"}, Command{Targets: []Target{{Path: shell.RecycleBin}}}},
		{"trash by name", []string{shell.RecycleBin}, Command{Targets: []Target{{Path: shell.RecycleBin}}}},
		{"computer", []string{"computer:///"}, Command{Targets: []Target{{Path: fsys.Computer}}}},
		{"another kind of address", []string{"smb://server/share"}, Command{Delegate: []string{"smb://server/share"}}},
		{"service", []string{"--file-manager-service"}, Command{Service: true}},
	} {
		got, err := Parse(tc.args, "/work/here")
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		tc.want.BenchRounds = 5
		if !reflect.DeepEqual(*got, tc.want) {
			t.Errorf("%s: %v\n got  %+v\n want %+v", tc.name, tc.args, *got, tc.want)
		}
	}
	if _, err := Parse([]string{"--nope"}, ""); err == nil {
		t.Error("an unknown option passed")
	}
}

// A file named on the command line shows chosen in its folder, and what
// is not there is dropped.
func TestResolve(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	cmd, _ := Parse([]string{file, dir, filepath.Join(dir, "none"), shell.RecycleBin}, "")
	if err := cmd.Resolve(); err == nil {
		t.Error("a path that is not there raised no error")
	}
	want := []Target{{Path: dir, Select: "a.txt"}, {Path: dir}, {Path: shell.RecycleBin}}
	if !reflect.DeepEqual(cmd.Targets, want) {
		t.Errorf("resolved to %+v", cmd.Targets)
	}
	if got, err := Find("a.txt", dir); err != nil || got != want[0] {
		t.Errorf("Find of a file: %+v, %v", got, err)
	}
}

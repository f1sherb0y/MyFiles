//go:build !windows && !linux

package shell

// On the platforms the package has not been written for yet everything
// fails with ErrUnsupported.

import (
	"image"
	"os/exec"

	"myfiles/internal/fsys"
)

func icon(path string, attr fsys.Attr, px int, byType bool) (*image.RGBA, error) {
	return nil, ErrUnsupported
}

func ownIcon(name string, attr fsys.Attr) bool { return false }

func typeName(ext string, dir bool) string { return "" }

func open(owner Window, path, dir string) error { return ErrUnsupported }

func apps(path string, all bool) []App { return nil }

func openIn(owner Window, path string, app App) error { return ErrUnsupported }

func setDefaultApp(path string, app App) error { return ErrUnsupported }

func properties(owner Window, paths []string) error { return ErrUnsupported }

func transfer(owner Window, sources []string, destDir string, move bool) error {
	return ErrUnsupported
}

func remove(owner Window, paths []string, permanent bool) error { return ErrUnsupported }

func rename(owner Window, path, newName string) error { return ErrUnsupported }

func newFolder(dir, name string) (string, error) { return "", ErrUnsupported }

func newFile(dir, name string) (string, error) { return "", ErrUnsupported }

func contextMenu(Window, []string, string, int, int) (MenuAction, error) {
	return MenuDone, ErrUnsupported
}

type systemMenu struct{ items []MenuItem }

func loadMenu(Window, []string, string) (*SystemMenu, error) { return nil, ErrUnsupported }

func (s *systemMenu) sub(int) []MenuItem { return nil }

func (s *systemMenu) invoke(int) (MenuAction, error) { return MenuDone, ErrUnsupported }

func (s *systemMenu) close() {}

func openInSystem(string) error { return ErrUnsupported }

func programs() []Program { return nil }

func programID(string) []byte { return nil }

func keepProgram(string, []byte) {}

func hideWindow(*exec.Cmd) {}

func launch(Window, string) error { return ErrUnsupported }

const placeRecycleBin, placeComputer, placeNetwork, placeLinux = "::trash", "::computer", "::network", "::linux"

func trash() ([]TrashItem, error)             { return nil, ErrUnsupported }
func restoreTrash([]string) ([]string, error) { return nil, ErrUnsupported }
func deleteTrash([]string) error              { return ErrUnsupported }
func emptyTrash(Window) error                 { return ErrUnsupported }

func displayName(string) string       { return "" }
func quickAccess() []QuickFolder      { return nil }
func distros() []string               { return nil }
func computers() []string             { return nil }
func shares(string) ([]string, error) { return nil, ErrUnsupported }

func thumbnail(string, int) (*image.RGBA, error) { return nil, ErrUnsupported }

func defaultFileManager(exe string) Default { return Default{} }

func setDefaultFileManager(exe string, d Default) error { return ErrUnsupported }

// There is no marker of a cut on the clipboard, and no sound to turn off.

func cutMarks([]string, bool) []Mark { return nil }

func cutFormats() []string { return nil }

func wasCut(func(string) []byte) bool { return false }

const hasContextMenu, hasProperties = false, false

func describe(string) (Details, error) { return Details{}, ErrUnsupported }

func measure(string, <-chan struct{}, func(int, int64)) (int, int64) { return 0, 0 }

func serve(Requests) func() { return func() {} }

func warm() {}

const hasBackground = false

func setAutostart(string, bool) error { return ErrUnsupported }

func quiet() {}

func trashFolders() []string { return nil }

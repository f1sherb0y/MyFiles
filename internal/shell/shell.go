// Package shell is what a file manager asks of the desktop it runs on:
// the icons and type names of files, opening them, copying, moving and
// deleting them as the system's own file manager does (with its progress,
// its questions about conflicts, and its trash), the system's context
// menu, and making this program the one that opens folders.
//
// This file is the whole of what the rest of the program sees. Each
// platform implements it in files of its own (shell_windows.go and the
// like); nothing outside this package calls the system for these.
//
// Unless said otherwise, functions may be called from any goroutine and
// block until done: call them off the main thread.
package shell

import (
	"encoding/json"
	"errors"
	"image"
	"io"
	"os/exec"

	"myfiles/internal/fsys"
)

// ErrCanceled is returned when the user gave up an operation, as by
// closing its progress window or answering a question with Cancel.
var ErrCanceled = errors.New("shell: canceled")

// ErrUnsupported is returned by what a platform cannot do.
var ErrUnsupported = errors.ErrUnsupported

// Window is the native handle of the window that owns what an operation
// shows (an HWND on Windows), or 0 for none.
type Window uintptr

// Worker is a thread that calls the system for icons and the like: the
// calls of one worker run in order, on one thread set up as the system
// needs (a COM apartment on Windows). Several workers run side by side.
type Worker struct{ w worker }

// NewWorker starts a worker.
func NewWorker() *Worker { return &Worker{w: newWorker()} }

// Do runs fn on the worker's thread, after those queued before it, and
// returns at once.
func (w *Worker) Do(fn func()) { w.w.do(fn) }

// Close stops the worker once what is queued has run.
func (w *Worker) Close() { w.w.close() }

// Icon is the small icon of a file or a directory, as the system's file
// manager shows it, about px pixels wide (the nearest size the system
// keeps; the caller scales it).
//
// With byType, the file is not looked at: the icon is that of its type,
// by its name's extension and whether attr says it is a directory, which
// costs no disk access and works for files that do not exist. Without it
// the file itself is asked, for those with icons of their own (OwnIcon).
//
// Equal pictures are the same *image.RGBA: callers key their own caches
// by the pointer. The image is premultiplied RGBA and must not be
// changed. Call it on a Worker.
func Icon(path string, attr fsys.Attr, px int, byType bool) (*image.RGBA, error) {
	return icon(path, attr, px, byType)
}

// Thumbnail is a picture of a file's content, as the system's file
// manager shows pictures and videos, at most px pixels wide and high, in
// the file's proportions. Files the system makes no such picture of have
// none, and an error. The image is premultiplied RGBA. It reads the file,
// unless the system kept the picture from before: call it on a Worker,
// and not one that icons wait on.
func Thumbnail(path string, px int) (*image.RGBA, error) { return thumbnail(path, px) }

// OwnIcon reports whether an entry may have an icon of its own rather
// than its type's: programs, shortcuts, icon files, and directories that
// name one. It looks at the name and the attributes alone.
func OwnIcon(name string, attr fsys.Attr) bool { return ownIcon(name, attr) }

// TypeName is what the system calls files with an extension (with its
// dot, in lower case, or "" for none), as "Text Document", or directories.
// It looks at no file. Call it on a Worker.
func TypeName(ext string, dir bool) string { return typeName(ext, dir) }

// Open opens a file with the program for its type, or runs it, as a
// double click in the system's file manager does. dir is the directory
// the program starts in. What goes wrong is returned, and shown by
// nothing: the system's message boxes, and their sounds, stay away. For a
// file of a type no program is set to open, it returns ErrChoose, and
// shows nothing either: the system's dialog that asks which program to
// use is not one a program can count on (see open).
func Open(owner Window, path, dir string) error { return open(owner, path, dir) }

// ErrChoose is returned by Open for a file that no program which works
// is set to open: the caller asks the user which of Apps should, and
// opens it with OpenIn.
var ErrChoose = errors.New("shell: no program is set to open the file")

// App is a program that opens files of a type: Name is what the system
// calls it, ID tells it from the others, and Icon is its icon, nil for a
// program without one.
type App struct {
	Name, ID string
	Icon     *image.RGBA
}

// Apps lists the programs the system recommends for opening a file, by
// its extension, in the system's order: none for a file without one. It
// looks at no file, and takes a few milliseconds: not for the main thread.
func Apps(path string) []App { return apps(path, false) }

// AllApps lists every program that says it opens files, those the system
// recommends for the file first: for a file the recommended ones do not
// suit, or one with none. It takes longer than Apps.
func AllApps(path string) []App { return apps(path, true) }

// OpenIn opens a file with one of the programs Apps or AllApps listed,
// which is told by its ID alone: for one that is no longer among them
// it returns ErrChoose.
func OpenIn(owner Window, path string, app App) error { return openIn(owner, path, app) }

// SetDefaultApp makes the selected app the current user's system default for
// the file's extension. Call off the main thread after an explicit selection.
func SetDefaultApp(path string, app App) error { return setDefaultApp(path, app) }

// Program is something the user starts that is no file: a program as
// the Start menu lists it, one from the Store among them, or a setting of
// the system. Path is the name the system finds it by, which Launch
// takes and Icon draws; it starts with "::".
type Program struct {
	Name, Path string
	// Setting is set for a setting of the system.
	Setting bool
}

// Programs lists the programs the Start menu shows and the settings of
// the Control Panel, in this process: which brings the parts of the
// system that know of them into it, some twenty megabytes that stay. A
// program that stays open lists them with ProgramsBy.
func Programs() []Program { return programs() }

// ProgramsBy lists them in a process of exe's that ends when it has
// (ListPrograms is what that process runs), and keeps here only what it
// said: the names, and what Launch and Icon find each by.
func ProgramsBy(exe string) ([]Program, error) {
	cmd := exec.Command(exe, ProgramsFlag)
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var listed []listedProgram
	if err := json.Unmarshal(out, &listed); err != nil {
		return nil, err
	}
	list := make([]Program, 0, len(listed))
	for _, l := range listed {
		list = append(list, l.Program)
		keepProgram(l.Path, l.ID)
	}
	return list, nil
}

// ProgramsFlag is the argument a program is started with to list the
// programs and end: its main calls ListPrograms for it.
const ProgramsFlag = "--list-programs"

// ListPrograms writes the programs and settings to w, for ProgramsBy of
// the process that started this one.
func ListPrograms(w io.Writer) error {
	list := programs()
	listed := make([]listedProgram, 0, len(list))
	for _, p := range list {
		listed = append(listed, listedProgram{p, programID(p.Path)})
	}
	return json.NewEncoder(w).Encode(listed)
}

// listedProgram is a program as one process tells another of it: with
// what the system knows it by.
type listedProgram struct {
	Program
	ID []byte
}

// Launch starts a program, or opens a setting, by its Path.
func Launch(owner Window, path string) error { return launch(owner, path) }

// Properties shows the system's properties of files or directories.
func Properties(owner Window, paths []string) error { return properties(owner, paths) }

// Copy copies files and directories into a directory, with the system's
// progress window and its questions when names are taken. Copies made in
// the directory the sources are in get new names ("report - Copy.txt").
func Copy(owner Window, sources []string, destDir string) error {
	return transfer(owner, sources, destDir, false)
}

// Move moves files and directories into a directory, as Copy copies.
func Move(owner Window, sources []string, destDir string) error {
	return transfer(owner, sources, destDir, true)
}

// Delete moves files and directories to the trash, or with permanent
// deletes them for good. It does not ask whether to delete: the caller
// asks before deleting for good. The system still asks about what cannot
// go to the trash, as a file too large for it, rather than deleting it
// for good unasked.
func Delete(owner Window, paths []string, permanent bool) error {
	return remove(owner, paths, permanent)
}

// Rename gives a file or directory another name in its directory.
func Rename(owner Window, path, newName string) error { return rename(owner, path, newName) }

// NewFolder makes a directory in dir, named name or, when that is taken,
// name with a number as the system's file manager numbers them
// ("New folder (2)"), and returns its path.
func NewFolder(dir, name string) (string, error) { return newFolder(dir, name) }

// NewFile makes an empty file in dir, named as NewFolder names.
func NewFile(dir, name string) (string, error) { return newFile(dir, name) }

// MenuAction is something chosen in the system's context menu that the
// system leaves to the view the menu was shown for.
type MenuAction uint8

const (
	// MenuDone: nothing was chosen, or the system did what was.
	MenuDone MenuAction = iota
	// MenuRename: the user chose to rename what the menu is for, which
	// the caller does in place.
	MenuRename
	// MenuOpen: the user chose to open what the menu is for, and
	// MenuOpenWith to choose a program for it. The caller does both, as
	// it does a double click: the system's own would send a file it is
	// unsure of to OpenWith.exe, which shows for Explorer only.
	MenuOpen
	MenuOpenWith
)

// ContextMenu shows the system's own context menu for files or
// directories of one directory at a point of the screen, in pixels, or
// where the pointer is when x or y is negative, and runs what the user
// chooses, but what it returns for the caller to do. It returns once the
// menu closed. With no paths but a directory in background, the menu is
// that of the directory's background (New, Paste, …).
func ContextMenu(owner Window, paths []string, background string, x, y int) (MenuAction, error) {
	return contextMenu(owner, paths, background, x, y)
}

// SystemMenu is the system's context menu for files or directories, read
// for a program to draw in its own menus rather than shown: what other
// programs added to the system's menu is in it. Building it is what takes
// the system long (a second the first time, a tenth after): LoadMenu, and
// the methods, are not for the main thread. Close it when done.
type SystemMenu struct{ s *systemMenu }

// MenuItem is an item of the system's menu.
type MenuItem struct {
	// Text is what the item says.
	Text string
	// Icon is the item's picture, nil for none.
	Icon *image.RGBA
	// ID names the command to Invoke; it is 0 for a separator, and for
	// an item that opens a submenu, whose Sub is not.
	ID  int
	Sub int
	// Verb is the name the command goes by, as "delete", where it has
	// one.
	Verb                         string
	Separator, Disabled, Checked bool
}

// LoadMenu builds the system's menu as ContextMenu shows it: for paths of
// one directory, or for the background of a directory.
func LoadMenu(owner Window, paths []string, background string) (*SystemMenu, error) {
	return loadMenu(owner, paths, background)
}

// Items are the items of the menu's top level. Those the programs that
// added them draw themselves, saying nothing of what they show, are left
// out.
func (m *SystemMenu) Items() []MenuItem { return m.s.items }

// Submenu lists the submenu of an item, by the item's Sub, filled as the
// item opens it.
func (m *SystemMenu) Submenu(sub int) []MenuItem { return m.s.sub(sub) }

// Invoke runs a command of the menu, by an item's ID, and returns what is
// left for the caller to do.
func (m *SystemMenu) Invoke(id int) (MenuAction, error) { return m.s.invoke(id) }

// Close gives the menu up.
func (m *SystemMenu) Close() { m.s.close() }

// The system's own places that are no paths, by names Icon and
// DisplayName take, and OpenInSystem shows.
const (
	RecycleBin = placeRecycleBin
	ThisPC     = placeComputer
	Network    = placeNetwork
	Linux      = placeLinux
)

// DisplayName is what the system calls a folder, or one of its places,
// where it shows it: "Documents" in the user's language, a drive with its
// label. It is "" where the system has none. Not for the main thread.
func DisplayName(path string) string { return displayName(path) }

// QuickFolder is a folder of the system's file manager's Quick access.
type QuickFolder struct {
	// Path is the folder's, or the name of a place that is no path.
	Path   string
	Pinned bool
}

// QuickAccess lists the folders of the system's file manager's Quick
// access, in its order: those the user pinned, then those it adds itself.
// It builds each one's menu to tell which, and takes a tenth of a second
// a folder.
func QuickAccess() []QuickFolder { return quickAccess() }

// Distros lists the Linux distributions installed beside the system,
// whose files are under DistroRoot(name).
func Distros() []string { return distros() }

// DistroRoot is where a Linux distribution's files are.
func DistroRoot(name string) string { return `\\wsl.localhost\` + name + `\` }

// Computers lists the computers the network shows nearby, as `\\NAME`, and
// Shares the folders one of them shares, by name. Both ask the network,
// which may take seconds.
func Computers() []string                      { return computers() }
func Shares(computer string) ([]string, error) { return shares(computer) }

// TrashItem is something in the Recycle Bin.
type TrashItem struct {
	// Name is the name it had, and From the folder it was in.
	Name, From string
	// Path is where it is kept now, which tells it from the others and
	// names it to RestoreTrash and DeleteTrash.
	Path string
	// Deleted is when it was deleted, in nanoseconds since 1970, and Size
	// its size in bytes, with what it holds for a folder.
	Deleted, Size int64
	Dir           bool
}

// Trash lists what the Recycle Bin holds, of every drive. Not for the
// main thread.
// TrashFolders are the folders the Recycle Bin keeps the user's items in,
// one on each drive that has one.
func TrashFolders() []string { return trashFolders() }

func Trash() ([]TrashItem, error) { return trash() }

// RestoreTrash puts items of the Recycle Bin back where they were, and
// returns where each now is: under another name, as "name (2)", where
// something took its place meanwhile. Nothing is ever replaced.
func RestoreTrash(paths []string) ([]string, error) { return restoreTrash(paths) }

// DeleteTrash deletes items of the Recycle Bin for good.
func DeleteTrash(paths []string) error { return deleteTrash(paths) }

// EmptyTrash deletes all the Recycle Bin holds for good, asking nothing
// and with no sound: the caller asks.
func EmptyTrash(owner Window) error { return emptyTrash(owner) }

// OpenInSystem hands a place to the system's own file manager: one that
// is no directory, as the Recycle Bin, which this program cannot show.
func OpenInSystem(place string) error { return openInSystem(place) }

// Default is which requests to open folders come to this program rather
// than to the system's file manager.
type Default struct {
	// Folders: opening a folder from another program, the desktop or a
	// "show in folder" command.
	Folders bool
	// Shortcut: the system's key for its file manager (Win+E on
	// Windows), and starting the file manager with no folder.
	Shortcut bool
}

// DefaultFileManager reports what this program, at exe, is registered to
// open now.
func DefaultFileManager(exe string) Default { return defaultFileManager(exe) }

// SetDefaultFileManager registers the program at exe for what d says, and
// gives the rest back to the system's file manager as it was before. It
// changes the current user's settings alone, and needs no elevation.
func SetDefaultFileManager(exe string, d Default) error { return setDefaultFileManager(exe, d) }

// Mark is something put on the clipboard beside files to say whether they
// were cut or copied: a format the system's file manager reads, and its
// content.
type Mark struct {
	Format string
	Data   []byte
}

// CutMarks are the marks that go on the clipboard with files cut, or
// copied: what the system's file managers write and read, so that files
// cut here paste there as a move and the other way around. Some name the
// files again, so the paths are given.
func CutMarks(paths []string, cut bool) []Mark { return cutMarks(paths, cut) }

// CutFormats are the formats of the marks, to read from a clipboard.
func CutFormats() []string { return cutFormats() }

// WasCut reports whether the marks on a clipboard say its files were cut:
// read gives the content of a format, nil for one that is not there.
func WasCut(read func(format string) []byte) bool { return wasCut(read) }

// HasContextMenu tells whether the system has a context menu of its own
// for files, which ContextMenu shows, and HasProperties whether it has a
// window of their properties, which Properties shows. Where it has none
// the program shows its own.
const (
	HasContextMenu = hasContextMenu
	HasProperties  = hasProperties
)

// Host is what the package asks of the program on a system that shows
// nothing of its own while files are copied, moved and deleted: Windows
// has a window for the progress and asks about names that are taken, and
// there none of this is called.
type Host struct {
	// Conflict asks what to do about a name that is taken where a file
	// is to go.
	Conflict func(Conflict) Resolution
	// Progress tells how an operation goes: a few times a second, and
	// once with Finished when it ended.
	Progress func(Progress)
	// DeleteForGood asks whether to delete for good a file that cannot go
	// to the trash, as one on a disk that has none: asked once for all
	// such of an operation.
	DeleteForGood func(name string) bool
}

// SetHost gives the package the program's answers. Call it once, before
// any operation.
func SetHost(h Host) { host = h }

var host Host

// Conflict is a file that is to go where another is.
type Conflict struct {
	// Source is what is copied or moved, and Target what is there.
	Source, Target string
	// Dir is set when both are directories, which are merged rather than
	// replaced.
	Dir bool
	// SourceSize and SourceTime are the source's size and when it was
	// last written, in nanoseconds since 1970; TargetSize and TargetTime
	// the target's.
	SourceSize, TargetSize int64
	SourceTime, TargetTime int64
	// More is set when other files of the operation are still to come:
	// an answer may be for all of them.
	More bool
}

// Answer is what to do about a conflict.
type Answer uint8

const (
	// AnswerCancel gives the whole operation up.
	AnswerCancel Answer = iota
	// AnswerReplace puts the source in the target's place: for
	// directories, it puts what the source holds into the target.
	AnswerReplace
	// AnswerSkip leaves the target, and the source where it is.
	AnswerSkip
	// AnswerKeepBoth gives what arrives another name.
	AnswerKeepBoth
)

// Resolution is the answer to a conflict, for it alone or, with All, for
// every one that follows in the operation.
type Resolution struct {
	Answer Answer
	All    bool
}

// OpKind is what an operation does.
type OpKind uint8

const (
	OpCopy OpKind = iota
	OpMove
	OpDelete
	OpTrash
)

// Progress is how far an operation is.
type Progress struct {
	// ID tells the operation from others running.
	ID   uint64
	Kind OpKind
	// Name is the file being worked on, and To the directory files go to.
	Name, To string
	// Bytes of Total are done, and Files of Count; Total and Count grow
	// while the files are still being counted.
	Bytes, Total int64
	Files, Count int
	Finished     bool
	// Cancel gives the operation up; what was done stays done.
	Cancel func()
}

// Details is what the system knows of a file beyond its listing, for a
// window of its properties.
type Details struct {
	// Kind is what the system calls the file's type, and MIME the type's
	// own name.
	Kind, MIME string
	// Target is where a link leads, "" for what is none.
	Target string
	// Mode is who may do what with it, as "rwxr-xr-x", and Owner and
	// Group whose it is.
	Mode, Owner, Group string
	// Modified, Created and Accessed are in nanoseconds since 1970, 0
	// for what the file system does not tell.
	Size                        int64
	Modified, Created, Accessed int64
	Dir                         bool
	// Volume is where the file system holding it is mounted, FileSystem
	// its kind, and Free and Total its room in bytes.
	Volume, FileSystem string
	Free, Total        int64
}

// Describe tells of a file what a window of properties shows, where the
// system has no such window (HasProperties).
func Describe(path string) (Details, error) { return describe(path) }

// Measure adds up a directory's files: their count, and their sizes. It
// stops when stop is closed, with what it counted so far, and tells of
// its count now and then through progress.
func Measure(path string, stop <-chan struct{}, progress func(files int, bytes int64)) (files int, bytes int64) {
	return measure(path, stop, progress)
}

// Requests are what other programs ask of the system's file manager: to
// show folders, to show files chosen in their folders, and to show files'
// properties. The paths are clean.
type Requests struct {
	ShowFolders func(paths []string)
	ShowItems   func(paths []string)
	Properties  func(paths []string)
}

// Serve answers such requests while the program runs, where the system
// has a way for a program to take them (the desktops' FileManager1
// interface): they come on the main thread. It returns what stops it.
func Serve(r Requests) (stop func()) { return serve(r) }

// SetMainThread gives the package what runs a function on the thread the
// system's interface is on, and waits for it: where starting a program
// with the focus is asked of that thread.
func SetMainThread(run func(func())) { onMain = run }

var onMain = func(fn func()) { fn() }

// HasBackground tells whether the program is one to keep running with no
// window: where the desktop's own file manager does, to open at once.
const HasBackground = hasBackground

// SetAutostart has the program started with no window as the user logs
// in, "exe --background", or no longer.
func SetAutostart(exe string, on bool) error { return setAutostart(exe, on) }

// Warm starts reading what the first icon waits for where that takes a
// while, the desktop's icon theme and what draws its pictures, and
// returns at once: called as the program starts, it is read while the
// window is made.
func Warm() { go warm() }

// Quiet turns off the sounds the system plays for this program on its
// own, where it can: on Windows, the click of navigation. Call it once,
// as the program starts.
func Quiet() { quiet() }

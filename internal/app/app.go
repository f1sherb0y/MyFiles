// Package app is MyFiles's interface: windows of panes of tabs, each tab a
// folder. It draws with MyGo's native UI and is the same on every
// platform; what differs between systems is behind the fsys and shell
// packages.
package app

import (
	"os"
	"os/signal"
	"runtime"
	"sync"
	"syscall"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"myfiles/internal/cli"
	"myfiles/internal/config"
	"myfiles/internal/fsys"
	"myfiles/internal/index"
	"myfiles/internal/shell"
	"myfiles/internal/watch"
	"myfiles/internal/workspace"
)

// Version is the program's version, set when it is built.
var Version = "0.4.0"

// App is the running program: what its windows share.
type App struct {
	set   config.Settings
	icons *icons
	// desk is the system outside the windows: the clipboard, and the
	// main thread.
	desk desktop
	// exe is the path of the program, as the system starts it.
	exe     string
	windows []*Window
	nextTab workspace.TabID

	// cut are the paths the user cut to the clipboard, which show
	// dimmed until they are pasted or the clipboard takes something
	// else. cutGen tells one cut from the next, for the clipboard's
	// release of an earlier one.
	cut    map[string]bool
	cutGen int

	// registered is what the program opens for the system, as the
	// settings show it, read off the main thread as they open.
	registered shell.Default

	themes themeCache
	// ephemeral keeps the settings and the session as they are on disk:
	// set for benchmarks and tests, which must leave no trace.
	ephemeral bool
	// columns are the order and widths of the columns of files, the
	// same in every tab.
	columns ui.TableLayout
	bench   *bench

	// saving is the timer that writes the session a moment after it
	// changed.
	saveMu sync.Mutex
	saving bool

	// fileCols and driveCols are the table's columns with their titles in
	// the language shown, made anew when it changes.
	fileCols, driveCols, trashCols []ui.TableColumn
	// lang is the language chosen in the settings, "" for the system's.
	lang  string
	langs []string
	// settingsRead is set once the settings read what they show.
	settingsRead bool
	// side is what the sidebars show beside the file system's folders.
	side *places
	// hub watches the folders the tabs show, by the drives they are on.
	hub *watch.Hub
	// updateReady is the newer version downloaded and in place, which
	// shows once the program starts again; "" for none. updating is set
	// while one is looked for or downloaded.
	updateReady string
	updating    bool
	// apps are the programs that open files, by the files' extension.
	apps map[string]*typeApps
	// finder keeps the indexes of the drives' file names and searches
	// them; opened are the files opened from what searches found, and
	// refinding is set while the searches showing wait to be run again.
	finder    *index.Manager
	opened    map[string]config.Opened
	refinding bool
	// termCommand is the program terminals run, the user's shell when
	// empty.
	termCommand []string
	// programs are the programs and the system's settings a search of
	// the whole computer finds beside the files, listed at programsAt;
	// programsBusy is set while they are listed.
	programs     []shell.Program
	programsAt   time.Time
	programsBusy bool
	// filtersText is what the settings' field of the kinds of files
	// holds, once filtersShown.
	filtersText  string
	filtersShown bool
	// learned are the files opened for each query, by the query as it is
	// told from others: nil until first asked for.
	learned map[string][]config.Learned
	// refound is when they were last run again, and refindTook how long
	// the longest of them took.
	refound    time.Time
	refindTook time.Duration
	findCols   []ui.TableColumn
	// jobs are the copies, moves and deletions under way, where the
	// program shows them itself.
	jobs map[uint64]*job
	// rulesText is what the settings' box of rules holds, read from the
	// settings once it shows, and elevating is set while the system asks
	// for an administrator's rights to read the drives.
	rulesText  string
	rulesShown bool
	elevating  bool
}

// stays reports whether the program keeps running with no window.
func (a *App) stays() bool { return shell.HasBackground && a.set.Background }

// quit ends the program: the indexes are written as they are now.
func (a *App) quit() {
	if a.finder != nil {
		a.finder.Close()
	}
	mygo.App.Quit()
}

// Run shows what a command line asks for and runs until the last window
// closes. args and cwd are the command line as given, for a running
// instance to take over.
func Run(cmd *cli.Command) error {
	a := &App{set: config.Load(), nextTab: 1, desk: system{}}
	a.side = newPlaces(&a.set, config.LoadRecent())
	a.hub = watch.New()
	a.opened = config.LoadOpened()
	a.columns = ui.TableLayout{Order: a.set.ColumnOrder, Widths: a.set.Columns}
	a.exe, _ = os.Executable()
	shell.Quiet()
	shell.SetHost(a.host())
	shell.SetMainThread(mygo.RunOnMain)

	solo := cmd.Bench != "" || cmd.Screenshot != "" || cmd.Ephemeral
	a.ephemeral = solo
	if !solo && !mygo.App.RequestSingleInstanceLock() {
		// The running instance got the command line and shows it.
		return nil
	}
	if cmd.Quit || cmd.Background && !a.stays() {
		// None runs to end; and none is to stay.
		return nil
	}
	// The GPU's driver loads while the window is made.
	ui.Prewarm()
	// And the desktop's icons are read.
	shell.Warm()
	mygo.App.SetName("MyFiles")
	if runtime.GOOS == "windows" {
		// No menu bar: the window has none to show, and its menus are
		// drawn in it.
		mygo.App.SetMenu(nil)
	}
	mygo.App.SetVersion(Version)
	if a.set.Theme == "light" || a.set.Theme == "dark" {
		a.desk.appearance(a.set.Theme)
	}
	mygo.App.OnSecondInstance(func(args []string, dir string) {
		next, err := cli.Parse(args, dir)
		if err != nil {
			next = &cli.Command{}
		}
		if next.Service || next.Background {
			// Started for a request this instance answers already, or to
			// be there, as it is.
			return
		}
		if next.Quit {
			a.quit()
			return
		}
		// With no window, as one that stayed: as the program starts.
		a.open(next, len(a.windows) == 0)
	})
	mygo.App.OnWindowAllClosed(func() {
		if !solo && a.stays() {
			// Ready for the next window, the indexes following the disks.
			return
		}
		a.quit()
	})
	if !solo {
		// Asked to end, as when the user logs out with no window open: the
		// indexes are written first.
		ended := make(chan os.Signal, 1)
		signal.Notify(ended, syscall.SIGTERM, os.Interrupt)
		go func() {
			<-ended
			a.desk.post(a.quit)
		}()
	}
	mark("run")
	mygo.App.WhenReady(func() {
		mark("ready")
		scale := mygo.Screen.PrimaryDisplay().ScaleFactor
		if scale <= 0 {
			scale = 1
		}
		// What is known of types is kept between runs. It is no setting:
		// runs that leave the settings alone use it too.
		a.icons = newIcons(scale, a.desk.post, a.invalidate, openIconStore())
		if cmd.Bench != "" || cmd.Screenshot != "" {
			a.bench = newBench(cmd)
		}
		a.importPins()
		a.startIndex()
		if !solo {
			a.serve()
		}
		if !solo && shell.HasBackground {
			// The desktop starts the program as the settings say, also
			// where they were written by another copy of it.
			on, exe := a.set.Background, a.exe
			go shell.SetAutostart(exe, on)
		}
		if cmd.Background {
			// Nothing to show until something is asked for. What the first
			// window of a process waits for, the toolkit's styles and the
			// GPU's driver, a window never shown has it wait for now.
			win := mygo.NewWindow(mygo.WindowOptions{
				Title: "MyFiles", Width: 400, Height: 300, Hidden: true,
				TitleBarStyle: mygo.TitleBarHidden, TitleBarHeight: stripHeight,
				Content: ui.View(func(c *ui.Context) {}),
			})
			time.AfterFunc(time.Second, func() { a.desk.post(win.Close) })
		} else if cmd.Service {
			// Started to answer another program, which says what to show:
			// nothing until it has, and not for long.
			time.AfterFunc(20*time.Second, func() {
				a.desk.post(func() {
					if len(a.windows) == 0 && !a.stays() {
						mygo.App.Quit()
					}
				})
			})
		} else {
			a.open(cmd, true)
		}
		mark("opened")
		if !solo {
			// Once the window shows and its folder is read: not in their
			// way.
			time.AfterFunc(time.Second, a.warmSystemMenu)
			a.watchUpdates()
		} else if cmd.Ephemeral && os.Getenv("MYFILES_UPDATE_DIR") != "" {
			// Trying an update, beside the copy installed.
			a.watchUpdates()
		}
	})
	return mygo.App.Run()
}

// open shows a command's folders: in a new window when it asks for one or
// none is open, else as tabs of the window used last. first is set for
// the command the program started with, which brings the last session
// back when it names no folder.
func (a *App) open(cmd *cli.Command, first bool) {
	for _, arg := range cmd.Delegate {
		// Places that are no folders, as the Control Panel, are the
		// system's file manager's to show.
		_ = a.desk.openInSystem(arg)
	}
	_ = cmd.Resolve()
	var w *Window
	fresh := false
	if len(a.windows) > 0 && !cmd.NewWindow {
		w = a.windows[len(a.windows)-1]
	}
	if w == nil {
		var session *config.Session
		if first && len(cmd.Targets) == 0 && len(cmd.Delegate) == 0 && a.set.RestoreTabs && !a.ephemeral {
			session = config.LoadSession()
		}
		if len(cmd.Targets) == 0 && session == nil {
			if len(cmd.Delegate) > 0 && first && !a.stays() {
				// Started only to show such a place: nothing of
				// ours to show.
				mygo.App.Quit()
				return
			}
			cmd.Targets = []cli.Target{{Path: fsys.Home()}}
		}
		w = a.window(session)
		fresh = true
	} else if len(cmd.Targets) == 0 {
		if len(cmd.Delegate) == 0 {
			// The program started again with nothing to show: a new
			// tab, as the system's file manager opens a window.
			w.newTab(w.layout.Focus, fsys.Home(), "")
		}
		w.raise()
		return
	}
	home := w.layout.Focus
	pane := home
	for i, t := range cmd.Targets {
		id := w.newTab(pane, t.Path, t.Select)
		if i == 1 && cmd.Split != cli.SplitNone {
			// The second folder and those after it go beside the first.
			zone := workspace.ZoneRight
			if cmd.Split == cli.SplitDown {
				zone = workspace.ZoneBottom
			}
			if w.layout.Split(pane, id, zone) {
				pane = w.layout.Focus
			}
		}
	}
	if pane != home {
		w.layout.Focus = home
	}
	if fresh {
		a.show(w)
	} else {
		w.raise()
	}
	w.changed()
}

// invalidate draws every window again.
func (a *App) invalidate() {
	for _, w := range a.windows {
		w.invalidate()
	}
}

// remove forgets a window that closed.
func (a *App) remove(w *Window) {
	for i, o := range a.windows {
		if o == w {
			a.windows = append(a.windows[:i], a.windows[i+1:]...)
			break
		}
	}
}

// serve answers what other programs ask of the system's file manager,
// where the system lets a program take that: folders to show, files to
// show chosen in their folders, and files' properties.
func (a *App) serve() {
	show := func(paths []string, choose bool) {
		cmd := &cli.Command{}
		for _, p := range paths {
			t := cli.Target{Path: p}
			if parent, ok := fsys.Parent(p); choose && ok {
				t = cli.Target{Path: parent, Select: fsys.Base(p)}
			}
			cmd.Targets = append(cmd.Targets, t)
		}
		a.open(cmd, false)
	}
	shell.Serve(shell.Requests{
		ShowFolders: func(paths []string) { show(paths, false) },
		ShowItems:   func(paths []string) { show(paths, true) },
		Properties: func(paths []string) {
			if len(a.windows) == 0 {
				show(paths[:1], true)
			}
			if w := a.front(); w != nil {
				w.raise()
				w.showProperties(paths)
			}
		},
	})
}

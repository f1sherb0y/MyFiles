package app

import (
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"myfiles/cmd/myfiles/locales"
	"myfiles/internal/fsys"
	"myfiles/internal/shell"
)

// Where the system shows nothing of its own while files are copied,
// moved and deleted, the program does (shell.Host): how far each
// operation is, in the status bars, with a way to give it up; and, over
// the window, the question what to do about a name that is taken.

// job is an operation under way, as the status bars show it.
type job struct {
	p     shell.Progress
	since time.Time
}

// jobShownAfter is how long an operation runs before the status bars
// tell of it: most are over before anyone could read of them.
const jobShownAfter = 400 * time.Millisecond

// conflictAsk is a question about a name that is taken, and where its
// answer goes.
type conflictAsk struct {
	open  bool
	c     shell.Conflict
	all   bool
	reply chan shell.Resolution
	// said is set once the answer went.
	said bool
}

// confirmAsk is a question answered with yes or no, asked from another
// goroutine, which waits for the answer.
type confirmAsk struct {
	reply chan bool
}

// host is what the shell asks of the program.
func (a *App) host() shell.Host {
	var mu sync.Mutex
	return shell.Host{
		Progress: func(p shell.Progress) {
			a.desk.post(func() {
				if a.jobs == nil {
					a.jobs = map[uint64]*job{}
				}
				j := a.jobs[p.ID]
				switch {
				case p.Finished:
					delete(a.jobs, p.ID)
				case j == nil:
					a.jobs[p.ID] = &job{p: p, since: time.Now()}
				default:
					j.p = p
				}
				a.invalidate()
			})
		},
		Conflict: func(c shell.Conflict) shell.Resolution {
			// One question at a time, whatever runs.
			mu.Lock()
			defer mu.Unlock()
			ask := &conflictAsk{open: true, c: c, reply: make(chan shell.Resolution, 1)}
			a.desk.post(func() {
				w := a.front()
				if w == nil {
					// Nobody to ask: nothing is replaced.
					ask.reply <- shell.Resolution{Answer: shell.AnswerKeepBoth}
					return
				}
				w.conflict = ask
				w.raise()
				w.invalidate()
			})
			return <-ask.reply
		},
		DeleteForGood: func(name string) bool {
			mu.Lock()
			defer mu.Unlock()
			reply := make(chan bool, 1)
			a.desk.post(func() {
				w := a.front()
				if w == nil {
					reply <- false
					return
				}
				answered := false
				w.ask = &question{open: true, title: locales.NoTrashTitle(name), message: locales.NoTrashMessage(),
					confirm: locales.MenuDelete(),
					yes:     func() { answered = true; reply <- true },
					closed: func() {
						if !answered {
							reply <- false
						}
					}}
				w.invalidate()
			})
			return <-reply
		},
	}
}

// front is the window used last, which questions show over.
func (a *App) front() *Window {
	if len(a.windows) == 0 {
		return nil
	}
	return a.windows[len(a.windows)-1]
}

// conflictDialog builds the question about a name that is taken.
func (w *Window) conflictDialog(c *ui.Context) {
	q := w.conflict
	if q == nil {
		return
	}
	th := c.Theme()
	say := func(a shell.Answer) {
		if !q.said {
			q.said = true
			q.reply <- shell.Resolution{Answer: a, All: q.all}
		}
		q.open = false
	}
	name := fsys.Base(q.c.Target)
	ui.Modal(c.Key("conflict"), &q.open, func() {
		title := locales.ConflictTitle(name)
		if q.c.Dir {
			title = locales.ConflictFolderTitle(name)
		}
		ui.Column(c).Width(400).Gap(10).Children(func() {
			ui.Text(c, title).FontWeight(600).Wrap()
			if dir, ok := fsys.Parent(q.c.Target); ok {
				ui.Text(c, dir).Wrap().TextColor(th.TextMuted).FontSize(th.FontSize - 1)
			}
			if q.c.Dir {
				ui.Text(c, locales.ConflictFolderMessage()).Wrap()
			} else {
				ui.Column(c).Gap(2).Children(func() {
					ui.Text(c, locales.ConflictThere(formatSize(q.c.TargetSize), formatTime(q.c.TargetTime))).TextColor(th.TextMuted)
					ui.Text(c, locales.ConflictArriving(formatSize(q.c.SourceSize), formatTime(q.c.SourceTime))).TextColor(th.TextMuted)
				})
			}
			if q.c.More {
				ui.Checkbox(c, &q.all, locales.ConflictAll())
			}
			ui.Row(c).Gap(8).Wrap().Justify(ui.End).Children(func() {
				if ui.Button(c, locales.Cancel()).Clicked() {
					say(shell.AnswerCancel)
				}
				if ui.Button(c, locales.ConflictSkip()).Clicked() {
					say(shell.AnswerSkip)
				}
				if ui.Button(c, locales.ConflictKeepBoth()).Clicked() {
					say(shell.AnswerKeepBoth)
				}
				replace := locales.ConflictReplace()
				if q.c.Dir {
					replace = locales.ConflictMerge()
				}
				if ui.PrimaryButton(c, replace).Clicked() {
					say(shell.AnswerReplace)
				}
			})
		})
	})
	if !q.open {
		// Closed some other way, as by Escape: given up.
		say(shell.AnswerCancel)
		w.conflict = nil
		if t := w.current(); t != nil {
			t.wantFocus = true
		}
	}
}

// jobTitle is what an operation is doing, in a few words.
func jobTitle(p *shell.Progress) string {
	switch p.Kind {
	case shell.OpMove:
		return locales.OpMoving(p.Name)
	case shell.OpDelete:
		return locales.OpDeleting(p.Name)
	case shell.OpTrash:
		return locales.OpTrashing(p.Name)
	}
	return locales.OpCopying(p.Name)
}

// jobsBar shows the operations under way in a status bar: what each is
// doing, how far it is, and a button that gives it up.
func (w *Window) jobsBar(c *ui.Context) {
	a := w.app
	if len(a.jobs) == 0 {
		return
	}
	th := c.Theme()
	shown := 0
	var first *job
	for _, j := range a.jobs {
		if time.Since(j.since) < jobShownAfter {
			continue
		}
		shown++
		if first == nil || j.p.ID < first.p.ID {
			first = j
		}
	}
	// Until the first is old enough to show, and to follow it after.
	c.After(200 * time.Millisecond)
	if first == nil {
		return
	}
	p := &first.p
	done := 0.0
	switch {
	case p.Total > 0:
		done = float64(p.Bytes) / float64(p.Total)
	case p.Count > 0:
		done = float64(p.Files) / float64(p.Count)
	}
	text := jobTitle(p)
	if p.Total > 0 {
		text += "  ·  " + locales.OpBytes(formatSize(p.Bytes), formatSize(p.Total))
	} else if p.Count > 1 {
		text += "  ·  " + locales.OpFiles(p.Files, p.Count)
	}
	if shown > 1 {
		text += "  ·  " + locales.OpMore(shown-1)
	}
	ui.Row(c.Key("jobs")).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
		ui.Progress(c, min(max(done, 0), 1)).Width(90).Shrink(0)
		ui.Text(c, text).SingleLine().TextColor(th.TextMuted).MinWidth(0)
		stop := ui.ButtonBase(c.Key("stop")).Size(16, 16).Shrink(0).Radius(3).Center().TabStop(false).
			Tooltip(locales.Cancel()).Label(locales.Cancel())
		stop.Children(func() { ui.Icon(c, icoClose).FontSize(11).TextColor(th.TextMuted) })
		if stop.Clicked() && p.Cancel != nil {
			p.Cancel()
		}
	})
}

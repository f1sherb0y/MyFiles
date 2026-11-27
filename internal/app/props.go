package app

import (
	"github.com/egoist/mygo/ui"

	"myfiles/cmd/myfiles/locales"
	"myfiles/internal/fsys"
	"myfiles/internal/shell"
)

// Where the system has no window of a file's properties
// (shell.HasProperties), the program shows its own, over the window: what
// the file is, where, how large, whose, and when it was written. A
// folder's size is added up while the window shows.

// propsDialog is the properties shown.
type propsDialog struct {
	open  bool
	paths []string
	// d describes the one file, when there is one; known is set once it
	// was read, and err why it could not be.
	d     shell.Details
	known bool
	err   error
	// files and bytes are what the folders hold, counted so far, and
	// counting whether the count goes on; own is the size of the files
	// chosen themselves.
	files    int
	bytes    int64
	own      int64
	folders  int
	counting bool
	stop     chan struct{}
	// icon is the file's, where it has been found.
	icon *ui.Bitmap
}

// showProperties shows the properties of files, or of one.
func (w *Window) showProperties(paths []string) {
	if len(paths) == 0 {
		return
	}
	if old := w.props; old != nil && old.stop != nil {
		close(old.stop)
	}
	p := &propsDialog{open: true, paths: paths, stop: make(chan struct{}), counting: true}
	w.props = p
	stop := p.stop
	go func() {
		var d shell.Details
		var err error
		if len(paths) == 1 {
			d, err = shell.Describe(paths[0])
		}
		var own int64
		var dirs []string
		for _, path := range paths {
			e, serr := fsys.Stat(path)
			switch {
			case serr != nil:
			case e.IsDir() && e.Attr&fsys.AttrLink == 0:
				dirs = append(dirs, path)
			default:
				own += e.Size
			}
		}
		w.update(func() {
			p.d, p.err, p.known, p.own, p.folders = d, err, true, own, len(dirs)
			p.counting = len(dirs) > 0
		})
		files, bytes := 0, int64(0)
		for _, dir := range dirs {
			f, b := shell.Measure(dir, stop, func(f int, b int64) {
				w.update(func() { p.files, p.bytes = files+f, bytes+b })
			})
			files, bytes = files+f, bytes+b
		}
		w.update(func() { p.files, p.bytes, p.counting = files, bytes, false })
	}()
	w.invalidate()
}

// propsRow is a line of the properties: what it tells, and the value.
func propsRow(c *ui.Context, label, value string) {
	if value == "" {
		return
	}
	th := c.Theme()
	ui.Row(c).Gap(12).AlignItems(ui.Start).Children(func() {
		ui.Text(c, label).Width(96).Shrink(0).TextColor(th.TextMuted)
		ui.Text(c, value).Wrap().Grow(1).MinWidth(0).Selectable()
	})
}

func (w *Window) propsDialog(c *ui.Context) {
	p := w.props
	if p == nil {
		return
	}
	a := w.app
	th := c.Theme()
	one := len(p.paths) == 1
	ui.Modal(c.Key("props"), &p.open, func() {
		ui.Column(c).Width(420).Gap(7).Children(func() {
			title := locales.Items(len(p.paths))
			if one {
				title = fsys.Base(p.paths[0])
			}
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				if one {
					attr := fsys.Attr(0)
					if p.d.Dir {
						attr = fsys.AttrDir
					}
					if p.known {
						if icon, _ := a.icons.at(32).forPath(p.paths[0], attr); icon != nil {
							ui.Image(c, icon).Size(32, 32).Shrink(0)
						}
					}
				}
				ui.Text(c, title).FontWeight(600).FontSize(th.FontSize + 2).Wrap().Grow(1).MinWidth(0)
			})
			if p.err != nil {
				ui.Text(c, p.err.Error()).Wrap().TextColor(th.Danger)
			}
			if one && p.known && p.err == nil {
				d := &p.d
				kind := d.Kind
				if d.MIME != "" && kind != "" {
					kind += "  (" + d.MIME + ")"
				}
				propsRow(c, locales.ColumnType(), kind)
				if d.Target != "" {
					propsRow(c, locales.PropsLinkTo(), d.Target)
				}
			}
			if dir, ok := fsys.Parent(p.paths[0]); ok {
				propsRow(c, locales.PropsLocation(), dir)
			}
			if p.known {
				size := formatSize(p.own + p.bytes)
				if p.folders > 0 {
					size += "  ·  " + locales.Items(p.files)
					if p.counting {
						size += " …"
					}
				} else if one {
					size += "  (" + locales.PropsBytes(int(p.own)) + ")"
				}
				propsRow(c, locales.ColumnSize(), size)
			}
			if one && p.known && p.err == nil {
				d := &p.d
				ui.Divider(c).MarginY(3)
				propsRow(c, locales.ColumnModified(), formatTimeFull(d.Modified))
				propsRow(c, locales.PropsCreated(), formatTimeFull(d.Created))
				propsRow(c, locales.PropsAccessed(), formatTimeFull(d.Accessed))
				ui.Divider(c).MarginY(3)
				propsRow(c, locales.PropsOwner(), d.Owner+" : "+d.Group)
				propsRow(c, locales.PropsPermissions(), d.Mode)
				if d.Volume != "" && d.Total > 0 {
					ui.Divider(c).MarginY(3)
					propsRow(c, locales.PropsVolume(), d.Volume+"  ·  "+d.FileSystem+"  ·  "+locales.DriveFreeOf(formatSize(d.Free), formatSize(d.Total)))
				}
			}
			ui.Row(c).Justify(ui.End).Children(func() {
				if ui.Button(c, locales.Close()).Clicked() {
					p.open = false
				}
			})
		})
	})
	if !p.open {
		close(p.stop)
		p.stop = nil
		w.props = nil
		if t := w.current(); t != nil {
			t.wantFocus = true
		}
	}
}

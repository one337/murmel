package richedit

import (
	"context"
	"log/slog"
	"strings"

	"github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/logerr"
	"github.com/one337/murmel/internal/ui/gfileio"
	"github.com/one337/murmel/internal/ui/richtext"
	"github.com/one337/murmel/internal/ui/weakref"
)

// Between Murmel's own texts what is copied, cut, dragged or pasted with the
// middle button of the mouse keeps its formatting. The editor copies lines
// of its model: others of Murmel's texts get them as an excerpt (excerpt.go),
// other programs as plain text. Inside one editor the lines
// themselves are pasted, with all that is known of them.

// maxExcerpt is how much of an excerpt is read from the clipboard: more than
// any server takes, with its images.
const maxExcerpt = 32 << 20

// copied is what the editor copied last.
type copied struct {
	// clip is the clipboard content it belongs to: it does not hold once the
	// clipboard has another.
	clip  *gdk.ContentProvider
	lines []Line
	// src is the text that the lines are from (Line.origin).
	src *source
}

// watchClipboard takes over the view's copying and pasting.
func (e *Editor) watchClipboard() {
	ws := e.self
	put := func(signal string, cut bool) func() {
		return func() {
			if e := ws.Value(); e != nil && e.buffer.HasSelection() {
				glib.BaseObject(e.view).StopEmission(signal)
				e.copy(cut)
			}
		}
	}
	e.view.ConnectCutClipboard(put("cut-clipboard", true))
	e.view.ConnectCopyClipboard(put("copy-clipboard", false))
	e.view.ConnectPasteClipboard(func() {
		e := ws.Value()
		if e != nil {
			e.pasteNext = true
		}
		if e == nil || e.pasteAgain {
			return
		}
		clip := e.view.Clipboard()
		switch {
		case e.formats() && e.copied.clip != nil && glib.ObjectEq(clip.Content(), e.copied.clip):
			glib.BaseObject(e.view).StopEmission("paste-clipboard")
			e.paste(e.own(e.copied))
		case e.formats() && clip.Formats().ContainMIMEType(richtext.ExcerptType):
			glib.BaseObject(e.view).StopEmission("paste-clipboard")
			e.pasteExcerpt()
		case e.takesHTML():
			glib.BaseObject(e.view).StopEmission("paste-clipboard")
			e.pasteHTML()
		}
	})
	e.watchPrimary()
	e.watchDrops()
	richtext.WatchSelection(e.view, func() bool {
		e := ws.Value()
		return e != nil && e.buffer.HasSelection()
	}, func() (x richtext.Excerpt) {
		if e := ws.Value(); e != nil {
			_, x = e.excerpt()
		}
		return x
	})
}

// copy puts the selection on the clipboard; with cut it takes it out of the
// text.
func (e *Editor) copy(cut bool) {
	lines, x := e.excerpt()
	content := x.Content()
	if !e.view.Clipboard().SetContent(content) {
		return
	}
	e.copied = copied{clip: content, lines: lines, src: e.src}
	if cut {
		e.buffer.BeginUserAction()
		e.buffer.DeleteSelection(true, e.editable())
		e.buffer.EndUserAction()
		e.view.ScrollMarkOnscreen(e.buffer.GetInsert())
	}
}

// own are the lines copied here as they are pasted here.
func (e *Editor) own(c copied) []Line {
	lines := append([]Line(nil), c.lines...)
	if c.src != e.src {
		for i := range lines {
			lines[i].origin = 0
		}
	}
	return lines
}

// excerpt is the selection. A part of one line is text without the kind of
// that line; of several lines also the first and the last keep theirs.
func (e *Editor) excerpt() ([]Line, richtext.Excerpt) {
	start, end, _ := e.buffer.SelectionBounds()
	first, last := start.Line(), end.Line()
	var lines []Line
	var markers []string
	for l := first; l <= last; l++ {
		from, to := e.lineBounds(l)
		if img := e.imageAt(from); img != nil {
			if (l > first || start.StartsLine()) && (l < last || end.Compare(from) > 0) {
				lines, markers = append(lines, *img), append(markers, "")
			} else {
				lines, markers = append(lines, Line{}), append(markers, "")
			}
			continue
		}
		n := e.markerLen(l)
		marker := from.Copy()
		marker.ForwardChars(n)
		mark := strings.TrimSpace(e.buffer.Text(from, marker, true))
		from = marker
		all := true
		if from.Compare(start) < 0 {
			from, all, mark = start.Copy(), false, ""
		}
		if to.Compare(end) > 0 {
			to, all = end.Copy(), false
		}
		line, _ := e.readLine(l, from, to)
		if !all {
			line.origin = 0
			if first == last || len(line.Runs) == 0 {
				line = Line{Runs: line.Runs}
			}
		}
		lines, markers = append(lines, line), append(markers, mark)
	}
	x := richtext.Excerpt{Raw: e.buffer.Text(start, end, false), Rich: packExcerpt(lines)}
	if x.Plain = x.Raw; first < last || len(lines) == 1 && lines[0].Kind == FixedLine {
		x.Plain = plainText(lines, markers)
	}
	return lines, x
}

// pasteExcerpt pastes the clipboard's excerpt, or its text if that cannot be
// read.
func (e *Editor) pasteExcerpt() {
	ws := e.self
	clip := e.view.Clipboard()
	ctx := gfileio.ForWidget(e.view)
	done := func(data []byte, err error) {
		e := ws.Value()
		if e == nil || ctx.Err() != nil || !e.editable() {
			return
		}
		if err != nil {
			slog.Info("editor: copied text not read", "err", logerr.Cause(err))
		}
		if lines := e.taken(readExcerpt(string(data))); e.formats() && len(lines) > 0 && len(lines) <= maxLines {
			e.paste(lines)
			return
		}
		e.buffer.PasteClipboard(clip, nil, true)
	}
	clip.ReadAsync(ctx, []string{richtext.ExcerptType}, 0, func(res gio.AsyncResulter) {
		_, stream, err := clip.ReadFinish(res)
		if err != nil {
			done(nil, err)
			return
		}
		gfileio.LoadStream(ctx, stream, maxExcerpt, done)
	})
}

// paste puts lines in place of the selection, as one step.
func (e *Editor) paste(lines []Line) {
	e.buffer.BeginUserAction()
	e.pasteNext = true
	e.buffer.DeleteSelection(true, true)
	e.buffer.PlaceCursor(e.insertLines(e.buffer.IterAtMark(e.buffer.GetInsert()), lines))
	e.buffer.EndUserAction()
	e.view.ScrollMarkOnscreen(e.buffer.GetInsert())
}

// watchPrimary pastes what is selected in one of Murmel's texts when the
// middle button of the mouse is pressed. Anything else GTK pastes.
func (e *Editor) watchPrimary() {
	ws := e.self
	click := gtk.NewGestureClick()
	click.SetButton(gdk.BUTTON_MIDDLE)
	click.SetPropagationPhase(gtk.PhaseCapture)
	ref := weakref.New(click)
	click.ConnectPressed(func(_ int, x, y float64) {
		e := ws.Value()
		if e == nil || !e.onText(x, y) {
			return
		}
		clip := e.view.PrimaryClipboard()
		if on, _ := e.view.Settings().ObjectProperty("gtk-enable-primary-paste").(bool); !on {
			return
		}
		s, ok := richtext.Selected()
		if !ok {
			return
		}
		ref.Do(func(g *gtk.GestureClick) { g.SetState(gtk.EventSequenceClaimed) })
		at, own := e.markAtPoint(x, y), e.ownSelection()
		e.view.GrabFocus()
		ctx := gfileio.ForWidget(e.view)
		clip.ReadTextAsync(ctx, func(res gio.AsyncResulter) {
			text, err := clip.ReadTextFinish(res)
			if e := ws.Value(); e != nil && ctx.Err() == nil {
				if err == nil {
					e.putAt(at, s, own, text)
				}
				e.buffer.DeleteMark(at)
			}
		})
	})
	e.view.AddController(click)
}

// watchDrops does the same for text that is dragged here. GTK shows
// where it goes.
func (e *Editor) watchDrops() {
	ws := e.self
	target := gtk.NewDropTargetAsync(nil, gdk.ActionCopy|gdk.ActionMove)
	target.SetPropagationPhase(gtk.PhaseCapture)
	target.ConnectAccept(func(drop gdk.Dropper) bool {
		e := ws.Value()
		return e != nil && e.formats() && gdk.BaseDrop(drop).Drag() != nil
	})
	none := func(gdk.Dropper, float64, float64) gdk.DragAction { return 0 }
	target.ConnectDragEnter(none)
	target.ConnectDragMotion(none)
	target.ConnectDrop(func(dropper gdk.Dropper, x, y float64) bool {
		e, drop := ws.Value(), gdk.BaseDrop(dropper)
		if e == nil || !e.onText(x, y) {
			return false
		}
		s, ok := richtext.Selected()
		if !ok {
			return false
		}
		at, own := e.markAtPoint(x, y), e.ownSelection()
		ctx := context.Background() // the drop has to be finished in any case
		drop.ReadValueAsync(ctx, glib.TypeString, 0, func(res gio.AsyncResulter) {
			v, err := drop.ReadValueFinish(res)
			e := ws.Value()
			if err != nil || e == nil || !e.formats() {
				drop.Finish(0)
				return
			}
			defer e.buffer.DeleteMark(at)
			e.buffer.BeginUserAction()
			text := v.String()
			if own != nil && text == s.Raw {
				// Moved. The view would delete the text itself later, as a
				// step of its own.
				e.pasteNext = true
				e.buffer.DeleteSelection(true, true)
			}
			e.buffer.PlaceCursor(e.putAt(at, s, own, text))
			e.buffer.EndUserAction()
			drop.Finish(gdk.ActionCopy)
		})
		return true
	})
	e.view.AddController(target)
}

// onText reports whether the point x, y of the view is on its text, not on a
// table or the like in it, and can be changed with formatting.
func (e *Editor) onText(x, y float64) bool {
	w := e.view.Pick(x, y, gtk.PickDefault)
	return e.formats() && w != nil && key(w) == key(e.view)
}

// markAtPoint marks the place in the text at x, y of the view.
func (e *Editor) markAtPoint(x, y float64) *gtk.TextMark {
	bx, by := e.view.WindowToBufferCoords(gtk.TextWindowWidget, int(x), int(y))
	it, _ := e.view.IterAtLocation(bx, by)
	if to, ok := e.bulletEnd(it); ok {
		it = e.buffer.IterAtOffset(to)
	}
	return e.buffer.CreateMark("", it, false)
}

// ownSelection is what is selected here if that is what Selected returns.
func (e *Editor) ownSelection() []Line {
	if !e.view.HasFocus() || !e.buffer.HasSelection() {
		return nil
	}
	lines, _ := e.excerpt()
	return lines
}

// putAt inserts text at a mark, with the formatting of s if that is where it
// is from; own are the lines if that is this editor. It returns where that
// ends.
func (e *Editor) putAt(at *gtk.TextMark, s richtext.Excerpt, own []Line, text string) *gtk.TextIter {
	it := e.buffer.IterAtMark(at)
	e.buffer.BeginUserAction()
	defer e.buffer.EndUserAction()
	if text == s.Raw {
		if own == nil {
			own = e.taken(readExcerpt(s.Rich))
		}
		if len(own) > 0 && len(own) <= maxLines {
			return e.insertLines(it, own)
		}
	}
	e.buffer.InsertInteractive(it, text, true)
	return e.buffer.IterAtMark(at)
}

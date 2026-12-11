package richtext

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/clock"
	"github.com/one337/murmel/internal/ui/gfileio"
	"github.com/one337/murmel/internal/ui/weakref"
)

// LightboxHost is the style class of the overlay a full-size image opens
// in: the window puts it over all of its content.
const LightboxHost = "lightbox-host"

// shownImage is an embedded image and where it came from.
type shownImage struct {
	tex  *gdk.Texture
	data []byte // the file as received, saved as it is
	from string // sender; "" when unknown
	at   time.Time
}

// title is "sender · time", or what of it is known: the picture's
// description for screen readers.
func (img shownImage) title() string {
	var parts []string
	if img.from != "" {
		parts = append(parts, img.from)
	}
	if !img.at.IsZero() {
		parts = append(parts, clock.Time(img.at))
	}
	return strings.Join(parts, " · ")
}

// fileName suggests a name to save the image under, with the extension of
// its format.
func (img shownImage) fileName() string {
	// TRANSLATORS: Suggested file name for an image whose sender is unknown.
	name := i18n.Tr("Image")
	if img.from != "" {
		// TRANSLATORS: Suggested file name for an image from the chat; %s is the sender.
		name = fmt.Sprintf(i18n.Tr("Image from %s"), img.from)
	}
	if !img.at.IsZero() {
		name += " " + img.at.Format("2006-01-02 15-04-05")
	}
	name = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r < ' ' {
			return '_'
		}
		return r
	}, name)
	return name + imageExtension(img.data)
}

// hostOf finds the overlay marked LightboxHost above w.
func hostOf(w gtk.Widgetter) *gtk.Overlay {
	for p := gtk.BaseWidget(w).Parent(); p != nil; p = gtk.BaseWidget(p).Parent() {
		if o, ok := coreglib.BaseObject(p).Cast().(*gtk.Overlay); ok && o.HasCSSClass(LightboxHost) {
			return o
		}
	}
	return nil
}

// openLightbox shows img over the whole window: opaque, with Back at the
// top left (a cross there would look like closing the window), the sender
// and time beside it and Open With… and Save Image at the end; Escape or a
// click on the black area around the image goes back, Ctrl+S saves.
// Everything under it is out of reach meanwhile. Closing returns the focus
// to from.
// Without a host (outside the main window) the image opens in a dialog.
func openLightbox(from gtk.Widgetter, img shownImage) {
	host := hostOf(from)
	if host == nil {
		showFull(from, img.tex)
		return
	}
	under := gtk.BaseWidget(host.Child())
	fromRef := weakref.New(gtk.BaseWidget(from))

	root := gtk.NewBox(gtk.OrientationVertical, 0)
	root.AddCSSClass("lightbox")

	// TRANSLATORS: Button at the top left of a chat image shown over the
	// whole window: back to the chat.
	back := iconButton("go-previous-symbolic", i18n.Tr("Back"))
	// TRANSLATORS: Button over a chat image shown over the whole window:
	// asks which app to open the image in.
	openWith := iconButton("send-to-symbolic", i18n.Tr("Open With…"))
	save := iconButton("document-save-symbolic", i18n.Tr("Save Image"))
	who := gtk.NewBox(gtk.OrientationVertical, 0)
	who.SetHExpand(true)
	who.SetVAlign(gtk.AlignCenter)
	if img.from != "" {
		name := gtk.NewLabel(img.from)
		name.AddCSSClass("heading")
		name.SetXAlign(0)
		name.SetEllipsize(pango.EllipsizeEnd)
		who.Append(name)
	}
	if !img.at.IsZero() {
		at := gtk.NewLabel(clock.Time(img.at))
		at.AddCSSClass("caption")
		at.AddCSSClass("dimmed")
		at.SetXAlign(0)
		who.Append(at)
	}
	bar := gtk.NewBox(gtk.OrientationHorizontal, 6)
	bar.AddCSSClass("lightbox-bar")
	bar.Append(back)
	bar.Append(who)
	bar.Append(openWith)
	bar.Append(save)
	handle := gtk.NewWindowHandle()
	handle.SetChild(bar)

	pic := gtk.NewPictureForPaintable(img.tex)
	pic.SetContentFit(gtk.ContentFitContain)
	pic.SetCanShrink(true)
	pic.SetVExpand(true)
	pic.AddCSSClass("lightbox-picture")
	pic.SetAlternativeText(img.title())

	root.Append(handle)
	root.Append(pic)

	// The actions belong to root: holding root strongly would keep it and
	// the full-size texture alive after closing (see internal/ui/weakref).
	rootRef := weakref.New(root)
	closed := false
	closeBox := func() {
		if closed {
			return
		}
		closed = true
		rootRef.Do(func(root *gtk.Box) { host.RemoveOverlay(root) })
		under.SetSensitive(true)
		fromRef.Do(func(w *gtk.Widget) { w.GrabFocus() })
	}
	back.SetActionName("lightbox.close")
	openWith.SetActionName("lightbox.open-with")
	save.SetActionName("lightbox.save")

	// Escape and Ctrl+S run the same actions as the buttons.
	actions := gio.NewSimpleActionGroup()
	closeAction := gio.NewSimpleAction("close", nil)
	closeAction.ConnectActivate(func(*glib.Variant) { closeBox() })
	saveAction := gio.NewSimpleAction("save", nil)
	saveAction.ConnectActivate(func(*glib.Variant) { saveImage(host, img) })
	openAction := gio.NewSimpleAction("open-with", nil)
	openAction.ConnectActivate(func(*glib.Variant) { openImageWith(host, img) })
	actions.AddAction(closeAction)
	actions.AddAction(saveAction)
	actions.AddAction(openAction)
	root.InsertActionGroup("lightbox", actions)
	keys := gtk.NewShortcutController()
	keys.SetScope(gtk.ShortcutScopeManaged)
	keys.AddShortcut(gtk.NewShortcut(gtk.NewKeyvalTrigger(gdk.KEY_Escape, 0), gtk.NewNamedAction("lightbox.close")))
	keys.AddShortcut(gtk.NewShortcut(gtk.NewKeyvalTrigger(gdk.KEY_s, gdk.ControlMask), gtk.NewNamedAction("lightbox.save")))
	root.AddController(keys)
	root.AddController(closeOnClickAround())

	under.SetSensitive(false)
	host.AddOverlay(root)
	back.GrabFocus()
}

// closeOnClickAround closes the lightbox it is added to (runs
// lightbox.close) on a click or tap on the black area around the image:
// pressed and released there. The image, the buttons and the bar at the
// top (which moves the window) do not close it.
func closeOnClickAround() *gtk.GestureClick {
	click := gtk.NewGestureClick()
	click.SetButton(gdk.BUTTON_PRIMARY)
	// The lightbox and its parts are taken from the gesture on each click:
	// holding them here would keep the closed lightbox alive.
	pressedAround := false
	click.ConnectPressed(func(n int, x, y float64) {
		pressedAround = n == 1 && aroundImage(click.Widget(), x, y)
	})
	click.ConnectReleased(func(n int, x, y float64) {
		around := pressedAround && n == 1 && aroundImage(click.Widget(), x, y)
		pressedAround = false
		if around {
			gtk.BaseWidget(click.Widget()).ActivateAction("lightbox.close", nil)
		}
	})
	return click
}

// aroundImage reports whether (x, y) in root (the lightbox: its bar first,
// its picture last) lies outside the bar and outside the image as drawn.
func aroundImage(root gtk.Widgetter, x, y float64) bool {
	r := gtk.BaseWidget(root)
	bar := gtk.BaseWidget(r.FirstChild())
	pic, ok := r.LastChild().(*gtk.Picture)
	if bar == nil || !ok {
		return false
	}
	if b, ok := bar.ComputeBounds(r); ok && inRect(x, y, float64(b.X()), float64(b.Y()), float64(b.Width()), float64(b.Height())) {
		return false
	}
	pb, ok := pic.ComputeBounds(r)
	p := pic.Paintable()
	if !ok || p == nil {
		return true
	}
	ix, iy, iw, ih := fitRect(float64(pb.X()), float64(pb.Y()), float64(pb.Width()), float64(pb.Height()),
		float64(p.IntrinsicWidth()), float64(p.IntrinsicHeight()))
	return !inRect(x, y, ix, iy, iw, ih)
}

// fitRect is where an image of w×h lands in the box (bx, by, bw, bh) when
// scaled to fit it with its aspect ratio, centred (GtkPicture's contain).
func fitRect(bx, by, bw, bh, w, h float64) (x, y, fw, fh float64) {
	if w <= 0 || h <= 0 || bw <= 0 || bh <= 0 {
		return bx, by, 0, 0
	}
	s := min(bw/w, bh/h)
	fw, fh = w*s, h*s
	return bx + (bw-fw)/2, by + (bh-fh)/2, fw, fh
}

func inRect(x, y, rx, ry, rw, rh float64) bool {
	return x >= rx && x < rx+rw && y >= ry && y < ry+rh
}

func iconButton(icon, name string) *gtk.Button {
	b := gtk.NewButtonFromIconName(icon)
	b.AddCSSClass("osd")
	b.AddCSSClass("circular")
	b.SetTooltipText(name)
	b.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel}, []coreglib.Value{*coreglib.NewValue(name)})
	return b
}

// saveFile lets the user choose where to save data (through the file
// chooser portal in a sandbox) and calls done with the result; not at all
// when the user cancels. Tests replace it.
var saveFile = func(parent gtk.Widgetter, name string, data []byte, done func(error)) {
	fd := gtk.NewFileDialog()
	fd.SetTitle(i18n.Tr("Save Image"))
	fd.SetModal(true)
	fd.SetInitialName(name)
	fd.Save(context.Background(), gfileio.WindowOf(parent), func(res gio.AsyncResulter) {
		file, err := fd.SaveFinish(res)
		if err != nil || file == nil {
			return // cancelled
		}
		gfileio.Save(gfileio.ForWidget(parent), file, data, done)
	})
}

func saveImage(host gtk.Widgetter, img shownImage) {
	ref := weakref.New(gtk.BaseWidget(host))
	saveFile(host, img.fileName(), img.data, func(err error) {
		if err == nil {
			return
		}
		ref.Do(func(w *gtk.Widget) {
			if t := toastsOf(w); t != nil {
				t.AddToast(adw.NewToast(i18n.Tr("Image not saved")))
			}
		})
	})
}

func toastsOf(w gtk.Widgetter) *adw.ToastOverlay {
	for p := gtk.Widgetter(w); p != nil; p = gtk.BaseWidget(p).Parent() {
		if t, ok := coreglib.BaseObject(p).Cast().(*adw.ToastOverlay); ok {
			return t
		}
	}
	return nil
}

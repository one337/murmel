package admin

import (
	"log/slog"
	"strings"
	"weak"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	gioglib "github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/logerr"
	"github.com/one337/murmel/internal/ui/gfileio"
	"github.com/one337/murmel/internal/ui/imageprep"
	"github.com/one337/murmel/internal/ui/imagerefusal"
	"github.com/one337/murmel/internal/ui/richedit"
	"github.com/one337/murmel/internal/ui/richtext"
)

const (
	// descImagePx bounds images inside the editor (the preview and the
	// channel header show them larger).
	descImagePx = 320
	// defaultDescLimit is murmur's default for text with images.
	defaultDescLimit = 131072
	bullet           = "• "
	previewDelayMs   = 250
)

// descEditor edits a channel description with the formatting of
// internal/ui/richedit: bold, italic, heading, bullet list, link, image
// (the toolbar, the context menu and the shortcuts). A live preview renders the result as the channel header
// will. descEditor is held by the channel editor; the closures of its
// widgets reach it through a weak pointer (see internal/ui/weakref).
type descEditor struct {
	self    weak.Pointer[descEditor]
	ed      *richedit.Editor
	root    *gtk.Box
	preview *gtk.Box
	status  *gtk.Label
	// imageNote says what was changed to insert the last image; it stays
	// until the next image or until the dialog closes.
	imageNote *gtk.Label
	// losses says above the editor which formatting saving would drop;
	// hidden when there is none.
	losses *imagerefusal.Row
	// refusal says why an image was not inserted.
	refusal *imagerefusal.Row
	layout  *adw.MultiLayoutView // "wide" or "narrow"
	pvHead  []gtk.Widgetter      // the preview's title, not needed beside the switcher

	limit       int
	original    string
	previewTick glib.SourceHandle
}

func newDescEditor(html string, limit int) *descEditor {
	if limit <= 0 {
		limit = defaultDescLimit
	}
	e := &descEditor{
		limit:    limit,
		original: html,
	}
	e.self = weak.Make(e)
	e.ed = richedit.New(descImagePx)
	e.ed.OnChange(e.on((*descEditor).schedulePreview))
	e.ed.SetImageEntry(i18n.Tr("Insert Image…"), func() bool { return true }, e.on((*descEditor).pickImage))
	view := e.ed.View()
	view.SetTopMargin(12)
	view.SetBottomMargin(12)
	view.SetLeftMargin(12)
	view.SetRightMargin(12)
	view.SetVExpand(true)
	e.ed.LoadHTML(html)

	// --- toolbar
	toolbar := gtk.NewBox(gtk.OrientationHorizontal, 2)
	toolbar.AddCSSClass("toolbar")
	for _, b := range e.ed.FormatButtons() {
		toolbar.Append(b)
	}
	// Emoji: the text view's own chooser, as in the chat: it opens at the
	// cursor and gives the focus back to the text when it closes.
	emojiBtn := gtk.NewButtonFromIconName("face-smile-symbolic")
	emojiBtn.AddCSSClass("flat")
	emojiBtn.SetTooltipText(i18n.Tr("Insert emoji (Ctrl+.)"))
	emojiBtn.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyHasPopup},
		[]glib.Value{*glib.NewValue(true)})
	emojiBtn.ConnectClicked(e.on(func(e *descEditor) { e.ed.InsertEmoji() }))
	toolbar.Append(emojiBtn)
	toolbar.Append(e.button("insert-image-symbolic", "image-x-generic-symbolic", i18n.Tr("Insert image…"), (*descEditor).pickImage))
	toolbar.Append(e.ed.TableButton())

	edScroll := gtk.NewScrolledWindow()
	// External, not Never: the text view asks for the width its stand-ins and
	// tables have right now, and with Never no window could become narrower.
	edScroll.SetPolicy(gtk.PolicyExternal, gtk.PolicyAutomatic)
	edScroll.SetChild(view)
	edScroll.SetVExpand(true)

	editor := gtk.NewBox(gtk.OrientationVertical, 0)
	editor.AddCSSClass("card")
	editor.AddCSSClass("desc-editor")
	editor.SetOverflow(gtk.OverflowHidden)
	editor.SetHExpand(true)
	editor.Append(toolbar)
	editor.Append(gtk.NewSeparator(gtk.OrientationHorizontal))
	editor.Append(edScroll)

	e.preview = gtk.NewBox(gtk.OrientationVertical, 0)
	e.preview.SetMarginTop(12)
	e.preview.SetMarginBottom(12)
	e.preview.SetMarginStart(12)
	e.preview.SetMarginEnd(12)
	pvScroll := gtk.NewScrolledWindow()
	pvScroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	pvView := richtext.NewViewport()
	pvView.SetChild(e.preview)
	pvScroll.SetChild(pvView)
	pvScroll.SetVExpand(true)
	pvTitle := gtk.NewLabel(i18n.Tr("Preview"))
	pvTitle.AddCSSClass("heading")
	pvTitle.SetXAlign(0)
	pvTitle.SetMarginStart(12)
	pvTitle.SetMarginTop(10)
	pvTitle.SetMarginBottom(6)
	pvSep := gtk.NewSeparator(gtk.OrientationHorizontal)
	e.pvHead = []gtk.Widgetter{pvTitle, pvSep}
	preview := gtk.NewBox(gtk.OrientationVertical, 0)
	preview.AddCSSClass("card")
	preview.AddCSSClass("rich-card")
	preview.SetHExpand(true)
	preview.Append(pvTitle)
	preview.Append(pvSep)
	preview.Append(pvScroll)

	// Wide, editor and preview stand side by side; narrow, a switcher
	// shows one of them at a time.
	panes := gtk.NewBox(gtk.OrientationHorizontal, 12)
	panes.SetHomogeneous(true)
	panes.Append(adw.NewLayoutSlot("editor"))
	panes.Append(adw.NewLayoutSlot("preview"))
	wide := adw.NewLayout(panes)
	wide.SetName("wide")

	tabs := adw.NewViewStack()
	tabs.SetVExpand(true)
	// TRANSLATORS: Switcher of the channel description in narrow windows:
	// the page to write the description; the other one is "Preview".
	tabs.AddTitled(adw.NewLayoutSlot("editor"), "edit", i18n.Tr("Edit"))
	tabs.AddTitled(adw.NewLayoutSlot("preview"), "preview", i18n.Tr("Preview"))
	switcher := adw.NewInlineViewSwitcher()
	switcher.SetStack(tabs)
	switcher.SetHAlign(gtk.AlignCenter)
	single := gtk.NewBox(gtk.OrientationVertical, 10)
	single.Append(switcher)
	single.Append(tabs)
	narrow := adw.NewLayout(single)
	narrow.SetName("narrow")

	e.layout = adw.NewMultiLayoutView()
	e.layout.SetVExpand(true)
	e.layout.AddLayout(wide)
	e.layout.AddLayout(narrow)
	e.layout.SetChild("editor", editor)
	e.layout.SetChild("preview", preview)
	e.layout.SetLayoutName("wide")

	hint := gtk.NewLabel(i18n.Tr("An image at the very start that is at least 480 px wide is shown as a banner across the channel header."))
	hint.AddCSSClass("dimmed")
	hint.AddCSSClass("caption")
	hint.SetWrap(true)
	hint.SetXAlign(0)
	e.status = gtk.NewLabel("")
	e.status.AddCSSClass("caption")
	e.status.SetXAlign(1)
	foot := gtk.NewBox(gtk.OrientationHorizontal, 12)
	hint.SetHExpand(true)
	foot.Append(hint)
	foot.Append(e.status)
	e.imageNote = gtk.NewLabel("")
	e.imageNote.AddCSSClass("dimmed")
	e.imageNote.AddCSSClass("caption")
	e.imageNote.SetWrap(true)
	e.imageNote.SetXAlign(0)
	e.imageNote.SetVisible(false)

	// TRANSLATORS: Heading of the row below the description; below it stands why.
	e.refusal = imagerefusal.New(i18n.Tr("Image not inserted"), e.on(func(e *descEditor) {
		e.describe()
		e.ed.Focus()
	}))

	e.root = gtk.NewBox(gtk.OrientationVertical, 10)
	e.root.SetMarginTop(12)
	e.root.SetMarginBottom(12)
	e.root.SetMarginStart(12)
	e.root.SetMarginEnd(12)
	e.losses = newLossRow(html)
	e.root.Append(e.losses.Widget())
	e.root.Append(e.layout)
	e.root.Append(foot)
	e.root.Append(e.imageNote)
	e.root.Append(e.refusal.Widget())
	e.root.Append(e.ed.Swatch())
	e.describe()
	e.announceLosses()
	// Loading the description scheduled a preview like an edit; the one
	// built here is enough.
	if e.previewTick != 0 {
		gioglib.SourceRemove(e.previewTick)
		e.previewTick = 0
	}
	e.renderPreview()
	return e
}

// setNarrow shows editor and preview one at a time (narrow) or side by
// side.
func (e *descEditor) setNarrow(on bool) {
	if on {
		e.layout.SetLayoutName("narrow")
	} else {
		e.layout.SetLayoutName("wide")
	}
	for _, w := range e.pvHead {
		gtk.BaseWidget(w).SetVisible(!on)
	}
}

// on returns a callback that runs fn with the editor while it exists.
func (e *descEditor) on(fn func(e *descEditor)) func() {
	ws := e.self
	return func() {
		if e := ws.Value(); e != nil {
			fn(e)
		}
	}
}

// button is a flat toolbar button; fallback is used when the icon theme
// lacks icon.
func (e *descEditor) button(icon, fallback, tooltip string, onClick func(e *descEditor)) *gtk.Button {
	b := gtk.NewButton()
	b.AddCSSClass("flat")
	b.SetChild(themedIcon(icon, fallback))
	b.SetTooltipText(tooltip)
	b.ConnectClicked(e.on(func(e *descEditor) {
		onClick(e)
		e.ed.Focus()
	}))
	return b
}

func themedIcon(names ...string) *gtk.Image {
	return gtk.NewImageFromGIcon(gio.NewThemedIconFromNames(names))
}

// --- images ----------------------------------------------------------------

// openImage asks for an image file. Tests replace it.
var openImage = gfileio.OpenImage

func (e *descEditor) pickImage() {
	openImage(e.root, i18n.Tr("Insert Image"), func(file *gio.File) {
		budget := e.limit - len(e.HTML())
		e.status.SetText(i18n.Tr("Preparing image…"))
		ctx := gfileio.ForWidget(e.root)
		gfileio.Load(ctx, file, gfileio.MaxImageBytes, func(data []byte, err error) {
			if err != nil {
				slog.Info("description: image not read", "err", logerr.Cause(err))
				e.status.SetText("")
				if text := imageprep.ErrorText(err, file.Basename()); text != "" {
					e.refuse(text)
				} else {
					e.refuse(gfileio.Message(err))
				}
				return
			}
			go func() {
				r, err := imageprep.Prepare(data, budget)
				gioglib.IdleAdd(func() {
					if ctx.Err() != nil {
						return
					}
					e.status.SetText("")
					if err != nil {
						slog.Info("description: image not inserted", "err", logerr.Cause(err))
						if text := imageprep.ErrorText(err, file.Basename()); text != "" {
							e.refuse(text)
						} else {
							e.refuse(i18n.Tr("The image does not fit into the description."))
						}
						return
					}
					if data, ok := richtext.DecodeDataURI(r.URI); ok && !e.ed.InsertImageAtCursor(data) {
						e.refuse(imageprep.UnreadableText())
						return
					}
					e.refusal.Hide()
					e.setImageNote(imageprep.Note(r))
				})
			}()
		})
	})
}

// setImageNote shows below the banner hint what was changed to insert the
// last image; screen readers hear it once and get it as part of the
// description of the text field. "" removes the note.
func (e *descEditor) setImageNote(text string) {
	e.imageNote.SetText(text)
	e.imageNote.SetVisible(text != "")
	e.describe()
	if text != "" {
		imagerefusal.Announce(e.ed.View(), text)
	}
}

// refuse says below the banner hint why an image was not inserted, until
// the user closes it or inserts another; screen readers hear it once and
// get it as part of the description of the text field.
func (e *descEditor) refuse(why string) {
	e.refusal.Show(why)
	e.describe()
	imagerefusal.Announce(e.ed.View(), e.refusal.Text())
}

// describe gives screen readers what saving would drop, the note on the last
// image and why one was not inserted as the description of the text field.
func (e *descEditor) describe() {
	var lines []string
	for _, s := range []string{e.losses.Text(), e.imageNote.Text(), e.refusal.Text()} {
		if s != "" {
			lines = append(lines, s)
		}
	}
	view := e.ed.View()
	if len(lines) == 0 {
		view.ResetProperty(gtk.AccessiblePropertyDescription)
		return
	}
	view.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyDescription},
		[]glib.Value{*glib.NewValue(strings.Join(lines, "\n"))})
}

// HTML is the edited description.
func (e *descEditor) HTML() string { return e.ed.HTML() }

// Changed reports whether the user edited the description.
func (e *descEditor) Changed() bool { return e.ed.Changed() }

func (e *descEditor) schedulePreview() {
	if e.previewTick != 0 {
		return
	}
	e.previewTick = gioglib.TimeoutAdd(previewDelayMs, func() bool {
		e.previewTick = 0
		e.renderPreview()
		return false
	})
}

func (e *descEditor) renderPreview() {
	for c := e.preview.FirstChild(); c != nil; c = e.preview.FirstChild() {
		e.preview.Remove(c)
	}
	html := e.HTML()
	if html == "" {
		empty := gtk.NewLabel(i18n.Tr("No description"))
		empty.AddCSSClass("dimmed")
		e.preview.Append(empty)
	} else {
		e.preview.Append(richtext.Build(richtext.Parse(html), richtext.Options{MaxImageWidth: 360, MaxImageHeight: 360}))
	}
	e.status.RemoveCSSClass("error")
	if n := len(html); n > e.limit {
		e.status.AddCSSClass("error")
		e.status.SetText(i18n.Tr("Too long for this server"))
	} else if e.status.Text() == i18n.Tr("Too long for this server") {
		e.status.SetText("")
	}
}

// TooLong reports whether the description exceeds the server's limit.
func (e *descEditor) TooLong() bool { return len(e.HTML()) > e.limit }

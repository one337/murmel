package chat

import (
	"context"
	"errors"
	"log/slog"
	"runtime"
	"strings"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gdkpixbuf/v2"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/logerr"
	"github.com/one337/murmel/internal/ui/gfileio"
	"github.com/one337/murmel/internal/ui/imageformat"
	"github.com/one337/murmel/internal/ui/imageprep"
)

// Images reach the message field three ways: the file dialog, pasting
// (files or image data) and dropping on the field or on the scrollback.
// All take the same path: the image is prepared for the server (see
// imageprep) and shown above the text, with a note beside it when it was
// changed; Enter sends it with the text.

// acceptsImages reports whether the server takes images: HTML allowed and
// an image limit above 0.
func (c *composer) acceptsImages() bool { return c.htmlAllowed && c.imageLimit > 0 }

// pickImage lets the user choose an image file and attaches it.
func (c *composer) pickImage() {
	gfileio.OpenImage(c.root, i18n.Tr("Attach Image"), func(file *gio.File) { c.attachFile(file, "") })
}

// attachFiles attaches the first of files that may be an image; a note
// says so when there were more.
func (c *composer) attachFiles(files []*gio.File) {
	if !c.acceptsImages() {
		c.refuse(noImagesText())
		return
	}
	var pick *gio.File
	for _, f := range files {
		if mayBeImage(f.Basename()) {
			pick = f
			break
		}
	}
	if pick == nil {
		c.refuse(notImageText())
		return
	}
	after := ""
	if len(files) > 1 {
		// TRANSLATORS: Shown under the message field when several files were pasted or dropped: one image per message.
		after = i18n.Tr("Only the first image was attached")
	}
	c.attachFile(pick, after)
}

// mayBeImage reports whether a file of this name may be an image: its
// type guessed from the name is an image, or cannot be told.
func mayBeImage(name string) bool {
	uncertain, typ := gio.ContentTypeGuess(name, nil)
	return uncertain || isImageType(typ)
}

// namedImage reports whether the name says the file is an image (GLib may
// call the guess uncertain when several image types match, as for .png).
func namedImage(name string) bool {
	_, typ := gio.ContentTypeGuess(name, nil)
	return isImageType(typ)
}

func isImageType(typ string) bool {
	return strings.HasPrefix(gio.ContentTypeGetMIMEType(typ), "image/")
}

// attachFile reads file and attaches it; after, if not empty, is shown
// once the image is attached.
func (c *composer) attachFile(file *gio.File, after string) {
	name := file.Basename()
	c.imageBtn.SetSensitive(false)
	ctx := gfileio.ForWidget(c.root)
	gfileio.Load(ctx, file, gfileio.MaxImageBytes, func(data []byte, err error) {
		if err != nil {
			c.imageBtn.SetSensitive(true)
			slog.Info("chat: image not read", "err", logerr.Cause(err))
			c.refuse(readErrorText(err))
			return
		}
		c.attachData(ctx, name, data, namedImage(name), after)
	})
}

// An imageSource offers image data in several formats (MIME types): the
// clipboard, or a drag over the field.
type imageSource interface {
	ReadAsync(ctx context.Context, mimeTypes []string, ioPriority int, callback gio.AsyncReadyCallback)
	ReadFinish(result gio.AsyncResulter) (string, gio.InputStreamer, error)
}

// attachFrom attaches the image data of src, read in one of the formats
// mimes.
func (c *composer) attachFrom(src imageSource, mimes []string) {
	c.readImageData(src, mimes, func(ctx context.Context, data []byte, err error) {
		switch {
		case ctx.Err() != nil:
		case err != nil:
			c.refuseUnread(err)
		default:
			c.attachData(ctx, "", data, true, "")
		}
	})
}

// readImageData reads the image data of src in one of the formats mimes as
// it is (GDK would decode it before Murmel can check it). ctx ends with
// the chat.
func (c *composer) readImageData(src imageSource, mimes []string, done func(ctx context.Context, data []byte, err error)) {
	ctx := gfileio.ForWidget(c.root)
	src.ReadAsync(ctx, mimes, 0, func(res gio.AsyncResulter) {
		_, stream, err := src.ReadFinish(res)
		if err != nil || ctx.Err() != nil {
			done(ctx, nil, err)
			return
		}
		gfileio.LoadStream(ctx, stream, gfileio.MaxImageBytes, func(data []byte, err error) { done(ctx, data, err) })
	})
}

// refuseUnread says that offered image data could not be read.
func (c *composer) refuseUnread(err error) {
	slog.Info("chat: image data not read", "err", logerr.Cause(err))
	if text := imageprep.ErrorText(err, ""); text != "" {
		c.refuse(text)
	} else {
		c.refuse(imageprep.UnreadableText())
	}
}

// attachData prepares image data for the server (in the background, see
// imageprep) and attaches it, with a note beside it on what was changed. image: the data is an image by its
// type, so that data that cannot be decoded is an unreadable image, not
// some other kind of file.
func (c *composer) attachData(ctx context.Context, name string, data []byte, image bool, after string) {
	limit := c.imageLimit
	thumbSide := thumbSize * c.root.ScaleFactor()
	c.imageBtn.SetSensitive(false)
	go func() {
		r, err := imageprep.Prepare(data, limit-imageMarkupOverhead)
		var thumb *gdkpixbuf.Pixbuf
		if err == nil {
			var thumbErr error
			if thumb, thumbErr = imageprep.Thumbnail(r.Data, thumbSide); thumbErr != nil {
				slog.Info("chat: no preview of the image", "err", logerr.Cause(thumbErr))
			}
		}
		glib.IdleAdd(func() {
			if ctx.Err() != nil {
				return
			}
			c.imageBtn.SetSensitive(true)
			if err != nil {
				slog.Info("chat: image not attached", "err", logerr.Cause(err))
				var notImage *imageprep.NotImageError
				switch {
				case errors.As(err, &notImage) && !notImage.SVG && !image:
					c.refuse(notImageText())
				case imageprep.ErrorText(err, name) != "":
					c.refuse(imageprep.ErrorText(err, name))
				case errors.Is(err, imageprep.ErrTooLarge):
					// TRANSLATORS: Shown below “Image not attached” when an image cannot be made small enough for the server's limit.
					c.refuse(i18n.Tr("This image is too large for this server"))
				default:
					c.refuse(imageprep.UnreadableText())
				}
				return
			}
			c.refusal.Hide()
			c.setImage(r.URI, thumb)
			c.setImageNote(imageprep.Note(r))
			if after != "" {
				c.showNote(after)
			}
		})
	}()
}

// onPaste takes files and image data from the clipboard as an attachment;
// text is left to the text view. Files that are not on this computer (a
// link copied in a browser) are pasted as text too.
func (c *composer) onPaste() {
	if !c.view.Editable() {
		return
	}
	cb := c.view.Clipboard()
	formats := cb.Formats()
	switch {
	case offersFiles(formats):
		coreglib.BaseObject(c.view).StopEmission("paste-clipboard")
		ctx := gfileio.ForWidget(c.root)
		cb.ReadValueAsync(ctx, gdk.GTypeFileList, 0, func(res gio.AsyncResulter) {
			v, err := cb.ReadValueFinish(res)
			if ctx.Err() != nil {
				return
			}
			var files []*gio.File
			if err == nil {
				if list, ok := v.GoValue().(*gdk.FileList); ok {
					files = localFiles(list.Files())
				}
				// The list belongs to v: v must live until the files are
				// taken from it.
				runtime.KeepAlive(v)
			}
			if len(files) == 0 {
				c.buffer.PasteClipboard(cb, nil, c.view.Editable())
				return
			}
			c.attachFiles(files)
		})
	case offersImage(formats):
		mimes := imageTypes(formats)
		if len(mimes) == 0 && offersText(formats) {
			return // the text of something that is offered as a picture too
		}
		coreglib.BaseObject(c.view).StopEmission("paste-clipboard")
		switch {
		case !c.acceptsImages():
			c.refuse(noImagesText())
		case len(mimes) == 0:
			c.refuse(imageprep.UnsupportedText())
		default:
			c.attachFrom(cb, mimes)
		}
	}
}

// offersFiles reports whether a clipboard offers a list of files: as such,
// as URIs, or through the file transfer portal (in a sandbox).
func offersFiles(f *gdk.ContentFormats) bool {
	return f.ContainGType(gdk.GTypeFileList) || f.ContainMIMEType("text/uri-list") ||
		f.ContainMIMEType("application/vnd.portal.filetransfer") || f.ContainMIMEType("application/vnd.portal.files")
}

// offersImage reports whether a clipboard offers image data.
func offersImage(f *gdk.ContentFormats) bool {
	if f.ContainGType(gdk.GTypeTexture) {
		return true
	}
	for _, m := range f.MIMETypes() {
		if strings.HasPrefix(m, "image/") {
			return true
		}
	}
	return false
}

// imageTypes are the formats f offers image data in that Murmel opens here,
// the preferred one first.
func imageTypes(f *gdk.ContentFormats) []string {
	var out []string
	for _, m := range imageformat.MIMETypes() {
		if f.ContainMIMEType(m) {
			out = append(out, m)
		}
	}
	return out
}

// untypedData is the format f offers the data of a file in without saying
// what it is, "" for none. Browsers built on Chromium drag an image so,
// named or not, beside its address.
func untypedData(f *gdk.ContentFormats) string {
	for _, m := range f.MIMETypes() {
		if m == "application/octet-stream" || strings.HasPrefix(m, "application/octet-stream;") {
			return m
		}
	}
	return ""
}

// An imageDrop is a drag that was let go over the field.
type imageDrop interface {
	imageSource
	Formats() *gdk.ContentFormats
	// ReadFiles reads the list of files and links the drag offers.
	ReadFiles(ctx context.Context, done func([]*gio.File, error))
	// ReadText reads the text the drag offers.
	ReadText(ctx context.Context, done func(string, error))
	Finish(action gdk.DragAction)
}

// gdkDrop is GDK's drop as an imageDrop.
type gdkDrop struct{ *gdk.Drop }

func (d gdkDrop) ReadFiles(ctx context.Context, done func([]*gio.File, error)) {
	d.ReadValueAsync(ctx, gdk.GTypeFileList, 0, func(res gio.AsyncResulter) {
		v, err := d.ReadValueFinish(res)
		if err != nil {
			done(nil, err)
			return
		}
		var files []*gio.File
		if list, ok := v.GoValue().(*gdk.FileList); ok {
			files = list.Files()
		}
		done(files, nil)
		// The files belong to v.
		runtime.KeepAlive(v)
	})
}

func (d gdkDrop) ReadText(ctx context.Context, done func(string, error)) {
	d.ReadValueAsync(ctx, coreglib.TypeString, 0, func(res gio.AsyncResulter) {
		v, err := d.ReadValueFinish(res)
		if err != nil {
			done("", err)
			return
		}
		text, _ := v.GoValue().(string)
		done(text, nil)
	})
}

// onImageDrop attaches what a drag with image data brings: files on this
// computer first, then the image data. The address of the image is put in
// as text when there is no usable data; else the field says why not.
func (c *composer) onImageDrop(d imageDrop) bool {
	if !c.view.Editable() {
		return false
	}
	if !offersFiles(d.Formats()) {
		c.dropImageData(d, nil)
		return true
	}
	ctx := gfileio.ForWidget(c.root)
	d.ReadFiles(ctx, func(files []*gio.File, err error) {
		if ctx.Err() != nil {
			d.Finish(0)
			return
		}
		if err != nil {
			slog.Info("chat: dropped files not read", "err", logerr.Cause(err))
		}
		if local := localFiles(files); len(local) > 0 {
			c.attachFiles(local)
			d.Finish(gdk.ActionCopy)
			return
		}
		c.dropImageData(d, files)
	})
	return true
}

// dropImageData attaches the image data of d; links are the addresses the
// drag brought with it.
func (c *composer) dropImageData(d imageDrop, links []*gio.File) {
	formats := d.Formats()
	mimes := imageTypes(formats)
	untyped := len(mimes) == 0 && untypedData(formats) != ""
	hasAddress := len(links) > 0 || untyped && offersText(formats)
	switch {
	case !c.acceptsImages() && hasAddress:
		c.dropAddress(d, links)
	case !c.acceptsImages():
		d.Finish(0)
		c.refuse(noImagesText())
	case untyped:
		c.dropUntyped(d, untypedData(formats), links, hasAddress)
	case len(mimes) == 0:
		d.Finish(0)
		c.refuse(imageprep.UnsupportedText())
	default:
		c.readImageData(d, mimes, func(ctx context.Context, data []byte, err error) {
			switch {
			case ctx.Err() != nil:
				d.Finish(0)
			case (err != nil || len(data) == 0) && hasAddress:
				c.dropAddress(d, links)
			case err != nil:
				d.Finish(0)
				c.refuseUnread(err)
			default:
				d.Finish(gdk.ActionCopy)
				c.attachData(ctx, "", data, true, "")
			}
		})
	}
}

// dropUntyped attaches the data d offers as mime if its content is that of
// an image; it then goes the way of every other image.
func (c *composer) dropUntyped(d imageDrop, mime string, links []*gio.File, hasAddress bool) {
	c.readImageData(d, []string{mime}, func(ctx context.Context, data []byte, err error) {
		switch {
		case ctx.Err() != nil:
			d.Finish(0)
		case err == nil && imageformat.Name(data) != "":
			d.Finish(gdk.ActionCopy)
			c.attachData(ctx, "", data, true, "")
		case hasAddress:
			c.dropAddress(d, links)
		case err != nil:
			d.Finish(0)
			c.refuseUnread(err)
		default:
			d.Finish(0)
			c.refuse(notImageText())
		}
	})
}

// dropAddress puts the addresses of a drag into the field as text: links,
// or else the text it offers.
func (c *composer) dropAddress(d imageDrop, links []*gio.File) {
	if len(links) > 0 {
		c.insertLinks(links)
		d.Finish(gdk.ActionCopy)
		return
	}
	ctx := gfileio.ForWidget(c.root)
	d.ReadText(ctx, func(text string, err error) {
		switch {
		case ctx.Err() != nil:
			d.Finish(0)
		case err != nil:
			slog.Info("chat: dropped text not read", "err", logerr.Cause(err))
			d.Finish(0)
		default:
			c.insertText(text)
			d.Finish(gdk.ActionCopy)
		}
	})
}

// insertLinks puts the addresses of files that are not on this computer
// into the field.
func (c *composer) insertLinks(links []*gio.File) {
	uris := make([]string, 0, len(links))
	for _, f := range links {
		uris = append(uris, f.URI())
	}
	c.insertText(strings.Join(uris, " "))
}

func (c *composer) insertText(text string) {
	c.buffer.InsertInteractiveAtCursor(text, c.view.Editable())
	c.view.GrabFocus()
}

// takesImageData reports whether a drag is taken as image data: not when it
// offers text beside a picture in a format Murmel does not open. Data of no
// stated format may be an image.
func takesImageData(f *gdk.ContentFormats) bool {
	if len(imageTypes(f)) > 0 || untypedData(f) != "" {
		return true
	}
	return offersImage(f) && !offersFiles(f) && !offersText(f)
}

// offersText reports whether a clipboard offers text.
func offersText(f *gdk.ContentFormats) bool {
	return f.ContainGType(coreglib.TypeString) || f.ContainMIMEType("text/plain;charset=utf-8") || f.ContainMIMEType("text/plain")
}

// addDropTargets lets w (the message field, the scrollback) take dropped
// files and images as an attachment. The targets see a drop before the text
// view, which would insert a file's path as text, and image data goes first:
// a browser offers an image's address like a file.
func (c *composer) addDropTargets(w *gtk.Widget) {
	files := gtk.NewDropTarget(gdk.GTypeFileList, gdk.ActionCopy)
	files.SetPropagationPhase(gtk.PhaseCapture)
	files.ConnectDrop(func(v *coreglib.Value, _, _ float64) bool { return c.onDrop(v) })
	w.AddController(files)

	// Last, as GTK asks the controller added last first.
	// Image data of any format is taken, to say why when it is not opened.
	images := gtk.NewDropTargetAsync(nil, gdk.ActionCopy)
	images.SetPropagationPhase(gtk.PhaseCapture)
	images.ConnectAccept(func(drop gdk.Dropper) bool {
		f := gdk.BaseDrop(drop).Formats()
		return c.view.Editable() && takesImageData(f)
	})
	images.ConnectDrop(func(drop gdk.Dropper, _, _ float64) bool { return c.onImageDrop(gdkDrop{gdk.BaseDrop(drop)}) })
	w.AddController(images)
}

// onDrop attaches dropped files; links (files not on this computer) are
// inserted as text.
func (c *composer) onDrop(v *coreglib.Value) bool {
	if !c.view.Editable() {
		return false
	}
	list, ok := v.GoValue().(*gdk.FileList)
	if !ok {
		return false
	}
	all := list.Files()
	files := localFiles(all)
	if len(files) == 0 {
		c.insertLinks(all)
		return true
	}
	c.attachFiles(files)
	return true
}

// localFiles are the files of list that are on this computer.
func localFiles(list []*gio.File) []*gio.File {
	var out []*gio.File
	for _, f := range list {
		if f.Path() != "" {
			out = append(out, f)
		}
	}
	return out
}

func notImageText() string {
	// TRANSLATORS: Shown below “Image not attached” when a pasted, dropped or chosen file is not an image.
	return i18n.Tr("Only images can be attached")
}

func noImagesText() string {
	// TRANSLATORS: Shown below “Image not attached” when an image is pasted or dropped on a server that takes no images.
	return i18n.Tr("This server does not accept images")
}

// readErrorText is a short note for a file that could not be read; the
// details (path, the system's text) go to the log only.
func readErrorText(err error) string {
	if text := imageprep.ErrorText(err, ""); text != "" {
		return text
	}
	// TRANSLATORS: Shown below “Image not attached” when a chosen, pasted or dropped file cannot be read.
	return i18n.Tr("The file can’t be read")
}

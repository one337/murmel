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
// mimes as it is (GDK would decode it before Murmel can check it); done, if
// not nil, runs once it is read, with whether that worked.
func (c *composer) attachFrom(src imageSource, mimes []string, done func(ok bool)) {
	ctx := gfileio.ForWidget(c.root)
	read := func(data []byte, err error) {
		if done != nil {
			done(err == nil)
		}
		if err != nil {
			slog.Info("chat: image data not read", "err", logerr.Cause(err))
			if text := imageprep.ErrorText(err, ""); text != "" {
				c.refuse(text)
			} else {
				c.refuse(imageprep.UnreadableText())
			}
			return
		}
		c.attachData(ctx, "", data, true, "")
	}
	src.ReadAsync(ctx, mimes, 0, func(res gio.AsyncResulter) {
		_, stream, err := src.ReadFinish(res)
		switch {
		case ctx.Err() != nil:
			if done != nil {
				done(false)
			}
		case err != nil:
			read(nil, err)
		default:
			gfileio.LoadStream(ctx, stream, gfileio.MaxImageBytes, read)
		}
	})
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
			c.attachFrom(cb, mimes, nil)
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

// An imageDrop is a drag that was let go over the field.
type imageDrop interface {
	imageSource
	Formats() *gdk.ContentFormats
	Finish(action gdk.DragAction)
}

// onImageDrop attaches dropped image data, or says why not.
func (c *composer) onImageDrop(d imageDrop) bool {
	if !c.view.Editable() {
		return false
	}
	mimes := imageTypes(d.Formats())
	switch {
	case !c.acceptsImages():
		d.Finish(0)
		c.refuse(noImagesText())
	case len(mimes) == 0:
		d.Finish(0)
		c.refuse(imageprep.UnsupportedText())
	default:
		c.attachFrom(d, mimes, func(ok bool) {
			if ok {
				d.Finish(gdk.ActionCopy)
			} else {
				d.Finish(0)
			}
		})
	}
	return true
}

// takesImageData reports whether a drag is taken as image data: not when it
// offers files, and not when it offers text beside a picture in a format
// Murmel does not open.
func takesImageData(f *gdk.ContentFormats) bool {
	return offersImage(f) && !offersFiles(f) && (len(imageTypes(f)) > 0 || !offersText(f))
}

// offersText reports whether a clipboard offers text.
func offersText(f *gdk.ContentFormats) bool {
	return f.ContainGType(coreglib.TypeString) || f.ContainMIMEType("text/plain;charset=utf-8") || f.ContainMIMEType("text/plain")
}

// addDropTargets lets w (the message field, the scrollback) take dropped
// files and images as an attachment. The targets see a drop before the text
// view, which would insert a file's path as text.
func (c *composer) addDropTargets(w *gtk.Widget) {
	files := gtk.NewDropTarget(gdk.GTypeFileList, gdk.ActionCopy)
	files.SetPropagationPhase(gtk.PhaseCapture)
	files.ConnectDrop(func(v *coreglib.Value, _, _ float64) bool { return c.onDrop(v) })
	w.AddController(files)

	// Image data of any format is taken, to say why when it is not opened.
	images := gtk.NewDropTargetAsync(nil, gdk.ActionCopy)
	images.SetPropagationPhase(gtk.PhaseCapture)
	images.ConnectAccept(func(drop gdk.Dropper) bool {
		f := gdk.BaseDrop(drop).Formats()
		return c.view.Editable() && takesImageData(f)
	})
	images.ConnectDrop(func(drop gdk.Dropper, _, _ float64) bool { return c.onImageDrop(gdk.BaseDrop(drop)) })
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
		uris := make([]string, 0, len(all))
		for _, f := range all {
			uris = append(uris, f.URI())
		}
		c.buffer.InsertInteractiveAtCursor(strings.Join(uris, " "), true)
		c.view.GrabFocus()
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

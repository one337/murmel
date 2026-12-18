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
		c.showError(noImagesText())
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
		c.showError(notImageText())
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
			c.showError(readErrorText(err))
			return
		}
		c.attachData(ctx, name, data, namedImage(name), after)
	})
}

// attachTexture attaches image data (pasted or dropped).
func (c *composer) attachTexture(t *gdk.Texture) {
	if !c.acceptsImages() {
		c.showError(noImagesText())
		return
	}
	c.attachData(gfileio.ForWidget(c.root), "", t.SaveToPNGBytes().Data(), true, "")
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
				case imageprep.ErrorText(err) != "":
					c.showError(imageprep.ErrorText(err))
				case errors.Is(err, imageprep.ErrTooLarge):
					// TRANSLATORS: Shown under the message field when an image cannot be made small enough for the server's limit.
					c.showError(i18n.Tr("This image is too large for this server"))
				case errors.As(err, &notImage) && image:
					c.showError(unreadableImageText())
				case errors.As(err, &notImage):
					c.showError(notImageText())
				default:
					c.showError(unreadableImageText())
				}
				return
			}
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
		coreglib.BaseObject(c.view).StopEmission("paste-clipboard")
		ctx := gfileio.ForWidget(c.root)
		cb.ReadTextureAsync(ctx, func(res gio.AsyncResulter) {
			t, err := cb.ReadTextureFinish(res)
			if ctx.Err() != nil {
				return
			}
			if err != nil || t == nil {
				slog.Info("chat: pasted image not read", "err", logerr.Cause(err))
				c.showError(unreadableImageText())
				return
			}
			c.attachTexture(gdk.BaseTexture(t))
		})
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

// newDropTarget takes files and images dropped on a widget (the message
// field, the scrollback) as an attachment. It sees a drop before the text
// view, which would insert a file's path as text.
func (c *composer) newDropTarget() *gtk.DropTarget {
	t := gtk.NewDropTarget(coreglib.TypeInvalid, gdk.ActionCopy)
	t.SetGTypes([]coreglib.Type{gdk.GTypeFileList, gdk.GTypeTexture})
	t.SetPropagationPhase(gtk.PhaseCapture)
	t.ConnectDrop(func(v *coreglib.Value, _, _ float64) bool { return c.onDrop(v) })
	return t
}

// onDrop attaches dropped files or image data; links (files not on this
// computer) are inserted as text.
func (c *composer) onDrop(v *coreglib.Value) bool {
	if !c.view.Editable() {
		return false
	}
	if v.Type() == gdk.GTypeFileList {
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
	if obj := v.Object(); obj != nil {
		if t, ok := obj.Cast().(gdk.Texturer); ok {
			c.attachTexture(gdk.BaseTexture(t))
			return true
		}
	}
	return false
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
	// TRANSLATORS: Shown under the message field when a pasted, dropped or chosen file is not an image.
	return i18n.Tr("Only images can be attached")
}

func noImagesText() string {
	// TRANSLATORS: Shown under the message field when an image is pasted or dropped on a server that takes no images.
	return i18n.Tr("This server does not accept images")
}

func unreadableImageText() string {
	// TRANSLATORS: Shown under the message field when an image file or pasted image cannot be decoded.
	return i18n.Tr("This image can’t be read")
}

// readErrorText is a short note for a file that could not be read; the
// details (path, the system's text) go to the log only.
func readErrorText(err error) string {
	if errors.Is(err, gfileio.ErrTooLarge) {
		return gfileio.Message(err)
	}
	// TRANSLATORS: Shown under the message field when a chosen, pasted or dropped file cannot be read.
	return i18n.Tr("The file can’t be read")
}

package richtext

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/core/gerror"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/logerr"
	"github.com/one337/murmel/internal/ui/gfileio"
	"github.com/one337/murmel/internal/ui/weakref"
)

// openedImagesDir is the folder that holds the images handed to another
// app with Open With…: in Murmel's cache folder (in a sandbox the app's
// own). Tests replace it.
var openedImagesDir = func() string {
	return filepath.Join(glib.GetUserCacheDir(), "murmel", "images")
}

// RemoveOpenedImages deletes the images handed to other apps. The app
// calls it when it quits and, for what a crash left behind, when it
// starts; not when the lightbox closes, because the other app may read the
// file later.
func RemoveOpenedImages() {
	if err := os.RemoveAll(openedImagesDir()); err != nil {
		slog.Warn("richtext: opened images not removed", "err", logerr.Cause(err))
	}
}

// writeOpenedImage puts img into the opened-images folder, under the name
// it would be saved under, and returns the file's path. The folder below
// it is named after the image's data, so opening the same image again
// uses the same file.
func writeOpenedImage(img shownImage) (string, error) {
	sum := sha256.Sum256(img.data)
	dir := filepath.Join(openedImagesDir(), hex.EncodeToString(sum[:8]))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, img.fileName())
	if st, err := os.Stat(path); err == nil && st.Size() == int64(len(img.data)) {
		return path, nil
	}
	tmp, err := os.CreateTemp(dir, ".part-*")
	if err != nil {
		return "", err
	}
	_, werr := tmp.Write(img.data)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(tmp.Name())
		return "", err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		_ = os.Remove(tmp.Name())
		return "", err
	}
	return path, nil
}

// launchFile offers path to another app, asking which one (through the
// OpenURI portal where there is one; without it GTK opens the default
// app), and calls done with the result. Tests replace it.
var launchFile = func(parent *gtk.Window, path string, done func(error)) {
	l := gtk.NewFileLauncher(gio.NewFileForPath(path))
	l.SetAlwaysAsk(true)
	l.Launch(context.Background(), parent, func(res gio.AsyncResulter) {
		done(l.LaunchFinish(res))
	})
}

// dismissed reports whether err only says that the user closed the
// question which app to use.
func dismissed(err error) bool {
	var g *gerror.GError
	return errors.As(err, &g) &&
		g.Quark() == uint32(glib.QuarkFromString("gtk-dialog-error-quark")) &&
		g.ErrorCode() == int(gtk.DialogErrorDismissed)
}

// openImageWith writes img into the opened-images folder (off the main
// loop) and lets the user choose an app for it.
func openImageWith(host gtk.Widgetter, img shownImage) {
	ref := weakref.New(gtk.BaseWidget(host))
	failed := func(err error) {
		slog.Warn("richtext: image not opened", "err", logerr.Cause(err))
		ref.Do(func(w *gtk.Widget) {
			if t := toastsOf(w); t != nil {
				// TRANSLATORS: Toast when a chat image could not be handed to another app.
				t.AddToast(adw.NewToast(i18n.Tr("Image not opened")))
			}
		})
	}
	go func() {
		path, err := writeOpenedImage(img)
		glib.IdleAdd(func() {
			if err != nil {
				failed(err)
				return
			}
			ref.Do(func(w *gtk.Widget) {
				launchFile(gfileio.WindowOf(w), path, func(err error) {
					if err != nil && !dismissed(err) {
						failed(err)
					}
				})
			})
		})
	}()
}

package avatarpick

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// pickButton is the row's button that opens the file dialog.
func pickButton(w gtk.Widgetter) *gtk.Button {
	if b, ok := coreglib.BaseObject(w).Cast().(*gtk.Button); ok && b.TooltipText() == "Choose image…" {
		return b
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if b := pickButton(c); b != nil {
			return b
		}
	}
	return nil
}

// The row says why a chosen image was refused and what to do, keeps the
// avatar it had, and takes the next one that is fine.
func TestGTKRefusedAvatar(t *testing.T) {
	needGTK(t)
	huge := bytes.Clone(writePNG(t, 1, 1)[:33])
	binary.BigEndian.PutUint32(huge[16:], 10000)
	binary.BigEndian.PutUint32(huge[20:], 6000)
	binary.BigEndian.PutUint32(huge[29:], crc32.ChecksumIEEE(huge[12:29]))
	const other = "Murmel can’t send this format. Open the image in an image editor and save it as PNG."
	dir := t.TempDir()
	path := ""
	orig := openImage
	openImage = func(_ gtk.Widgetter, _ string, done func(*gio.File)) { done(gio.NewFileForPath(path)) }
	t.Cleanup(func() { openImage = orig })

	var row *Row
	changed := 0
	var win *gtk.Window
	onMain(func() {
		row = NewRow("Avatar", "me", "None", func([]byte) { changed++ })
		row.SetData(writePNG(t, 64, 64))
		win = gtk.NewWindow()
		group := adw.NewPreferencesGroup()
		group.Add(row)
		win.SetChild(group)
		win.Present()
	})
	t.Cleanup(func() { onMain(win.Destroy) })
	pick := func(name string, data []byte, subtitle string) {
		t.Helper()
		path = filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		onMain(func() { pickButton(row).Activate() })
		got := ""
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && got != subtitle; time.Sleep(10 * time.Millisecond) {
			onMain(func() { got = row.Subtitle() })
		}
		if got != subtitle {
			t.Errorf("%s: the row says %q, want %q", name, got, subtitle)
		}
	}
	pick("a.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"/>`), other)
	pick("b.png", []byte("/* XPM */"), other)
	pick("c.png", huge, "The image is too large (10000\u202f×\u202f6000 pixels). Scale it down first, to 1600\u202f×\u202f1000 pixels max.")
	pick("d.png", []byte("not a picture"), "The file may be damaged. Open the image in an image editor and save it as PNG.")
	onMain(func() {
		if changed != 0 || row.Data() == nil {
			t.Errorf("%d changes, avatar kept %v; want the old one", changed, row.Data() != nil)
		}
	})
	pick("e.png", writePNG(t, 80, 80), "Shown to others next to your name")
	if changed != 1 {
		t.Errorf("%d changes after a good image, want 1", changed)
	}
}

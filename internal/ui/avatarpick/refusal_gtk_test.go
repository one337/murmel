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

	"github.com/one337/murmel/internal/ui/atspitest"
)

// pickButton is the row's button that opens the file dialog.
func pickButton(r *Row) *gtk.Button { return buttonWithTooltip(r.ActionRow, "Choose image…") }

// buttonWithTooltip is the first button under w with this tooltip.
func buttonWithTooltip(w gtk.Widgetter, tip string) *gtk.Button {
	if b, ok := coreglib.BaseObject(w).Cast().(*gtk.Button); ok && b.TooltipText() == tip {
		return b
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if b := buttonWithTooltip(c, tip); b != nil {
			return b
		}
	}
	return nil
}

// avatarRow is a row with an avatar, in a window; path is the file its
// dialog answers with.
func avatarRow(t *testing.T, path *string, changed *int) (*Row, *gtk.Window) {
	t.Helper()
	orig := openImage
	openImage = func(_ gtk.Widgetter, _ string, done func(*gio.File)) { done(gio.NewFileForPath(*path)) }
	t.Cleanup(func() { openImage = orig })
	var row *Row
	var win *gtk.Window
	onMain(func() {
		row = NewRow("Avatar", "me", "None", func([]byte) { *changed++ })
		row.SetData(writePNG(t, 64, 64))
		win = gtk.NewWindow()
		win.SetDefaultSize(360, 400)
		group := adw.NewPreferencesGroup()
		row.AddTo(group)
		group.Add(adw.NewActionRow())
		win.SetChild(group)
		win.Present()
	})
	t.Cleanup(func() { onMain(win.Destroy) })
	return row, win
}

// wait waits until cond holds on the main loop.
func wait(t *testing.T, what string, cond func() bool) {
	t.Helper()
	ok := false
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && !ok; time.Sleep(10 * time.Millisecond) {
		onMain(func() { ok = cond() })
	}
	if !ok {
		t.Errorf("timed out waiting for %s", what)
	}
}

const (
	shown  = "Shown to others next to your name"
	head   = "Avatar not changed\n"
	other  = head + "Murmel can’t send this format. Open the image in an image editor and save it as PNG."
	large  = head + "The image is too large (10000\u202f×\u202f6000 pixels). Scale it down first, to 1600\u202f×\u202f1000 pixels max."
	broken = head + "The file may be damaged. Open the image in an image editor and save it as PNG."
)

// A row right below the avatar's says why a chosen image was refused and
// what to do; the avatar and its row stay as they were. The row stays
// until it is closed or another image is taken.
func TestGTKRefusedAvatar(t *testing.T) {
	needGTK(t)
	huge := bytes.Clone(writePNG(t, 1, 1)[:33])
	binary.BigEndian.PutUint32(huge[16:], 10000)
	binary.BigEndian.PutUint32(huge[20:], 6000)
	binary.BigEndian.PutUint32(huge[29:], crc32.ChecksumIEEE(huge[12:29]))
	dir, path, changed := t.TempDir(), "", 0
	row, win := avatarRow(t, &path, &changed)
	pick := func(name string, data []byte, want string) {
		t.Helper()
		path = filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		onMain(func() { pickButton(row).Activate() })
		wait(t, name+": "+want, func() bool { return row.s.refusal.Text() == want && row.refused.Visible() == (want != "") })
	}
	pick("a.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"/>`), other)
	pick("c.png", huge, large)
	pick("d.png", []byte("not a picture"), broken)
	pick("b.png", []byte("/* XPM */"), other)
	wait(t, "the row laid out", func() bool { return row.refused.Height() > 0 })
	onMain(func() {
		if changed != 0 || row.Data() == nil || row.Subtitle() != shown {
			t.Errorf("%d changes, avatar kept %v, the row says %q", changed, row.Data() != nil, row.Subtitle())
		}
		if next := row.NextSibling(); next == nil || coreglib.BaseObject(next).Native() != coreglib.BaseObject(row.refused).Native() {
			t.Error("the refusal is not right below the avatar's row")
		}
		if w, _, _, _ := win.Measure(gtk.OrientationHorizontal, -1); w > 360 {
			t.Errorf("the window needs %d px", w)
		}
		closeButton(row).Activate()
	})
	wait(t, "the row closed, the focus on the button", func() bool {
		f := win.Focus()
		return !row.refused.Visible() && row.s.refusal.Text() == "" && f != nil && coreglib.BaseObject(f).Native() == coreglib.BaseObject(pickButton(row)).Native()
	})
	pick("b.png", []byte("/* XPM */"), other)
	pick("e.png", writePNG(t, 80, 80), "")
	wait(t, "the change", func() bool { return changed == 1 })
	pick("b.png", []byte("/* XPM */"), other)
	onMain(func() { row.SetData(nil) }) // another account is shown
	wait(t, "the row gone with the account", func() bool { return !row.refused.Visible() && row.s.refusal.Text() == "" })
}

// closeButton closes the refusal.
func closeButton(r *Row) *gtk.Button { return buttonWithTooltip(r.refused, "Close") }

// Screen readers get the refusal as the description of the button that
// chooses the image, as long as it is shown.
func TestGTKRefusedAvatarOverATSPI(t *testing.T) {
	needGTK(t)
	if !atspitest.Own(t, "TestGTKRefusedAvatarOverATSPI") {
		return
	}
	path, changed := filepath.Join(t.TempDir(), "a.png"), 0
	if err := os.WriteFile(path, []byte("/* XPM */"), 0o600); err != nil {
		t.Fatal(err)
	}
	row, _ := avatarRow(t, &path, &changed)
	root := atspitest.Root(t)
	described := func() (n int) {
		for _, b := range root.Find("button", "Avatar") {
			if b.Showing() && b.Description() == other {
				n++
			}
		}
		return n
	}
	waitFor := func(want int) {
		t.Helper()
		got := -1
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && got != want; time.Sleep(50 * time.Millisecond) {
			got = described()
		}
		if got != want {
			t.Errorf("%d buttons described with the refusal, want %d", got, want)
		}
	}
	onMain(func() { pickButton(row).Activate() })
	waitFor(1)
	subtitled := func() (ok bool) {
		onMain(func() { ok = gtk.TestAccessibleHasRelation(pickButton(row), gtk.AccessibleRelationDescribedBy) })
		return ok
	}
	if subtitled() {
		t.Error("the row's subtitle still describes the button")
	}
	onMain(func() { closeButton(row).Activate() })
	waitFor(0)
	if !subtitled() {
		t.Error("closed, the row's subtitle no longer describes the button")
	}
}

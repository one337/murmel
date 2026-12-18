// Package avatarpick stores the user's own avatar images (one per saved
// connection plus a default) and provides the row that picks one. Avatars
// are sent to the server as the user's texture after connecting; other
// Mumble clients show them next to the name.
package avatarpick

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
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
	"github.com/one337/murmel/internal/ui/imagerefusal"
	"github.com/one337/murmel/internal/ui/weakref"
)

// SidePx is the edge of the stored square avatar: sharp at the channel
// list's size on HiDPI screens, small enough (PNG, typically 10–40 KB) for
// every server's texture limit.
const SidePx = 128

// DefaultKey names the default avatar (Preferences → Identity).
const DefaultKey = "default"

// Store keeps avatar images as PNG files in one directory.
type Store struct{ dir string }

// NewStore uses dir (created on first save).
func NewStore(dir string) *Store { return &Store{dir: dir} }

// AccountKey identifies a saved connection's avatar.
func AccountKey(host string, port int, username string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%s", strings.ToLower(host), port, username)))
	return hex.EncodeToString(sum[:12])
}

func (s *Store) path(key string) string { return filepath.Join(s.dir, key+".png") }

// Load returns the stored avatar for key (nil if none).
func (s *Store) Load(key string) []byte {
	data, err := os.ReadFile(s.path(key))
	if err != nil {
		return nil
	}
	return data
}

// Save stores data for key; nil data removes the avatar.
func (s *Store) Save(key string, data []byte) error {
	if data == nil {
		err := os.Remove(s.path(key))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	tmp := s.path(key) + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path(key))
}

// Process decodes image file data, crops its centre to a square and scales
// it to SidePx (never enlarging), as PNG.
func Process(data []byte) ([]byte, error) {
	src, err := imageprep.Decode(data)
	if err != nil {
		return nil, err
	}
	w, h := src.Width(), src.Height()
	side := min(w, h)
	if side <= 0 {
		return nil, errors.New("empty image")
	}
	sq := src.NewSubpixbuf((w-side)/2, (h-side)/2, side, side)
	out := min(side, SidePx)
	if out != side {
		sq = sq.ScaleSimple(out, out, gdkpixbuf.InterpHyper)
	}
	return sq.SaveToBufferv("png", nil, nil)
}

// Row is an action row that shows and picks an avatar. Changes are held
// until the caller reads them (Data) unless it saves them itself.
type Row struct {
	*adw.ActionRow
	s *rowState
	// refused, right below the row, says why an image was not taken.
	refused *adw.PreferencesRow
}

// rowState is the state behind a Row. The row's signal closures capture
// it, so it holds the row's widgets only weakly (see internal/ui/weakref).
type rowState struct {
	row      weakref.Ref[*adw.ActionRow]
	preview  weakref.Ref[*adw.Avatar]
	remove   weakref.Ref[*gtk.Button]
	data     []byte
	fallback []byte // shown dimmed when no own avatar is set
	unset    string // subtitle without an own avatar
	onChange func([]byte)

	pick    weakref.Ref[*gtk.Button]
	refused weakref.Ref[*adw.PreferencesRow]
	refusal *imagerefusal.Row
}

// NewRow builds the row. name sets the preview's initials; unset is the
// subtitle while no avatar is chosen. onChange (optional) runs after every
// pick or removal with the new data (nil = removed); it is kept as long
// as the row, so it must not hold the row or its dialog strongly.
func NewRow(title, name, unset string, onChange func([]byte)) *Row {
	row := adw.NewActionRow()
	row.SetTitle(title)
	preview := adw.NewAvatar(36, name, true)
	row.AddPrefix(preview)

	pick := gtk.NewButtonFromIconName("document-open-symbolic")
	pick.AddCSSClass("flat")
	pick.SetVAlign(gtk.AlignCenter)
	pick.SetTooltipText(i18n.Tr("Choose image…"))

	remove := gtk.NewButtonFromIconName("edit-clear-symbolic")
	remove.AddCSSClass("flat")
	remove.SetVAlign(gtk.AlignCenter)
	remove.SetTooltipText(i18n.Tr("Remove avatar"))

	s := &rowState{
		row:      weakref.New(row),
		preview:  weakref.New(preview),
		remove:   weakref.New(remove),
		unset:    unset,
		onChange: onChange,
		pick:     weakref.New(pick),
	}
	refused := adw.NewPreferencesRow()
	refused.SetActivatable(false)
	refused.SetFocusable(false)
	refused.SetVisible(false)
	s.refused = weakref.New(refused)
	refusedRef, pickRef, rowRef := s.refused, s.pick, s.row
	// TRANSLATORS: Heading of the row below an avatar; below it stands why the chosen image was not taken.
	s.refusal = imagerefusal.New(i18n.Tr("Avatar not changed"), func() {
		refusedRef.Do(func(r *adw.PreferencesRow) { r.SetVisible(false) })
		describeBySubtitle(rowRef, pickRef)
		pickRef.Do(func(b *gtk.Button) { b.GrabFocus() })
	})
	box := s.refusal.Widget()
	box.SetMarginTop(6)
	box.SetMarginBottom(6)
	box.SetMarginStart(6)
	box.SetMarginEnd(6)
	refused.SetChild(box)
	pick.ConnectClicked(s.choose)
	remove.ConnectClicked(func() { s.set(nil, true) })
	row.AddSuffix(pick)
	row.AddSuffix(remove)

	row.SetActivatable(true)
	row.SetActivatableWidget(pick)
	s.set(nil, false)
	return &Row{ActionRow: row, s: s, refused: refused}
}

// AddTo adds the row to group, with the row below it that says why a chosen
// image was not taken.
func (r *Row) AddTo(group *adw.PreferencesGroup) {
	group.Add(r.ActionRow)
	group.Add(r.refused)
}

// SetName updates the initials shown without an image.
func (r *Row) SetName(name string) {
	r.s.preview.Do(func(p *adw.Avatar) { p.SetText(name) })
}

// SetFallback is shown (dimmed) while no own avatar is set, e.g. the
// default avatar under a connection.
func (r *Row) SetFallback(data []byte) {
	r.s.fallback = data
	r.s.refresh()
}

// SetData shows data without reporting a change (loading a saved one).
func (r *Row) SetData(data []byte) {
	r.s.hideRefusal()
	r.s.set(data, false)
}

// Data is the chosen avatar (nil = none).
func (r *Row) Data() []byte { return r.s.data }

func (s *rowState) set(data []byte, changed bool) {
	s.data = data
	s.refresh()
	if changed && s.onChange != nil {
		s.onChange(data)
	}
}

// refuse says below the row why the chosen image was not taken, until the
// user closes it or chooses another one; the avatar stays as it is. Screen
// readers hear it once and get it as the description of the button.
func (s *rowState) refuse(why string) {
	s.refusal.Show(why)
	s.refused.Do(func(r *adw.PreferencesRow) { r.SetVisible(true) })
	s.pick.Do(func(b *gtk.Button) {
		text := s.refusal.Text()
		// The row describes its button by its subtitle, which comes first.
		b.ResetRelation(gtk.AccessibleRelationDescribedBy)
		b.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyDescription}, []coreglib.Value{*coreglib.NewValue(text)})
		imagerefusal.Announce(b, text)
	})
}

func (s *rowState) hideRefusal() {
	if s.refusal.Text() == "" {
		return
	}
	s.refusal.Hide()
	s.refused.Do(func(r *adw.PreferencesRow) { r.SetVisible(false) })
	describeBySubtitle(s.row, s.pick)
}

// describeBySubtitle has the row describe its button by its subtitle again.
func describeBySubtitle(row weakref.Ref[*adw.ActionRow], pick weakref.Ref[*gtk.Button]) {
	r, ok := row.Get()
	b, ok2 := pick.Get()
	if !ok || !ok2 {
		return
	}
	b.ResetProperty(gtk.AccessiblePropertyDescription)
	r.SetActivatableWidget(nil)
	r.SetActivatableWidget(b)
}

func (s *rowState) refresh() {
	shown := s.data
	if shown == nil {
		shown = s.fallback
	}
	var tex gdk.Paintabler
	if shown != nil {
		if t, err := gdk.NewTextureFromBytes(glib.NewBytes(shown)); err == nil {
			tex = t
		}
	}
	s.preview.Do(func(p *adw.Avatar) {
		p.SetCustomImage(tex)
		p.SetOpacity(1)
		if s.data == nil && s.fallback != nil {
			p.SetOpacity(0.55)
		}
	})
	s.remove.Do(func(b *gtk.Button) { b.SetVisible(s.data != nil) })
	s.row.Do(func(row *adw.ActionRow) {
		if s.data != nil {
			row.SetSubtitle(i18n.Tr("Shown to others next to your name"))
		} else {
			row.SetSubtitle(s.unset)
		}
	})
}

// openImage asks for an image file. Tests replace it.
var openImage = gfileio.OpenImage

func (s *rowState) choose() {
	row, ok := s.row.Get()
	if !ok {
		return
	}
	openImage(row, i18n.Tr("Choose Avatar"), func(file *gio.File) {
		row, ok := s.row.Get()
		if !ok {
			return
		}
		ctx := gfileio.ForWidget(row)
		gfileio.Load(ctx, file, gfileio.MaxImageBytes, func(data []byte, err error) {
			if err != nil {
				slog.Info("avatar: image not read", "err", logerr.Cause(err))
				text := imageprep.ErrorText(err, file.Basename())
				if text == "" {
					text = gfileio.Message(err)
				}
				s.refuse(text)
				return
			}
			go func() {
				data, err := Process(data)
				glib.IdleAdd(func() {
					if ctx.Err() != nil {
						return
					}
					if err != nil {
						slog.Info("avatar: image not usable", "err", logerr.Cause(err))
						text := imageprep.ErrorText(err, file.Basename())
						if text == "" {
							text = imageprep.UnreadableText()
						}
						s.refuse(text)
						return
					}
					s.hideRefusal()
					s.set(data, true)
				})
			}()
		})
	})
}

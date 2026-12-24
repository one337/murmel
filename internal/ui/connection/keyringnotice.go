package connection

import (
	"errors"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/secrets"
)

// unreadable is why saved passwords do not show, and the button that tries
// to read them again. locked: the keyring says that it is. damaged: the
// channel passwords of one connection are; trying again cannot help, the
// button deletes them.
type unreadable struct {
	title, text, button string
	locked, damaged     bool
}

// whyUnreadable sorts why reading saved passwords failed with err, by the
// general failure kinds only, the same for every keyring. It is empty when
// there is nothing to say: it worked, or there is no keyring, which the
// password field and the page already tell. Only a keyring that says so is
// called locked: a sandbox does not learn why it got no access.
func whyUnreadable(err error) unreadable {
	if err == nil || errors.Is(err, secrets.ErrNoKeyring) {
		return unreadable{}
	}
	u := unreadable{title: i18n.Tr("Couldn't Read Passwords"), button: i18n.Tr("Try Again")}
	var fileErr *secrets.FileError
	if errors.As(err, &fileErr) {
		u.text = i18n.Tr("The file with your saved passwords could not be read.")
		return u
	}
	switch secrets.KindOf(err) {
	case secrets.Gone:
		return unreadable{}
	case secrets.Refused:
		return unreadable{i18n.Tr("Keyring Locked"), i18n.Tr("Unlock it to see your saved passwords."), i18n.Tr("Unlock"), true, false}
	case secrets.Damaged:
		return unreadable{i18n.Tr("Couldn't Read Channel Passwords"), i18n.Tr("The keyring holds damaged data for this connection."),
			// TRANSLATORS: Button: delete the damaged channel passwords of
			// a connection.
			i18n.Tr("Reset"), false, true}
	}
	u.text = i18n.Tr("Murmel did not get access to the keyring.")
	return u
}

// noticeTextChars is how wide the notice's text asks to be: beside the
// button when there is room for both, else above it.
const noticeTextChars = 26

// keyringNotice is a row that says why saved passwords do not show, with a
// button that tries again or deletes damaged ones.
type keyringNotice struct {
	row    *adw.PreferencesRow
	icon   *gtk.Image
	title  *gtk.Label
	text   *gtk.Label
	button *gtk.Button
	why    unreadable
	busy   bool // reading again, until say
}

// newKeyringNotice builds the row; pressed runs when its button is.
func newKeyringNotice(pressed func()) *keyringNotice {
	n := &keyringNotice{
		row: adw.NewPreferencesRow(), icon: gtk.NewImage(),
		title: gtk.NewLabel(""), text: gtk.NewLabel(""), button: gtk.NewButton(),
	}
	n.text.AddCSSClass("caption")
	n.text.AddCSSClass("dimmed")
	texts := gtk.NewBox(gtk.OrientationVertical, 3)
	for _, l := range []*gtk.Label{n.title, n.text} {
		l.SetWrap(true)
		l.SetWrapMode(pango.WrapWordChar)
		l.SetXAlign(0)
		l.SetMaxWidthChars(noticeTextChars)
		texts.Append(l)
	}
	texts.SetHExpand(true)
	texts.SetVAlign(gtk.AlignCenter)
	about := gtk.NewBox(gtk.OrientationHorizontal, 12)
	about.Append(n.icon)
	about.Append(texts)
	n.button.SetVAlign(gtk.AlignCenter)
	n.button.ConnectClicked(pressed)

	wrap := adw.NewWrapBox()
	wrap.SetChildSpacing(12)
	wrap.SetLineSpacing(12)
	wrap.SetJustify(adw.JustifyFill)
	wrap.SetJustifyLastLine(true)
	wrap.SetMarginTop(12)
	wrap.SetMarginBottom(12)
	wrap.SetMarginStart(12)
	wrap.SetMarginEnd(12)
	wrap.Append(about)
	wrap.Append(n.button)
	n.row.SetChild(wrap)
	n.row.SetActivatable(false)
	n.row.SetFocusable(false) // the button is what one can do here
	n.row.SetVisible(false)
	return n
}

// say shows why, or hides the row when there is nothing to say. Screen
// readers are told, also when trying again came to the same end.
func (n *keyringNotice) say(why unreadable) {
	n.why, n.busy = why, false
	if why.title == "" {
		n.row.SetVisible(false)
		return
	}
	n.icon.RemoveCSSClass("warning")
	if why.locked {
		n.icon.SetFromIconName("changes-prevent-symbolic")
	} else {
		n.icon.SetFromIconName("dialog-warning-symbolic")
		n.icon.AddCSSClass("warning")
	}
	n.row.SetTitle(why.title)
	n.title.SetText(why.title)
	n.text.SetText(why.text)
	n.button.SetLabel(why.button)
	said := why.title + ". " + why.text
	n.button.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyDescription},
		[]coreglib.Value{*coreglib.NewValue(said)})
	n.row.SetVisible(true)
	announce(n.row, said)
}

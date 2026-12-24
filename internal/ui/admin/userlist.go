package admin

import (
	"fmt"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/weakref"
)

// ShowUserList opens the registered user management dialog. It emits
// bus.UserListRequested to trigger a server fetch; when bus.UserListFetched
// arrives the list is populated. The user can deregister individual users
// which emits bus.UserUnregisterRequested. Called on the main loop.
func ShowUserList(parent gtk.Widgetter, b *bus.Bus) {
	listbox := gtk.NewListBox()
	listbox.SetSelectionMode(gtk.SelectionNone)
	listbox.AddCSSClass("boxed-list")

	scroll := gtk.NewScrolledWindow()
	scroll.SetChild(listbox)
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetVExpand(true)
	scroll.SetMinContentHeight(200)

	spinner := gtk.NewSpinner()
	spinner.SetSpinning(true)
	spinner.SetMarginTop(24)
	spinner.SetMarginBottom(24)
	spinner.SetHAlign(gtk.AlignCenter)

	loadingRow := gtk.NewListBoxRow()
	loadingRow.SetChild(spinner)
	loadingRow.SetSelectable(false)
	loadingRow.SetActivatable(false)
	listbox.Append(loadingRow)

	hdr := adw.NewHeaderBar()
	title := adw.NewWindowTitle(i18n.Tr("Registered Users"), "")
	hdr.SetTitleWidget(title)

	content := gtk.NewBox(gtk.OrientationVertical, 12)
	content.SetMarginTop(12)
	content.SetMarginBottom(12)
	content.SetMarginStart(12)
	content.SetMarginEnd(12)
	content.Append(scroll)

	toolbar := adw.NewToolbarView()
	toolbar.AddTopBar(hdr)
	toolbar.SetContent(content)

	dialog := adw.NewDialog()
	dialog.SetTitle(i18n.Tr("Registered Users"))
	dialog.SetContentWidth(480)
	dialog.SetContentHeight(400)
	dialog.SetChild(toolbar)

	var buttons []*gtk.Button
	loaded := false
	var tie *serverTie
	tie = tieToServer(dialog, toolbar, b, nil, tieTexts{
		offline: i18n.Tr("Not connected. Deregistering works again once the connection is back."),
		// TRANSLATORS: %s is the name of a saved connection or a server address.
		elsewhere: i18n.Tr("You are now connected to another server. These users are registered on “%s”."),
	}, func() {
		for _, btn := range buttons {
			btn.SetSensitive(tie.here())
		}
		if tie.here() && !loaded {
			b.Emit(bus.UserListRequested{ConnRef: tie.conn})
		}
	})
	awaitReply(dialog, b, listbox, loadingRow, func(bus.UserListFetched) bool { return tie.here() }, func(ev bus.UserListFetched) {
		loaded = true
		listbox.Remove(loadingRow)

		if len(ev.Users) == 0 {
			emptyRow := gtk.NewListBoxRow()
			emptyRow.SetSelectable(false)
			emptyRow.SetActivatable(false)
			lbl := gtk.NewLabel(i18n.Tr("No registered users"))
			lbl.AddCSSClass("dimmed")
			lbl.SetMarginTop(24)
			lbl.SetMarginBottom(24)
			emptyRow.SetChild(lbl)
			listbox.Append(emptyRow)
			return
		}

		for _, u := range ev.Users {
			row := adw.NewActionRow()
			row.SetUseMarkup(false) // names come from the server
			row.SetTitle(u.Name)
			row.SetSubtitle(fmt.Sprintf(i18n.Tr("ID: %d"), u.UserID))

			deregBtn := gtk.NewButtonFromIconName("user-trash-symbolic")
			deregBtn.AddCSSClass("flat")
			deregBtn.SetTooltipText(i18n.Tr("Deregister user"))
			rowRef := weakref.New(row)
			deregBtn.ConnectClicked(func() {
				b.Emit(bus.UserUnregisterRequested{ConnRef: tie.conn, UserID: u.UserID, Name: u.Name})
				rowRef.Do(func(row *adw.ActionRow) { row.SetSensitive(false) })
			})
			buttons = append(buttons, deregBtn)
			row.AddSuffix(deregBtn)
			listbox.Append(row)
		}
	})

	b.Emit(bus.UserListRequested{ConnRef: tie.conn})
	dialog.Present(parent)
}

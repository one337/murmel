package admin

import (
	"fmt"
	"net"
	"slices"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/closeguard"
	"github.com/one337/murmel/internal/ui/weakref"
)

// ShowBanList opens the ban list management dialog. It emits
// bus.BanListRequested to trigger a server fetch; when bus.BanListFetched
// arrives the list is populated. The user can mark entries for removal;
// Save fetches the list again and emits bus.BanListWriteRequested without
// them. Called on the main loop.
func ShowBanList(parent gtk.Widgetter, b *bus.Bus) {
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

	saveBtn := gtk.NewButtonWithLabel(i18n.Tr("Save"))
	saveBtn.AddCSSClass("suggested-action")
	saveBtn.SetSensitive(false)
	cancelBtn := gtk.NewButtonWithLabel(i18n.Tr("Close"))

	hdr := adw.NewHeaderBar()
	hdr.SetShowEndTitleButtons(false)
	hdr.SetShowStartTitleButtons(false)
	hdr.PackStart(cancelBtn)
	hdr.PackEnd(saveBtn)
	title := adw.NewWindowTitle(i18n.Tr("Ban List"), "")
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
	dialog.SetTitle(i18n.Tr("Ban List"))
	dialog.SetContentWidth(540)
	dialog.SetContentHeight(400)
	dialog.SetChild(toolbar)

	// The entries shown and which of them are marked for removal; saving
	// waits for the server's current list.
	var entries []bus.BanEntry
	var removed map[int]bool
	loaded, saving := false, false
	var tie *serverTie
	dialogRef := weakref.New(dialog)
	var question weakref.Ref[*adw.AlertDialog] // before closing with marked bans
	asking := false
	var settled func(closed bool) // who waits for the outcome
	settle := func(closed bool) {
		if done := settled; done != nil {
			settled = nil
			done(closed)
		}
	}
	closeNow := func() {
		dialogRef.Do(func(d *adw.Dialog) { d.ForceClose() })
		settle(true)
	}
	update := func() {
		saveBtn.SetSensitive(loaded && !saving && tie.here())
		if asking {
			question.Do(func(q *adw.AlertDialog) { q.SetResponseEnabled("save", tie.here()) })
		}
	}
	stopSaving := func() {
		if saving {
			saving = false
			settle(false)
		}
		update()
	}
	tie = tieToServer(dialog, toolbar, b, nil, tieTexts{
		offline: i18n.Tr("Not connected. Saving works again once the connection is back."),
		// TRANSLATORS: %s is the name of a saved connection or a server address.
		elsewhere: i18n.Tr("You are now connected to another server. This ban list belongs to “%s”."),
	}, func() {
		stopSaving()
		if tie.here() && !loaded {
			b.Emit(bus.BanListRequested{ConnRef: tie.conn})
		}
	})

	show := func(list []bus.BanEntry) {
		entries, removed = list, map[int]bool{}
		listbox.RemoveAll()
		if len(entries) == 0 {
			listbox.Append(messageRow(i18n.Tr("No bans")))
		}
		for i, e := range entries {
			row := adw.NewActionRow()
			row.SetUseMarkup(false) // names and reasons come from the server
			row.SetTitle(banEntryTitle(e))
			row.SetSubtitle(banEntrySubtitle(e))

			removeBtn := gtk.NewButtonFromIconName("list-remove-symbolic")
			removeBtn.AddCSSClass("flat")
			removeBtn.SetTooltipText(i18n.Tr("Remove ban"))
			marked := removed
			rowRef, btnRef := weakref.New(row), weakref.New(removeBtn)
			removeBtn.ConnectClicked(func() {
				marked[i] = true
				rowRef.Do(func(row *adw.ActionRow) { row.SetSensitive(false) })
				btnRef.Do(func(b *gtk.Button) { b.SetSensitive(false) })
			})
			row.AddSuffix(removeBtn)
			listbox.Append(row)
		}
	}
	awaitReply(dialog, b, listbox, loadingRow, func(bus.BanListFetched) bool { return tie.here() }, func(ev bus.BanListFetched) {
		loaded = true
		show(ev.Entries)
		update()
	})

	// Saving replaces the server's whole list. Only the marked bans are
	// taken out of the list the server has by then, so what others changed
	// meanwhile stays.
	subscribeWhileOpen(dialog, b, func(ev bus.BanListFetched) {
		if !saving || !tie.here() {
			return
		}
		var marked []bus.BanEntry
		for i, e := range entries {
			if removed[i] {
				marked = append(marked, e)
			}
		}
		left, ok := withoutBans(ev.Entries, marked)
		if !ok {
			show(ev.Entries)
			stopSaving()
			dialogRef.Do(func(d *adw.Dialog) { tellBansChanged(d) })
			return
		}
		b.Emit(bus.BanListWriteRequested{ConnRef: tie.conn, Entries: left})
		closeNow()
	})
	subscribeWhileOpen(dialog, b, func(bus.PermissionDenied) { stopSaving() })
	btnRef := weakref.New(saveBtn)
	save := func() {
		if len(removed) == 0 { // nothing to save
			closeNow()
			return
		}
		saving = true
		b.Emit(bus.BanListRequested{ConnRef: tie.conn})
		btnRef.Do(func(b *gtk.Button) { b.SetSensitive(false) })
	}
	saveBtn.ConnectClicked(save)

	// Closing with marked bans asks first, whichever way: Close, Escape,
	// closing the window or quitting.
	ask := func(done func(closed bool)) {
		if done != nil {
			settled = done
		}
		if len(removed) == 0 {
			closeNow()
			return
		}
		if asking {
			return
		}
		q := saveQuestion(fmt.Sprintf(i18n.TrN("%d ban is marked for removal. Without saving it stays.",
			"%d bans are marked for removal. Without saving they stay.", len(removed)), len(removed)), tie.here())
		question, asking = weakref.New(q), true
		q.ConnectResponse(func(response string) {
			asking = false
			switch response {
			case "discard":
				closeNow()
			case "save":
				save()
			default:
				settle(false)
			}
		})
		dialogRef.Do(func(d *adw.Dialog) { q.Present(d) })
	}
	dialog.SetCanClose(false)
	dialog.ConnectCloseAttempt(func() { ask(nil) })
	closeguard.Set(dialog, closeguard.Guard{Unsaved: func() bool { return len(removed) > 0 }, Ask: ask})

	cancelBtn.ConnectClicked(func() { dialogRef.Do(func(d *adw.Dialog) { d.Close() }) })

	b.Emit(bus.BanListRequested{ConnRef: tie.conn})
	dialog.Present(parent)
}

// withoutBans returns list without the marked bans; ok is false if one of
// them is not there as it was, but another ban of the same address is. One
// that is gone altogether has been lifted already.
func withoutBans(list, marked []bus.BanEntry) (left []bus.BanEntry, ok bool) {
	left = slices.Clone(list)
	for _, m := range marked {
		if i := slices.IndexFunc(left, func(e bus.BanEntry) bool { return sameBan(e, m) }); i >= 0 {
			left = slices.Delete(left, i, i+1)
		} else if slices.ContainsFunc(left, func(e bus.BanEntry) bool { return sameBanned(e, m) }) {
			return nil, false
		}
	}
	return left, true
}

// sameBanned reports whether a and b ban the same address and certificate.
func sameBanned(a, b bus.BanEntry) bool {
	return a.Address.Equal(b.Address) && slices.Equal(a.Mask, b.Mask) && a.Hash == b.Hash
}

func sameBan(a, b bus.BanEntry) bool {
	return sameBanned(a, b) && a.Name == b.Name && a.Reason == b.Reason && a.Start.Equal(b.Start) && a.Duration == b.Duration
}

// tellBansChanged says why nothing was saved and the list looks different.
func tellBansChanged(over gtk.Widgetter) {
	q := adw.NewAlertDialog(i18n.Tr("The Ban List Was Changed Elsewhere Meanwhile"),
		i18n.Tr("Nothing was saved. The list now shows the new state: mark the bans you want to remove again."))
	q.AddResponse("ok", i18n.Tr("_OK"))
	q.SetDefaultResponse("ok")
	q.SetCloseResponse("ok")
	q.Present(over)
}

func banEntryTitle(e bus.BanEntry) string {
	bits, _ := e.Mask.Size()
	if e.Name != "" {
		return fmt.Sprintf("%s (%s/%d)", e.Name, formatIP(e.Address), bits)
	}
	return fmt.Sprintf("%s/%d", formatIP(e.Address), bits)
}

func banEntrySubtitle(e bus.BanEntry) string {
	reason := e.Reason
	if reason == "" {
		reason = i18n.Tr("No reason given")
	}
	dur := formatDuration(e.Duration)
	if dur != "" {
		return fmt.Sprintf("%s · %s", reason, dur)
	}
	return reason
}

func formatIP(ip net.IP) string {
	if ip == nil {
		return ""
	}
	return ip.String()
}

func formatDuration(d time.Duration) string {
	switch {
	case d == 0:
		// TRANSLATORS: Ban duration: the ban never expires.
		return i18n.Tr("Permanent")
	case d < time.Hour:
		return fmt.Sprintf(i18n.Tr("%d min"), int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf(i18n.Tr("%d h"), int(d.Hours()))
	default:
		days := int(d.Hours() / 24)
		return fmt.Sprintf(i18n.TrN("%d day", "%d days", days), days)
	}
}

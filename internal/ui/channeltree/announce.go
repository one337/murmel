package channeltree

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
)

// The rows tell assistive technologies their state as text: the name is
// the user's or channel's name, the description lists the rest. Whether
// a user is speaking is not part of it: screen readers read out a changed
// description of the focused row, which would happen on every word.

// userState is a state of a user that has a text of its own.
type userState int

const (
	stateSelfDeafened userState = iota
	stateSelfMuted
	stateServerDeafened
	stateServerMuted
	stateSuppressed
	statePrioritySpeaker
	stateRecording
)

func (s userState) text() string {
	switch s {
	case stateSelfDeafened:
		// TRANSLATORS: Part of a comma-separated list that screen readers
		// read after a user's name; also the status icon's tooltip, there
		// with a capital first letter.
		return i18n.Tr("deafened themselves")
	case stateSelfMuted:
		// TRANSLATORS: Part of a comma-separated list that screen readers
		// read after a user's name; also the status icon's tooltip, there
		// with a capital first letter.
		return i18n.Tr("muted themselves")
	case stateServerDeafened:
		// TRANSLATORS: Part of a comma-separated list that screen readers
		// read after a user's name; also the status icon's tooltip, there
		// with a capital first letter.
		return i18n.Tr("deafened on the server")
	case stateServerMuted:
		// TRANSLATORS: Part of a comma-separated list that screen readers
		// read after a user's name; also the status icon's tooltip, there
		// with a capital first letter.
		return i18n.Tr("muted on the server")
	case stateSuppressed:
		// TRANSLATORS: Part of a comma-separated list that screen readers
		// read after a user's name: the channel does not let the user speak.
		// Also the status icon's tooltip and name, there with a capital
		// first letter.
		return i18n.Tr("not allowed to speak in this channel")
	case statePrioritySpeaker:
		// TRANSLATORS: Part of a comma-separated list that screen readers
		// read after a user's name; same wording as the "Priority speaker"
		// menu entry. Also the status icon's tooltip, there with a capital
		// first letter.
		return i18n.Tr("priority speaker")
	case stateRecording:
		// TRANSLATORS: Part of a comma-separated list that screen readers
		// read after a user's name; also the status icon's tooltip, there
		// with a capital first letter.
		return i18n.Tr("recording")
	}
	return ""
}

// stateIf is a state and whether the user is in it.
type stateIf struct {
	on    bool
	state userState
}

// iconTooltip lists the states a status icon stands for. Unlike the
// description it names being muted next to being deafened: both icons are
// shown then, and each explains itself.
func iconTooltip(states ...stateIf) string {
	var parts []string
	for _, s := range states {
		if s.on {
			parts = append(parts, s.state.text())
		}
	}
	return upperFirst(strings.Join(parts, ", "))
}

// upperFirst is text with a capital first letter.
func upperFirst(text string) string {
	first, size := utf8.DecodeRuneInString(text)
	if size == 0 {
		return ""
	}
	return string(unicode.ToUpper(first)) + text[size:]
}

// part is one entry of a row's description; key names the state it
// stands for (see changeText).
type part struct {
	key  string
	text string
}

const (
	keySelfDeafened   = "self-deafened"
	keySelfMuted      = "self-muted"
	keyServerDeafened = "server-deafened"
	keyServerMuted    = "server-muted"
	keySuppressed     = "suppressed"
	keyPriority       = "priority"
	keyRecording      = "recording"
	keyLocalMuted     = "local-muted"
	keyLocalVolume    = "local-volume"
	keyUsers          = "users"
	keyEmpty          = "empty"
	keyHere           = "here"
	keyListeners      = "listeners"
	keyBelow          = "below"
	keyBelowHere      = "below-here"
	keyBelowListening = "below-listening"
	keyNoEntry        = "no-entry"
)

// userParts lists a user's state for assistive technologies. Being
// deafened includes being muted the same way, so then only the first is
// named.
func userParts(u bus.UserInfo, a localAudio) []part {
	var parts []part
	switch {
	case u.SelfDeafened:
		parts = append(parts, part{keySelfDeafened, stateSelfDeafened.text()})
	case u.SelfMuted:
		parts = append(parts, part{keySelfMuted, stateSelfMuted.text()})
	}
	switch {
	case u.Deafened:
		parts = append(parts, part{keyServerDeafened, stateServerDeafened.text()})
	case u.Muted:
		parts = append(parts, part{keyServerMuted, stateServerMuted.text()})
	}
	if u.Suppressed {
		parts = append(parts, part{keySuppressed, stateSuppressed.text()})
	}
	if u.PrioritySpeaker {
		parts = append(parts, part{keyPriority, statePrioritySpeaker.text()})
	}
	if u.Recording {
		parts = append(parts, part{keyRecording, stateRecording.text()})
	}
	adjusted := !isDefaultVolume(a.volume)
	switch {
	case a.muted && adjusted:
		// TRANSLATORS: Part of a comma-separated list that screen readers
		// read after a user's name: one muted them for oneself and also set
		// their volume; %d is the volume in percent.
		parts = append(parts, part{keyLocalMuted, fmt.Sprintf(i18n.Tr("muted for you, volume %d%%"), percent(a.volume))})
	case a.muted:
		// TRANSLATORS: Part of a comma-separated list that screen readers
		// read after a user's name.
		parts = append(parts, part{keyLocalMuted, i18n.Tr("muted for you")})
	case adjusted:
		parts = append(parts, part{keyLocalVolume, localVolumeText(percent(a.volume))})
	}
	return parts
}

func localVolumeText(percent int) string {
	// TRANSLATORS: Part of a comma-separated list that screen readers read
	// after a user's name.
	return fmt.Sprintf(i18n.Tr("volume for you: %d%%"), percent)
}

// userDescription is a user row's description: the user's state, then
// unread messages.
func userDescription(u bus.UserInfo, a localAudio, unread int) string {
	return describe(userParts(u, a), unread)
}

// channelParts lists a channel's state for assistive technologies: how
// many users are in it (or that it has no content at all) and whether
// one is in it oneself.
func channelParts(users int, kids, here bool) []part {
	var parts []part
	switch {
	case users > 0:
		// TRANSLATORS: Part of a comma-separated list that screen readers
		// read after a channel's name.
		parts = append(parts, part{keyUsers, fmt.Sprintf(i18n.TrN("%d user", "%d users", users), users)})
	case !kids:
		// TRANSLATORS: Part of a comma-separated list that screen readers
		// read after a channel's name: no users and no sub-channels.
		parts = append(parts, part{keyEmpty, i18n.Tr("empty")})
	}
	if here {
		// TRANSLATORS: Part of a comma-separated list that screen readers
		// read after a channel's name: one is in this channel oneself.
		parts = append(parts, part{keyHere, i18n.Tr("you are here")})
	}
	return parts
}

// overviewParts lists for assistive technologies what a channel row's
// avatars show: how many users are in the channel and whether one is among
// them, and how many listen to it (or that it has no content at all); for
// a closed channel also how many people are in its sub-channels or listen
// to them, how many of them only listen, and whether one is among them.
func overviewParts(o channelOverview, kids bool) []part {
	var parts []part
	members, listening := o.direct.count(), o.direct.listening()
	if members > 0 {
		parts = append(parts, part{keyUsers, fmt.Sprintf(i18n.TrN("%d user", "%d users", members), members)})
	}
	if o.direct.withSelf {
		// TRANSLATORS: Part of a comma-separated list that screen readers
		// read after a channel's name, following the number of users: one
		// is one of them.
		parts = append(parts, part{keyHere, i18n.Tr("including you")})
	}
	if listening > 0 {
		// TRANSLATORS: Part of a comma-separated list that screen readers
		// read after a channel's name: users who listen to the channel
		// without being in it.
		parts = append(parts, part{keyListeners, fmt.Sprintf(i18n.TrN("%d listening", "%d listening", listening), listening)})
	}
	if members == 0 && listening == 0 && !kids {
		parts = append(parts, part{keyEmpty, i18n.Tr("empty")})
	}
	if !o.hasSub {
		return parts
	}
	below, listening := o.sub.size(), o.sub.listening()
	switch {
	case below > 0 && listening == below:
		// TRANSLATORS: Part of a comma-separated list that screen readers
		// read after the name of a closed channel: users who listen to
		// channels below it, at any depth, and are in none of them.
		parts = append(parts, part{keyBelow, fmt.Sprintf(i18n.TrN("%d listening in sub-channels", "%d listening in sub-channels", below), below)})
	case below > 0:
		// TRANSLATORS: Part of a comma-separated list that screen readers
		// read after the name of a closed channel: everyone in or listening
		// to the channels below it, at any depth.
		parts = append(parts, part{keyBelow, fmt.Sprintf(i18n.TrN("%d in a sub-channel", "%d in sub-channels", below), below)})
		if listening > 0 {
			// TRANSLATORS: Part of a comma-separated list that screen
			// readers read right after "3 in sub-channels": how many of
			// them only listen.
			parts = append(parts, part{keyBelowListening, fmt.Sprintf(i18n.TrN("%d of them listening", "%d of them listening", listening), listening)})
		}
	}
	if o.sub.withSelf {
		parts = append(parts, belowHerePart())
	}
	return parts
}

// noEntryPart says that the server does not let one into the channel.
func noEntryPart() part {
	// TRANSLATORS: Part of a comma-separated list that screen readers
	// read after a channel's name: one may not enter the channel. Also the
	// tooltip of its lock, there with a capital first letter.
	return part{keyNoEntry, i18n.Tr("no entry")}
}

// belowHerePart says that one is in a channel below a closed one.
func belowHerePart() part {
	// TRANSLATORS: Part of a comma-separated list that screen readers
	// read after the name of a closed channel: one is in one of the
	// channels below it.
	return part{keyBelowHere, i18n.Tr("you are in a sub-channel")}
}

// overviewTip is the tooltip of a channel row's avatars: the channel's
// name and what they show.
func overviewTip(name string, parts []part) string {
	if len(parts) == 0 {
		return ""
	}
	// TRANSLATORS: Tooltip of the small avatars beside a channel's name:
	// the channel's name, then the list of what they show (e.g. "3 users,
	// including you, 1 listening").
	return fmt.Sprintf(i18n.Tr("%[1]s: %[2]s"), name, describe(parts, 0))
}

// channelDescription is a channel row's description: the channel's
// state, then unread messages.
func channelDescription(users int, kids, here bool, unread int) string {
	return describe(channelParts(users, kids, here), unread)
}

func describe(parts []part, unread int) string {
	texts := make([]string, 0, len(parts)+1)
	for _, p := range parts {
		texts = append(texts, p.text)
	}
	if unread > 0 {
		texts = append(texts, unreadText(unread))
	}
	return strings.Join(texts, ", ")
}

func unreadText(n int) string {
	// TRANSLATORS: Part of a comma-separated list that screen readers read
	// after a user's or channel's name.
	return fmt.Sprintf(i18n.TrN("%d unread message", "%d unread messages", n), n)
}

// changeText says what changed from old to now in one line: first the
// states that ended, then the ones that began or changed. Being deafened
// includes being muted the same way: going from muted to deafened is told
// as being deafened, back as no longer being deafened. Muting a user one
// set a volume for is told as being muted with that volume.
func changeText(old, now []part) string {
	has := func(parts []part, key string) (part, bool) {
		for _, p := range parts {
			if p.key == key {
				return p, true
			}
		}
		return part{}, false
	}
	// implied names, for a state, the state that includes it. That a closed
	// channel is open to the one who is in it goes without saying.
	implied := map[string]string{keySelfMuted: keySelfDeafened, keyServerMuted: keyServerDeafened, keyNoEntry: keyHere}
	// absorbed names, for a state, the state that tells it when both are
	// set: a volume set for a user one also muted is told with the mute.
	absorbed := map[string]string{keyLocalVolume: keyLocalMuted}
	var texts []string
	for _, p := range old {
		if _, ok := has(now, p.key); ok {
			continue
		}
		if k, ok := implied[p.key]; ok {
			if _, ok := has(now, k); ok {
				continue // muted, now deafened: told below
			}
		}
		if k, ok := absorbed[p.key]; ok {
			if _, ok := has(now, k); ok {
				continue // a volume, now muted with it: told below
			}
		}
		if t := endedText(p.key); t != "" {
			texts = append(texts, t)
		}
	}
	for _, p := range now {
		if q, ok := has(old, p.key); ok && q.text == p.text {
			continue
		}
		if k, ok := implied[p.key]; ok {
			if _, ok := has(old, k); ok {
				continue // deafened, now only muted: told above
			}
		}
		texts = append(texts, p.text)
	}
	return strings.Join(texts, ", ")
}

// endedText says that a state ended ("" where the new state says it).
func endedText(key string) string {
	switch key {
	case keySelfDeafened:
		// TRANSLATORS: Screen readers say this when the user that has the
		// keyboard focus ends a state; several are joined by commas.
		return i18n.Tr("undeafened themselves")
	case keySelfMuted:
		// TRANSLATORS: Screen readers say this when the user that has the
		// keyboard focus ends a state; several are joined by commas.
		return i18n.Tr("unmuted themselves")
	case keyServerDeafened:
		// TRANSLATORS: Screen readers say this when the user that has the
		// keyboard focus ends a state; several are joined by commas.
		return i18n.Tr("undeafened on the server")
	case keyServerMuted:
		// TRANSLATORS: Screen readers say this when the user that has the
		// keyboard focus ends a state; several are joined by commas.
		return i18n.Tr("unmuted on the server")
	case keySuppressed:
		// TRANSLATORS: Screen readers say this when the user that has the
		// keyboard focus ends a state; several are joined by commas.
		return i18n.Tr("allowed to speak here again")
	case keyPriority:
		// TRANSLATORS: Screen readers say this when the user that has the
		// keyboard focus ends a state; several are joined by commas.
		return i18n.Tr("no longer priority speaker")
	case keyRecording:
		// TRANSLATORS: Screen readers say this when the user that has the
		// keyboard focus ends a state; several are joined by commas.
		return i18n.Tr("stopped recording")
	case keyLocalMuted:
		// TRANSLATORS: Screen readers say this when the user that has the
		// keyboard focus ends a state; several are joined by commas.
		return i18n.Tr("unmuted for you")
	case keyLocalVolume:
		return localVolumeText(100)
	case keyNoEntry:
		// TRANSLATORS: Screen readers say this when one may enter the
		// channel that has the keyboard focus after all.
		return i18n.Tr("entry allowed")
	case keyHere:
		// TRANSLATORS: Screen readers say this when one leaves the channel
		// that has the keyboard focus.
		return i18n.Tr("you are no longer in this channel")
	}
	return ""
}

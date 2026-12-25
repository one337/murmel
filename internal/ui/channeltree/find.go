package channeltree

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// search is what the channel list is searched for and what it shows then:
// the channels and people whose name contains the text, and dimmed the
// channels above them. The channels one opened or closed before keep that
// for the time after the search.
type search struct {
	text string // as fold returns it, "" while nothing is searched
	// open is the channels opened (true) or closed during the search.
	open map[uint32]bool
	// found is the outcome, nil when it has to be determined anew.
	found *found
}

// found is the outcome of a search in the channels that pass the filter;
// without a search, these channels.
type found struct {
	channels, users map[uint32]bool
	// above is the channels with something found inside, at any depth.
	above map[uint32]bool
}

// setSearch searches for text; "" ends the search.
func (m *treeModel) setSearch(text string) bool {
	text = fold(strings.TrimSpace(text))
	if text == m.search.text {
		return false
	}
	if text == "" {
		m.search.open = nil
	}
	m.search.text, m.search.found = text, nil
	return true
}

func (m *treeModel) searching() bool { return m.search.text != "" }

// found is the outcome of the search for the present channels and people.
func (m *treeModel) found() *found {
	if m.search.found != nil {
		return m.search.found
	}
	if !m.narrowed() {
		return &found{}
	}
	f := &found{channels: map[uint32]bool{}, users: map[uint32]bool{}, above: map[uint32]bool{}}
	m.search.found = f
	for _, id := range m.channelOrder() {
		if !m.passes(id) {
			continue
		}
		n := m.channels[id]
		hit := !m.searching()
		for _, s := range n.users {
			if at, _ := match(m.users[s].Name, m.search.text); at >= 0 {
				f.users[s], f.above[id], hit = true, true, true
			}
		}
		if at, _ := match(n.info.Name, m.search.text); at >= 0 || !m.searching() {
			f.channels[id], hit = true, true
		}
		for up := id; hit && !isRoot(up); {
			up = m.parentOf(up)
			if f.above[up] {
				break
			}
			f.above[up] = true
		}
	}
	return f
}

// hits is how many channels and people were found.
func (f *found) hits() int { return len(f.channels) + len(f.users) }

// has reports whether what id shows is still there.
func (m *treeModel) has(id rowID) bool {
	if id.listener {
		return m.isListening(id.id, id.channel)
	}
	if id.user {
		_, ok := m.users[id.id]
		return ok
	}
	_, ok := m.channels[id.id]
	return ok
}

// isHit reports whether e was found itself.
func (m *treeModel) isHit(e entry) bool {
	switch e.kind {
	case entryChannel:
		return m.found().channels[e.id]
	case entryUser:
		return m.found().users[e.id]
	}
	return false
}

// isOpen reports whether the list shows what is in channel id. During a
// search the channels with something found inside are open.
func (m *treeModel) isOpen(id uint32) bool {
	n, ok := m.channels[id]
	if !ok {
		return false
	}
	if !m.searching() {
		return n.expanded
	}
	if open, set := m.search.open[id]; set {
		return open
	}
	return m.found().above[id]
}

// setOpen opens or closes channel id, during a search only for its time.
func (m *treeModel) setOpen(id uint32, open bool) {
	if !m.searching() {
		m.channels[id].expanded = open
		return
	}
	if m.search.open == nil {
		m.search.open = map[uint32]bool{}
	}
	m.search.open[id] = open
}

// dimmed reports whether channel id is only shown for what is inside or
// for the channel it is in.
func (m *treeModel) dimmed(id uint32) bool {
	return m.narrowed() && !m.found().channels[id]
}

// fold is s without case and accents, to compare what was typed with.
func fold(s string) string {
	var b strings.Builder
	for _, r := range s {
		b.WriteString(foldRune(r))
	}
	return b.String()
}

func foldRune(r rune) string {
	if r < utf8.RuneSelf {
		return string(unicode.ToLower(r))
	}
	var b strings.Builder
	for _, d := range norm.NFKD.String(string(r)) {
		switch {
		case unicode.Is(unicode.Mn, d):
		case d == 'ß' || d == 'ẞ':
			b.WriteString("ss")
		default:
			b.WriteRune(unicode.ToLower(d))
		}
	}
	return b.String()
}

// match finds text (folded) in name and returns the first place as bytes
// of name, from and to; -1 if it is not there.
func match(name, text string) (from, to int) {
	if text == "" {
		return -1, -1
	}
	var b strings.Builder
	var at []int // for each byte of the folded name, its rune's place
	for i, r := range name {
		f := foldRune(r)
		b.WriteString(f)
		for range len(f) {
			at = append(at, i)
		}
	}
	i := strings.Index(b.String(), text)
	if i < 0 {
		return -1, -1
	}
	end := i + len(text)
	to = len(name)
	for _, p := range at[end:] {
		if p > at[end-1] {
			to = p
			break
		}
	}
	return at[i], to
}

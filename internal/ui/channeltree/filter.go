package channeltree

import (
	"slices"

	"github.com/one337/murmel/internal/protocol/gumble"
)

// filter is what channels have to be like for the list to show them. All
// of it has to be true; where the server does not say, a channel passes.
type filter struct {
	conditions []condition
	enter      bool // one may enter
	speak      bool // one may speak there
	password   bool // its password is missing
	listening  bool // one listens in on it
	// inside shows everything inside a channel that passes.
	inside bool
}

// condition compares a number of the channel with n.
type condition struct {
	compare comparison
	n       int
	what    quantity
}

type comparison int

const (
	moreThan comparison = iota
	lessThan
	exactly
)

type quantity int

const (
	people     quantity = iota // in the channel itself
	freePlaces                 // up to its user limit
)

func (f filter) active() bool {
	return len(f.conditions) > 0 || f.enter || f.speak || f.password || f.listening
}

func (f filter) equal(g filter) bool {
	return slices.Equal(f.conditions, g.conditions) && f.enter == g.enter && f.speak == g.speak &&
		f.password == g.password && f.listening == g.listening && f.inside == g.inside
}

func (c condition) holds(n int) bool {
	switch c.compare {
	case moreThan:
		return n > c.n
	case lessThan:
		return n < c.n
	}
	return n == c.n
}

// passes reports whether channel id passes the filter. One's own channel
// always does.
func (m *treeModel) passes(id uint32) bool {
	n, ok := m.channels[id]
	f := m.filter
	if !ok || !f.active() || m.hasSelf() && id == m.selfChannel() {
		return ok
	}
	for _, c := range f.conditions {
		count := len(n.users)
		if c.what == freePlaces {
			if n.info.MaxUsers == 0 { // the server's default, which it does not tell
				continue
			}
			count = max(0, int(n.info.MaxUsers)-count)
		}
		if !c.holds(count) {
			return false
		}
	}
	perm, known := m.channelPerm(id)
	switch {
	case f.enter && (known && !perm.Has(gumble.PermissionEnter) || !known && (n.info.EnterDenied || m.passwordMissing(id))):
		return false
	case f.speak && known && !perm.Has(gumble.PermissionSpeak):
		return false
	case f.password && !m.passwordMissing(id):
		return false
	case f.listening && !m.isListening(m.self, id):
		return false
	}
	return true
}

// setFilter shows only the channels that pass f.
func (m *treeModel) setFilter(f filter) bool {
	if f.equal(m.filter) {
		return false
	}
	f.conditions = slices.Clone(f.conditions)
	m.filter, m.search.found = f, nil
	return true
}

// narrowed reports whether the list leaves something out.
func (m *treeModel) narrowed() bool { return m.searching() || m.filter.active() }

// foundWithout is how much the search finds without the filter.
func (m *treeModel) foundWithout() int {
	all := *m
	all.filter, all.search.found = filter{}, nil
	return all.found().hits()
}

package chat

import "slices"

// history is the session-only scrollback buffer: append-only, dropping the
// oldest entry once the limit is reached. Generic on purpose so tests run
// without GTK.
type history[T any] struct {
	limit int
	items []T
}

func newHistory[T any](limit int) *history[T] {
	if limit < 1 {
		panic("chat: history limit must be >= 1")
	}
	return &history[T]{limit: limit, items: make([]T, 0, limit)}
}

// push appends item and reports the dropped oldest item, if any.
func (h *history[T]) push(item T) (dropped T, droppedOK bool) {
	if len(h.items) == h.limit {
		dropped = h.items[0]
		droppedOK = true
		var zero T
		h.items[0] = zero // the backing array must not keep it alive
		h.items = h.items[1:]
	}
	h.items = append(h.items, item)
	return dropped, droppedOK
}

// removeLast takes out the newest item that match accepts and returns
// where it was; ok is false when there is none.
func (h *history[T]) removeLast(match func(T) bool) (item T, i int, ok bool) {
	for i := len(h.items) - 1; i >= 0; i-- {
		if match(h.items[i]) {
			item = h.items[i]
			h.items = slices.Delete(h.items, i, i+1)
			return item, i, true
		}
	}
	return item, -1, false
}

// clear empties the buffer and returns what it held.
func (h *history[T]) clear() []T {
	items := h.items
	h.items = make([]T, 0, h.limit)
	return items
}

package bus

import "testing"

// A channel lacks a password when its own or that of a channel above is
// missing; the way up ends at the root, at an unknown channel and in a
// circle.
func TestStatePasswordMissing(t *testing.T) {
	st := State{Channels: map[uint32]ChannelInfo{
		0: {ID: 0}, 1: {ID: 1}, 2: {ID: 2, PasswordNeeded: true}, 3: {ID: 3, ParentID: 2}, 4: {ID: 4, ParentID: 3},
		5: {ID: 5, ParentID: 6}, 6: {ID: 6, ParentID: 5}, 7: {ID: 7, ParentID: 99},
	}}
	want := map[uint32]bool{0: false, 1: false, 2: true, 3: true, 4: true, 5: false, 6: false, 7: false, 99: false}
	for id, w := range want {
		if got := st.PasswordMissing(id); got != w {
			t.Errorf("channel %d: %v, want %v", id, got, w)
		}
	}
	st.Channels[0] = ChannelInfo{PasswordNeeded: true}
	if !st.PasswordMissing(0) || !st.PasswordMissing(1) {
		t.Error("a password on the root is not missed")
	}
}

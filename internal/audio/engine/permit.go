package engine

import "github.com/one337/murmel/internal/protocol/gumble"

// The server drops the voice of a user who is muted, deafened or not
// allowed to speak in the channel. The engine does not send it in the
// first place: the microphone keeps running for the level meter, but
// nothing of it leaves the computer.

// serverPasses reports whether the server passes on the voice of u: not
// muted or deafened, by the server or by the user, and allowed to speak in
// the channel. A user not known yet (nil) does not pass.
func serverPasses(u *gumble.User) bool {
	return u != nil && !u.Muted && !u.Deafened && !u.Suppressed && !u.SelfMuted && !u.SelfDeafened
}

// mayTransmit is the one decision whether the own voice is sent: the
// server's view of the own user lets it through, and the user has not
// muted or deafened themselves here (which applies at once, before the
// server confirms it).
func (e *Engine) mayTransmit() bool {
	return e.serverPasses.Load() && !e.selfMuted.Load()
}

// SetSelfMuted holds the voice back while the user has muted or deafened
// themselves, from this moment on and without waiting for the server.
// Safe from any goroutine.
func (e *Engine) SetSelfMuted(muted bool) { e.selfMuted.Store(muted) }

// lastFrames returns the last n of frames (all of them when n is larger).
func lastFrames(frames [][]int16, n int) [][]int16 {
	if n < len(frames) {
		return frames[len(frames)-n:]
	}
	return frames
}

package gumble

import "sync/atomic"

// lastSerial is the last serial given out in this process.
var lastSerial atomic.Uint64

// nextSerial returns a number never returned before. Clients, channels and
// users carry one: a server gives the session of a user who left and the ID
// of a removed channel to others later, and another server uses the same
// numbers from the start, so only the serial tells whether something still
// is what it was.
func nextSerial() uint64 { return lastSerial.Add(1) }

package connection

import "time"

// voiceSettleTime is how long voice stays on its way, UDP or the TCP
// connection, before the window tells of the change: UDP that is gone for
// a moment, or comes back for one, is no news.
const voiceSettleTime = 10 * time.Second

// voiceSettle follows which way the voice of one connection takes and
// says which one it settled on. A connection starts with UDP: the first
// seconds, until UDP is set up, are no change.
type voiceSettle struct {
	tcp   bool      // settled on TCP
	since time.Time // when voice took the other way (zero: it did not)
}

// see notes the way voice takes at now and returns whether it has settled
// on TCP.
func (s *voiceSettle) see(tcp bool, now time.Time) bool {
	switch {
	case tcp == s.tcp:
		s.since = time.Time{}
	case s.since.IsZero():
		s.since = now
	case now.Sub(s.since) >= voiceSettleTime:
		s.tcp, s.since = tcp, time.Time{}
	}
	return s.tcp
}

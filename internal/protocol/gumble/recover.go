package gumble

import (
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"runtime/debug"
)

// ErrServerData is returned by Dial when the connection ended before the
// server synced because a message from the server could not be handled.
var ErrServerData = errors.New("gumble: invalid data from the server")

// messageNames names the server's message types, by number, for logs.
var messageNames = [len(handlers)]string{
	"Version", "UDPTunnel", "Authenticate", "Ping", "Reject", "ServerSync",
	"ChannelRemove", "ChannelState", "UserRemove", "UserState", "BanList",
	"TextMessage", "PermissionDenied", "ACL", "QueryUsers", "CryptSetup",
	"ContextActionModify", "ContextAction", "UserList", "VoiceTarget",
	"PermissionQuery", "CodecVersion", "UserStats", "RequestBlob",
	"ServerConfig", "SuggestConfig",
}

// panicText describes a recovered panic without the data that caused it:
// a runtime error says what went wrong (an index out of range, a nil
// pointer), anything else is named by its type only.
func panicText(p any) string {
	if err, ok := p.(runtime.Error); ok {
		return err.Error()
	}
	return fmt.Sprintf("%T", p)
}

// handleMessage runs the handler for one message from the server, and the
// listeners it calls. A panic in them ends the connection instead of the
// program: it is logged with the message type, not the message, and ok
// is false.
func (c *Client) handleMessage(pType uint16, data []byte) (ok bool) {
	defer func() {
		if p := recover(); p != nil {
			c.serverDataFault.Store(true)
			slog.Error("protocol: a message from the server could not be handled; closing the connection",
				"message", messageNames[pType], "panic", panicText(p), "stack", string(debug.Stack()))
			ok = false
		}
	}()
	_ = handlers[pType](c, data) // a message the handler rejects is dropped
	return true
}

// runAudioJob decodes and dispatches one queued audio job. A panic in it,
// or in an audio listener, closes the connection, and ok is false.
func (c *Client) runAudioJob(job *audioJob) (ok bool) {
	defer func() {
		if p := recover(); p != nil {
			c.serverDataFault.Store(true)
			slog.Error("protocol: voice data from the server could not be handled; closing the connection",
				"panic", panicText(p), "stack", string(debug.Stack()))
			_ = c.Conn.Close()
			ok = false
		}
	}()
	if job.gone {
		c.closeUserAudio(job.user)
		return true
	}
	c.dispatchAudio(job)
	return true
}

// receiveDatagram handles one datagram from the server. A panic in it
// moves voice to the TCP connection for good: it is logged, and ok is
// false.
func (t *udpTransport) receiveDatagram(datagram []byte) (ok bool) {
	defer func() {
		if p := recover(); p != nil {
			slog.Error("protocol: a UDP datagram from the server could not be handled; voice continues over TCP",
				"message", "UDP datagram", "panic", panicText(p), "stack", string(debug.Stack()))
			t.giveUp()
			ok = false
		}
	}()
	t.handleDatagram(datagram)
	return true
}

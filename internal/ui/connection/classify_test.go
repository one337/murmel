package connection

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"syscall"
	"testing"

	"crypto/tls"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/certs"
	"github.com/one337/murmel/internal/protocol/gumble"
)

func TestClassifyRejectTypes(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want errorClass
	}{
		{"server password", &gumble.RejectError{Type: gumble.RejectServerPassword}, classWrongPassword},
		{"user credentials", &gumble.RejectError{Type: gumble.RejectUserCredentials}, classWrongPassword},
		{"server full", &gumble.RejectError{Type: gumble.RejectServerFull}, classServerFull},
		{"no new connections", &gumble.RejectError{Type: gumble.RejectNoNewConnections}, classNoNewConnections},
		{"banned string", &gumble.RejectError{Reason: "You are banned."}, classBanned},
		{"username in use", &gumble.RejectError{Type: gumble.RejectUsernameInUse}, classOther},
		{"wrapped reject", fmt.Errorf("gumble: dial: %w", gumble.RejectError{Type: gumble.RejectServerPassword}), classWrongPassword},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyDialError(tc.err); got != tc.want {
				t.Fatalf("classifyDialError = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestClassifyUnreachable(t *testing.T) {
	cases := []struct {
		name string
		err  error
	}{
		{"op error refused", &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}},
		{"dns failure", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("no such host")}},
		{"sync timeout", errors.New("gumble: synchronization timeout")},
		{"wrapped op error", fmt.Errorf("dial %s: %w", "localhost:1", &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyDialError(tc.err); got != classUnreachable {
				t.Fatalf("classifyDialError(%v) = %v, want classUnreachable", tc.err, got)
			}
		})
	}
}

func TestClassifyTLSFailure(t *testing.T) {
	certErr := &tls.CertificateVerificationError{Err: x509.CertificateInvalidError{}}
	cases := []struct {
		name string
		err  error
	}{
		{"verification error", certErr},
		{"wrapped verification", fmt.Errorf("handshake: %w", certErr)},
		{"handshake failure", errors.New("tls: handshake failure")},
		{"cert parse", errors.New("certs: parsing server certificate: x509: malformed certificate")},
		{"changed pin", fmt.Errorf("certs: %w: aa (pinned: bb)", certs.ErrServerCertChanged)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyDialError(tc.err); got != classTLSFailure {
				t.Fatalf("classifyDialError(%v) = %v, want classTLSFailure", tc.err, got)
			}
		})
	}
}

func TestClassifyDeclinedProducesNoDialog(t *testing.T) {
	if got := classifyDialError(errDeclinedTOFU); got != classNone {
		t.Fatalf("declined TOFU classified %v, want classNone", got)
	}
}

func TestClassifyBusConnectError(t *testing.T) {
	cases := []struct {
		ev   bus.ConnectError
		want errorClass
	}{
		{bus.ConnectError{Reason: bus.RejectServerPassword}, classWrongPassword},
		{bus.ConnectError{Reason: bus.RejectServerFull}, classServerFull},
		{bus.ConnectError{Reason: bus.RejectNoNewConnections, Text: "read-only"}, classNoNewConnections},
		{bus.ConnectError{Text: "banned: try again later"}, classBanned},
		{bus.ConnectError{Reason: bus.RejectUserName, Text: "bad name"}, classOther},
	}
	for _, tc := range cases {
		if got := classifyReject(tc.ev); got != tc.want {
			t.Fatalf("classifyReject(%+v) = %v, want %v", tc.ev, got, tc.want)
		}
	}
}

func TestUnreachableDetailStripsBoilerplate(t *testing.T) {
	inner := os.NewSyscallError("connect", syscall.ECONNREFUSED)
	err := fmt.Errorf("dial tcp 127.0.0.1:64738: %w", &net.OpError{Op: "dial", Net: "tcp", Err: inner})
	got := unreachableDetail(err)
	if got != inner.Error() {
		t.Fatalf("unreachableDetail = %q, want %q", got, inner.Error())
	}
}

func TestRetryable(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"refused", refused, true},
		{"network unreachable", &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ENETUNREACH)}, true},
		{"reset", &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ECONNRESET)}, true},
		{"dns failure", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("no such host")}, true},
		{"timeout", context.DeadlineExceeded, true},
		{"eof", io.EOF, true},
		{"unexpected eof", fmt.Errorf("read: %w", io.ErrUnexpectedEOF), true},
		{"closed during sync", errors.New("gumble: connection closed by server during synchronization"), true},
		{"sync timeout", errors.New("gumble: synchronization timeout"), true},
		{"server full", &gumble.RejectError{Type: gumble.RejectServerFull}, true},
		{"no new connections", &gumble.RejectError{Type: gumble.RejectNoNewConnections}, true},
		{"authenticator", &gumble.RejectError{Type: gumble.RejectAuthenticatorFail}, true},
		{"name in use", &gumble.RejectError{Type: gumble.RejectUsernameInUse}, true},
		{"server password", &gumble.RejectError{Type: gumble.RejectServerPassword}, false},
		{"user credentials", &gumble.RejectError{Type: gumble.RejectUserCredentials}, false},
		{"invalid name", &gumble.RejectError{Type: gumble.RejectUserName}, false},
		{"no certificate", &gumble.RejectError{Type: gumble.RejectNoCertificate}, false},
		{"version", &gumble.RejectError{Type: gumble.RejectVersion}, false},
		{"banned", &gumble.RejectError{Reason: "You are banned from the server."}, false},
		{"certificate changed", certs.ErrServerCertChanged, false},
		{"declined", errDeclinedTOFU, false},
		{"x509", x509.UnknownAuthorityError{}, false},
		{"tls alert", errors.New("remote error: tls: bad certificate"), false},
		{"unknown", errors.New("something else"), false},
		{"nil", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := retryable(tc.err); got != tc.want {
				t.Fatalf("retryable(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// Data from the server that Murmel could not handle has its own dialog
// text and is not tried again.
func TestClassifyServerData(t *testing.T) {
	for _, err := range []error{gumble.ErrServerData, fmt.Errorf("dial: %w", gumble.ErrServerData)} {
		if got := classifyDialError(err); got != classServerData {
			t.Errorf("classifyDialError(%v) = %v, want classServerData", err, got)
		}
		if retryable(err) {
			t.Errorf("retryable(%v) = true", err)
		}
	}
}

// A server that takes no new connections for now has its own dialog text;
// the reason it gives is added in its own words.
func TestNoNewConnectionsText(t *testing.T) {
	heading, body := errorText(classNoNewConnections, &gumble.RejectError{Type: gumble.RejectNoNewConnections, Reason: "read-only"})
	if heading != "No New Connections" || body != "The server is not accepting new connections right now.\nReason: read-only" {
		t.Errorf("with a reason: %q, %q", heading, body)
	}
	_, body = errorText(classNoNewConnections, &gumble.RejectError{Type: gumble.RejectNoNewConnections})
	if body != "The server is not accepting new connections right now." {
		t.Errorf("without a reason: %q", body)
	}
}

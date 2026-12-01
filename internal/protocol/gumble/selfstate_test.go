package gumble

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
)

const (
	msgAuthenticate = 2
	msgUserState    = 9
)

func selfStateTLSConfig(t *testing.T) *tls.Config {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "self state test server"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
}

// selfStateBeforeSync dials a server that syncs only once the client has
// been silent for a while after authenticating, and returns the UserState
// messages the client sent until then.
func selfStateBeforeSync(t *testing.T, cfg *Config) []*MumbleProto.UserState {
	t.Helper()
	ln, err := tls.Listen("tcp", "127.0.0.1:0", selfStateTLSConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan []*MumbleProto.UserState, 1)
	go func() {
		nc, err := ln.Accept()
		if err != nil {
			got <- nil
			return
		}
		defer nc.Close()
		conn := NewConn(nc)
		type packet struct {
			typ  uint16
			body []byte
		}
		packets := make(chan packet, 16)
		go func() {
			defer close(packets)
			for {
				typ, body, err := conn.ReadPacket()
				if err != nil {
					return
				}
				// The body is only valid until the next read.
				packets <- packet{typ, append([]byte(nil), body...)}
			}
		}()
		var states []*MumbleProto.UserState
		authenticated := false
		var silence <-chan time.Time
	read:
		for {
			select {
			case p, ok := <-packets:
				if !ok {
					break read
				}
				switch p.typ {
				case msgAuthenticate:
					authenticated = true
				case msgUserState:
					if !authenticated {
						t.Error("UserState before Authenticate")
					}
					var st MumbleProto.UserState
					if err := proto.Unmarshal(p.body, &st); err != nil {
						t.Error(err)
					}
					states = append(states, &st)
				}
				if authenticated {
					silence = time.After(300 * time.Millisecond)
				}
			case <-silence:
				break read // the client stayed silent: sync now
			}
		}
		for _, m := range []proto.Message{
			&MumbleProto.ChannelState{ChannelId: proto.Uint32(0), Name: proto.String("Root")},
			&MumbleProto.UserState{Session: proto.Uint32(1), Name: proto.String("Tester"), ChannelId: proto.Uint32(0)},
			&MumbleProto.ServerSync{Session: proto.Uint32(1)},
		} {
			if err := conn.WriteProto(m); err != nil {
				break
			}
		}
		got <- states
		for range packets { // until the client leaves
		}
	}()

	cfg.Username = "Tester"
	client, err := DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, ln.Addr().String(), cfg, &tls.Config{InsecureSkipVerify: true}) //nolint:gosec // the test server's throwaway certificate
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = client.Disconnect() }()
	return <-got
}

// A client that joins muted or deafened tells the server right after
// authenticating, before the server syncs, in one message.
func TestDialSendsSelfStateBeforeSync(t *testing.T) {
	for _, tc := range []struct {
		name          string
		muted, deafen bool
	}{
		{"muted", true, false},
		{"deafened", false, true},
		{"muted and deafened", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := NewConfig()
			cfg.SelfMuted, cfg.SelfDeafened = tc.muted, tc.deafen
			states := selfStateBeforeSync(t, cfg)
			if len(states) != 1 {
				t.Fatalf("%d UserState messages before ServerSync, want 1", len(states))
			}
			st := states[0]
			if st.Session != nil {
				t.Errorf("session %d set; the server applies the message to the sender", st.GetSession())
			}
			if st.SelfMute == nil || st.SelfDeaf == nil {
				t.Fatalf("self_mute set %v, self_deaf set %v, want both", st.SelfMute != nil, st.SelfDeaf != nil)
			}
			if st.GetSelfMute() != tc.muted || st.GetSelfDeaf() != tc.deafen {
				t.Errorf("self_mute %v self_deaf %v, want %v %v", st.GetSelfMute(), st.GetSelfDeaf(), tc.muted, tc.deafen)
			}
		})
	}
}

// A client that is neither muted nor deafened sends no UserState of its
// own before the server syncs.
func TestDialSendsNoSelfStateWhenOpen(t *testing.T) {
	if states := selfStateBeforeSync(t, NewConfig()); len(states) != 0 {
		t.Fatalf("%d UserState messages before ServerSync, want none", len(states))
	}
}

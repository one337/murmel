package gumble

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"io"
	"math/big"
	"net"
	"net/netip"
	"strconv"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
)

// resolveTo makes every name lead to addrs, in this order, until the test
// ends.
func resolveTo(t *testing.T, addrs ...netip.Addr) {
	t.Helper()
	old := net.DefaultResolver
	t.Cleanup(func() { net.DefaultResolver = old })
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		client, server := net.Pipe() // no packets: the resolver puts a length before each message
		go answerDNS(server, addrs)
		return client, nil
	}}
}

// answerDNS answers the queries on conn with those of addrs that are of the
// type asked for.
func answerDNS(conn net.Conn, addrs []netip.Addr) {
	defer conn.Close()
	for {
		var size [2]byte
		if _, err := io.ReadFull(conn, size[:]); err != nil {
			return
		}
		q := make([]byte, binary.BigEndian.Uint16(size[:]))
		if _, err := io.ReadFull(conn, q); err != nil {
			return
		}
		end := 12 // of the header; then the name's parts, each with its length
		for q[end] != 0 {
			end += int(q[end]) + 1
		}
		end += 5
		kind := binary.BigEndian.Uint16(q[end-4:])
		reply := append([]byte{0, 0}, q[:end]...)
		count := uint16(0)
		for _, a := range addrs {
			if (kind == 1) != a.Is4() || (kind == 28) != a.Is6() {
				continue
			}
			count++
			reply = append(reply, 0xc0, 12, byte(kind>>8), byte(kind), 0, 1, 0, 0, 0, 60, 0, byte(a.BitLen()/8))
			reply = append(reply, a.AsSlice()...)
		}
		copy(reply[4:], []byte{0x81, 0x80, 0, 1})
		binary.BigEndian.PutUint16(reply[8:], count)
		copy(reply[10:], []byte{0, 0, 0, 0})
		binary.BigEndian.PutUint16(reply, uint16(len(reply)-2))
		if _, err := conn.Write(reply); err != nil {
			return
		}
	}
}

// serverNamed returns the TLS configuration of a server whose certificate
// is good for name only, and that of a client that trusts it.
func serverNamed(t *testing.T, name string) (server, client *tls.Config) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{name},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}, &tls.Config{RootCAs: roots}
}

// syncWithKeys lets the client on conn in and gives it keys for UDP.
func syncWithKeys(conn *Conn) error {
	for {
		typ, _, err := conn.ReadPacket()
		if err != nil {
			return err
		}
		if typ == msgAuthenticate {
			break
		}
	}
	block := make([]byte, 16)
	for _, m := range []proto.Message{
		&MumbleProto.CryptSetup{Key: block, ClientNonce: block, ServerNonce: block},
		&MumbleProto.ChannelState{ChannelId: proto.Uint32(0), Name: proto.String("Root")},
		&MumbleProto.UserState{Session: proto.Uint32(1), Name: proto.String("Tester"), ChannelId: proto.Uint32(0)},
		&MumbleProto.ServerSync{Session: proto.Uint32(1)},
	} {
		if err := conn.WriteProto(m); err != nil {
			return err
		}
	}
	return nil
}

// When a name leads to several addresses and the server answers on only one
// of them, voice goes to that one, in whichever order they come. The
// certificate is checked against the name.
func TestVoiceGoesToTheAddressThatAnswered(t *testing.T) {
	const name = "mumble.test"
	one, two, six := netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("127.0.0.2"), netip.MustParseAddr("::1")
	for _, c := range []struct {
		name   string
		addrs  [2]netip.Addr
		server int
	}{
		{"IPv4, the first", [2]netip.Addr{one, two}, 0},
		{"IPv4, the second", [2]netip.Addr{one, two}, 1},
		{"IPv6 before IPv4, on IPv6", [2]netip.Addr{six, one}, 0},
		{"IPv6 before IPv4, on IPv4", [2]netip.Addr{six, one}, 1},
		{"IPv4 before IPv6, on IPv4", [2]netip.Addr{one, six}, 0},
		{"IPv4 before IPv6, on IPv6", [2]netip.Addr{one, six}, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			server := c.addrs[c.server]
			tcp, err := net.Listen("tcp", netip.AddrPortFrom(server, 0).String())
			if err != nil {
				t.Skipf("no address %v here: %v", server, err)
			}
			defer tcp.Close()
			port := uint16(tcp.Addr().(*net.TCPAddr).Port)
			heard := make(chan netip.Addr, 64)
			for _, a := range c.addrs {
				udp, err := net.ListenPacket("udp", netip.AddrPortFrom(a, port).String())
				if err != nil {
					t.Skipf("no address %v here: %v", a, err)
				}
				defer udp.Close()
				go func() {
					for buf := make([]byte, 2048); ; {
						if _, _, err := udp.ReadFrom(buf); err != nil {
							return
						}
						heard <- a
					}
				}()
			}
			serverTLS, clientTLS := serverNamed(t, name)
			go func() {
				nc, err := tcp.Accept()
				if err != nil {
					return
				}
				defer nc.Close()
				conn := NewConn(tls.Server(nc, serverTLS))
				if syncWithKeys(conn) != nil {
					return
				}
				for { // until the client leaves
					if _, _, err := conn.ReadPacket(); err != nil {
						return
					}
				}
			}()

			resolveTo(t, c.addrs[:]...)
			cfg := NewConfig()
			cfg.Username, cfg.UDPVoice = "Tester", true
			client, err := DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, net.JoinHostPort(name, strconv.Itoa(int(port))), cfg, clientTLS)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = client.Disconnect() }()
			select {
			case a := <-heard:
				if a != server {
					t.Errorf("voice goes to %v, the server is on %v", a, server)
				}
			case <-time.After(5 * time.Second):
				t.Error("no packet arrived over UDP")
			}
		})
	}
}

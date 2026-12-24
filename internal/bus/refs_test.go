package bus

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/one337/murmel/internal/protocol/gumble"
)

// notForTheServer are the requests that ask nothing of the server as such:
// the controller and the audio devices answer them.
var notForTheServer = []string{
	"AudioPermissionHelpRequested", "ChannelStepRequested", "DisconnectRequested", "ReconnectNowRequested",
}

// Every event that asks something of the server says which connection,
// channel or user it means: a new one without fails here.
func TestEveryRequestSaysWhomItMeans(t *testing.T) {
	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, file := range files {
		if !strings.HasSuffix(file.Name(), ".go") || strings.HasSuffix(file.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), file.Name(), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			spec, ok := n.(*ast.TypeSpec)
			if !ok || !strings.HasSuffix(spec.Name.Name, "Requested") && spec.Name.Name != "AccessTokenAdded" {
				return true
			}
			fields := spec.Type.(*ast.StructType).Fields.List
			means := slices.ContainsFunc(fields, func(f *ast.Field) bool {
				id, ok := f.Type.(*ast.Ident)
				return ok && len(f.Names) == 0 && slices.Contains([]string{"ConnRef", "ChannelRef", "UserRef"}, id.Name)
			}) || spec.Name.Name == "ListeningStopRequested" // several channels: Channels
			if local := slices.Contains(notForTheServer, spec.Name.Name); means == local {
				t.Errorf("%s: names a connection, channel or user: %v, answered without the server: %v",
					spec.Name.Name, means, local)
			}
			found++
			return true
		})
	}
	if found < 25 {
		t.Errorf("only %d requests found", found)
	}
}

// A reference holds for the user, channel and connection it was made from
// only, not for others with the same number.
func TestRefsHoldForOneOnly(t *testing.T) {
	client := &gumble.Client{Serial: 1, Users: gumble.Users{}, Channels: gumble.Channels{}}
	client.Users[2] = &gumble.User{Session: 2, Serial: 10}
	client.Channels[3] = &gumble.Channel{ID: 3, Serial: 11}
	user, channel := UserInfo{Session: 2, Serial: 10}.Ref(), ChannelInfo{ID: 3, Serial: 11}.Ref()
	for _, tc := range []struct {
		name string
		to   Addressee
		want bool
	}{
		{"the connection", ConnRef{1}, true},
		{"another connection", ConnRef{2}, false},
		{"no connection", ConnRef{}, false},
		{"the user", user, true},
		{"another user with the session", UserRef{2, 12}, false},
		{"a user without a serial", UserRef{Session: 2}, false},
		{"nobody", UserRef{4, 10}, false},
		{"the channel", channel, true},
		{"another channel with the ID", ChannelRef{3, 12}, false},
		{"a channel without a serial", ChannelRef{ChannelID: 3}, false},
		{"no channel", ChannelRef{4, 11}, false},
		{"moving the user into the channel", UserMoveRequested{user, channel, true}, true},
		{"moving the user here", UserMoveRequested{UserRef: user}, true},
		{"moving another user", UserMoveRequested{UserRef{2, 12}, channel, true}, false},
		{"moving the user into another channel", UserMoveRequested{user, ChannelRef{3, 12}, true}, false},
		{"listening to one that is there", ListeningStopRequested{[]ChannelRef{{3, 12}, channel}}, true},
		{"listening to others", ListeningStopRequested{[]ChannelRef{{3, 12}}}, false},
	} {
		if got := tc.to.In(client); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

package chat

import (
	"bytes"
	"encoding/base64"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/richtext"
)

// filesBelow lists the files below root by their paths in it, sorted.
func filesBelow(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, path)
		files = append(files, rel)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(files)
	return files
}

func TestImageFileName(t *testing.T) {
	for in, want := range map[string]string{
		"Lobby":             "Lobby",
		"Grüße 🎮":           "Grüße 🎮",
		"AC/DC":             "AC_DC",
		`a\b:c*d?e"f<g>h|i`: "a_b_c_d_e_f_g_h_i",
		"..":                "_",
		"":                  "_",
		" . .":              "_",
		".hidden":           "hidden",
		"ends. ":            "ends",
		"../../etc":         "_.._etc",
		"line\nbreak\x00":   "line_break_",
		"a\u202egnp":        "a_gnp",
		"bad\xff":           "bad_",
	} {
		if got := fileName(in); got != want {
			t.Errorf("%q becomes %q, want %q", in, got, want)
		}
	}
	long := fileName(strings.Repeat("ü", 200))
	if len(long) > maxNameBytes || len(long) < maxNameBytes-1 || !utf8.ValidString(long) {
		t.Errorf("a long name becomes %d bytes: %q", len(long), long)
	}
	if got := fileName(strings.Repeat("a", maxNameBytes-1) + " and more"); got != strings.Repeat("a", maxNameBytes-1) {
		t.Errorf("cut at a space: %q", got)
	}
}

func TestImagePlaces(t *testing.T) {
	for _, tt := range []struct{ label, address, want string }{
		{"Friends", "mumble.example.org:64738", "Friends"},
		{"", "mumble.example.org:64738", "mumble.example.org"},
		{"", "mumble.example.org:1234", "mumble.example.org 1234"},
		{"", "[2001:db8::1]:64738", "2001:db8::1"},
	} {
		if got := serverPlace(tt.label, tt.address); got != tt.want {
			t.Errorf("%q at %s is %q, want %q", tt.label, tt.address, got, tt.want)
		}
	}

	st := bus.State{SelfSession: 1,
		Channels: map[uint32]bus.ChannelInfo{
			0: {ID: 0, Name: "Root"}, 2: {ID: 2, Name: "Games"}, 3: {ID: 3, Name: "Lobby", ParentID: 2},
			8: {ID: 8, Name: "x", ParentID: 9}, 9: {ID: 9, Name: "y", ParentID: 8}, // broken: a circle
		},
		Users: map[uint32]bus.UserInfo{1: {Session: 1, Channel: 2}},
	}
	for id, want := range map[uint32][]string{0: {"Root"}, 2: {"Games"}, 3: {"Games", "Lobby"}} {
		if got := channelPlace(st, id); !slices.Equal(got, want) {
			t.Errorf("channel %d: %q, want %q", id, got, want)
		}
	}
	if got := channelPlace(st, 8); len(got) > len(st.Channels) {
		t.Errorf("channels in a circle: %q", got)
	}
	for _, tt := range []struct {
		ev   bus.TextMessage
		want []string
	}{
		{bus.TextMessage{ChannelIDs: []uint32{3}}, []string{"Games", "Lobby"}},
		{bus.TextMessage{TreeIDs: []uint32{0}}, []string{"Root"}},
		{bus.TextMessage{ChannelIDs: []uint32{77}}, []string{"Games"}}, // gone: one's own
		{bus.TextMessage{}, []string{"Games"}},
	} {
		if got := messagePlace(st, tt.ev); !slices.Equal(got, tt.want) {
			t.Errorf("%+v goes to %q, want %q", tt.ev, got, tt.want)
		}
	}
}

func TestWantsImages(t *testing.T) {
	st := settings.NewMemory()
	for v, want := range map[string][2]bool{"off": {}, "received": {true, false}, "sent": {false, true}, "all": {true, true}, "nonsense": {}} {
		st.SetChatImagesSave(v)
		if got := [2]bool{wantsImages(st, false), wantsImages(st, true)}; got != want {
			t.Errorf("%s: received and sent %v, want %v", v, got, want)
		}
	}
}

func TestImageIsWritten(t *testing.T) {
	root := t.TempDir()
	a, b := pngData(t, 4, 3), pngData(t, 5, 3)
	at := time.Date(2026, 12, 15, 9, 8, 7, 0, time.Local)
	job := imageJob{root: root, place: []string{"Friends", "Games", "Lob/by"}, sender: "an:na", at: at, data: a}
	write := func() {
		t.Helper()
		if err := job.write(); err != nil {
			t.Fatal(err)
		}
	}
	write()
	write() // the same image: not again
	job.at = at.Add(time.Hour)
	write()
	job.at, job.data = at, b // another one in the same second
	write()
	job.at = at.AddDate(0, 0, 1) // the next day has its own
	write()
	dir := "Friends/Games/Lob_by/"
	want := []string{
		dir + "2026-12-15/2026-12-15 09-08-07 an_na (2).png",
		dir + "2026-12-15/2026-12-15 09-08-07 an_na.png",
		dir + "2026-12-16/2026-12-16 09-08-07 an_na.png",
	}
	if got := filesBelow(t, root); !slices.Equal(got, want) {
		t.Errorf("files %q\nwant  %q", got, want)
	}
	if got, err := os.ReadFile(filepath.Join(root, want[1])); err != nil || !bytes.Equal(got, a) {
		t.Errorf("not the image: %v", err)
	}
}

// A folder that is gone is not made anew: it may be on a disk that is not
// there right now.
func TestImageFolderGone(t *testing.T) {
	gone := filepath.Join(t.TempDir(), "gone")
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	locked := t.TempDir()
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	roots := []string{"", gone, file}
	if os.Getuid() != 0 { // root may write everywhere
		roots = append(roots, locked)
	}
	for _, root := range roots {
		if CheckImageFolder(root) == nil {
			t.Errorf("%q passes for a folder to save in", root)
		}
		if err := (imageJob{root: root, place: []string{"a"}, at: time.Now(), data: pngData(t, 4, 3)}).write(); err == nil {
			t.Errorf("%q: no error", root)
		}
	}
	if _, err := os.Stat(gone); err == nil {
		t.Error("the folder was made")
	}
	if err := CheckImageFolder(t.TempDir()); err != nil {
		t.Errorf("a good folder: %v", err)
	}
}

// Every image of a message that the chat shows is saved, no others.
func TestImageSaverSavesWhatIsShown(t *testing.T) {
	root := t.TempDir()
	blocks := []richtext.Block{{Markup: "text"}, {Image: []byte("no image")}}
	for i := range 10 {
		blocks = append(blocks, richtext.Block{Image: pngData(t, 4+i, 3)})
	}
	var s imageSaver
	var failed atomic.Int32
	s.failed = func() { failed.Add(1) }
	s.save(root, []string{"a"}, "anna", time.Now(), blocks)
	wait(t, "the images", func() bool { return len(filesBelow(t, root)) == 7 }) // of the first 8, one is none
	s.save(filepath.Join(root, "gone"), []string{"a"}, "anna", time.Now(), blocks[:3])
	wait(t, "the failure", func() bool { return failed.Load() == 1 })
	if got := len(filesBelow(t, root)); got != 7 {
		t.Errorf("%d files, want 7", got)
	}
}

// A folder that answers slowly does not pile up images without end.
func TestImageSaverIsBounded(t *testing.T) {
	var s imageSaver
	var failed atomic.Int32
	s.failed = func() { failed.Add(1) }
	s.running = true // as if busy with a slow folder
	for range maxImagesWaiting + 5 {
		s.add(imageJob{})
	}
	if n := len(s.waiting); n != maxImagesWaiting {
		t.Errorf("%d images wait, want %d", n, maxImagesWaiting)
	}
	wait(t, "the failures", func() bool { return failed.Load() == 5 })
}

func wait(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

// Images of the chat land in the user's folder: received and sent ones,
// from the channel and from private conversations, as the setting says.
func TestGTKChatImagesAreSaved(t *testing.T) {
	needGTK(t)
	v, b, _, _ := lockWindow(t, 600, perms(textAllowed), perms(textAllowed))
	st, root := settings.NewMemory(), t.TempDir()
	onMain(func() { v.UseSettings(t.Context(), st) })
	n := 0
	receive := func(ev bus.TextMessage) {
		n++
		ev.Sender = 7
		ev.Message = `<img src="data:image/png;base64,` + base64.StdEncoding.EncodeToString(pngData(t, 10+n, 8)) + `"/>`
		b.Emit(ev)
	}
	send := func(c *composer) {
		n++
		paste(c, gdk.NewContentProviderForBytes("image/png", glib.NewBytes(pngData(t, 10+n, 8))))
		waitAttached(t, c)
		onMain(func() { c.sendBtn.Activate() })
		waitUntil(t, "the image sent", func() bool { return c.image == "" })
	}
	rows := func(want int) {
		t.Helper()
		waitUntil(t, "the messages", func() bool {
			sum := 0
			for _, c := range v.all() {
				sum += len(c.hist.items)
			}
			return sum == want
		})
	}
	private := bus.TextMessage{UserSessions: []uint32{1}}

	// Off by default, also with a folder.
	st.SetChatImagesFolder(root)
	receive(bus.TextMessage{ChannelIDs: []uint32{4}})
	rows(1)
	onMain(func() { st.SetChatImagesSave("received") })
	// The server's name is not known yet: the image waits for it.
	receive(bus.TextMessage{ChannelIDs: []uint32{4}})
	rows(2)
	if got := filesBelow(t, root); len(got) != 0 {
		t.Fatalf("saved %q", got)
	}
	b.Emit(bus.ConnectionInfo{Address: "mumble.example.org:64738", Label: "Friends"})
	count := func(want int) {
		t.Helper()
		wait(t, "the files", func() bool { return len(filesBelow(t, root)) == want })
	}
	count(1)
	receive(private)
	rows(3)
	count(2)
	send(v.channel.composer) // not wanted
	rows(4)
	onMain(func() { st.SetChatImagesSave("sent") })
	receive(bus.TextMessage{ChannelIDs: []uint32{4}}) // not wanted
	rows(5)
	send(v.channel.composer)
	rows(6)
	count(3)
	b.Emit(bus.ChatTargetChanged{Session: 7})
	var dm *conversation
	waitUntil(t, "the private conversation", func() bool { dm = v.visible(); return dm != v.channel })
	send(dm.composer)
	rows(7)
	count(4)

	var got []string
	for _, f := range filesBelow(t, root) {
		parts := strings.Split(f, "/") // server, place, day, "day time sender.ext"
		if len(parts) != 4 || !strings.HasPrefix(parts[3], parts[2]+" ") {
			t.Fatalf("unexpected path %q", f)
		}
		got = append(got, parts[0]+"/"+parts[1]+"/"+strings.Fields(parts[3])[2])
	}
	slices.Sort(got)
	want := []string{"Friends/Private - anna/anna.png", "Friends/Private - anna/me.png", "Friends/Quiet/anna.png", "Friends/Quiet/me.png"}
	if !slices.Equal(got, want) {
		t.Errorf("saved %q\nwant  %q", got, want)
	}

	// The next connection names its server anew, and the images wait for
	// it.
	onMain(func() { st.SetChatImagesSave("all") })
	b.Emit(bus.ConnectionStarting{Reconnect: true})
	receive(bus.TextMessage{ChannelIDs: []uint32{4}})
	rows(8)
	time.Sleep(100 * time.Millisecond)
	if got := len(filesBelow(t, root)); got != 4 {
		t.Errorf("%d files before the server is known, want 4", got)
	}
	b.Emit(bus.ConnectionInfo{Address: "other.example.org:1234"})
	count(5)
	if _, err := os.Stat(filepath.Join(root, "other.example.org 1234", "Quiet")); err != nil {
		t.Errorf("not in the next server's folder: %v", err)
	}
}

// An image that cannot be saved is reported.
func TestGTKChatImageNotSavedIsReported(t *testing.T) {
	needGTK(t)
	v, b := chatWindow(t)
	st := settings.NewMemory()
	st.SetChatImagesSave("all")
	st.SetChatImagesFolder(filepath.Join(t.TempDir(), "gone"))
	var reports atomic.Int32
	bus.SubscribeCtx(t.Context(), b, func(bus.ChatImagesNotSaved) { reports.Add(1) })
	onMain(func() { v.UseSettings(t.Context(), st) })
	b.Emit(bus.ConnectionInfo{Address: "mumble.example.org:64738"})
	b.Emit(bus.TextMessage{Sender: 7, ChannelIDs: []uint32{4},
		Message: `<img src="data:image/png;base64,` + base64.StdEncoding.EncodeToString(pngData(t, 8, 8)) + `"/>`})
	waitUntil(t, "the report", func() bool { return reports.Load() == 1 })
}

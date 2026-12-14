package chat

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/logerr"
	"github.com/one337/murmel/internal/protocol/gumble"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/richtext"
)

// Values of the chat-images-save setting.
const (
	SaveImagesOff      = "off"
	SaveImagesReceived = "received"
	SaveImagesSent     = "sent"
	SaveImagesAll      = "all"
)

const (
	// maxNameBytes bounds one folder or sender name made from a name on
	// the server; file systems allow 255 bytes for a whole file name.
	maxNameBytes = 100
	// maxImagesWaiting bounds the images that wait for a slow folder.
	maxImagesWaiting = 64
)

var errTooManyWaiting = errors.New("the folder is too slow")

// imageJob is one image on its way into the user's folder.
type imageJob struct {
	root   string   // the folder the user chose
	place  []string // names of the folders below it: server, then channels or person
	sender string
	at     time.Time
	data   []byte
}

// imageSaver keeps copies of the chat's images as files, one after the
// other off the main loop. failed is called (from any goroutine) for every
// image that could not be saved.
type imageSaver struct {
	failed func()

	mu      sync.Mutex
	waiting []imageJob
	running bool
}

// save queues the images the chat shows of a message.
func (s *imageSaver) save(root string, place []string, sender string, at time.Time, blocks []richtext.Block) {
	for _, data := range richtext.ShownImages(blocks) {
		s.add(imageJob{root: root, place: place, sender: sender, at: at, data: data})
	}
}

func (s *imageSaver) add(job imageJob) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.waiting) >= maxImagesWaiting {
		go s.report(errTooManyWaiting)
		return
	}
	s.waiting = append(s.waiting, job)
	if !s.running {
		s.running = true
		go s.run()
	}
}

func (s *imageSaver) run() {
	for {
		s.mu.Lock()
		if len(s.waiting) == 0 {
			s.running = false
			s.mu.Unlock()
			return
		}
		job := s.waiting[0]
		s.waiting = slices.Delete(s.waiting, 0, 1)
		s.mu.Unlock()
		if err := job.write(); err != nil {
			s.report(err)
		}
	}
}

func (s *imageSaver) report(err error) {
	slog.Warn("chat: image not saved", "err", logerr.Cause(err))
	s.failed()
}

// write puts the image into its folder, unless it is there already.
func (j imageJob) write() error {
	// The folder itself is never made: it may be on a disk that is not
	// there right now.
	if err := CheckImageFolder(j.root); err != nil {
		return err
	}
	dir := j.root
	for _, name := range j.place {
		dir = filepath.Join(dir, fileName(name))
	}
	dir = filepath.Join(dir, j.at.Format("2006-01-02"))
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // the user's own pictures, as any app saves them
		return err
	}
	if there, err := hasImage(dir, j.data); there || err != nil {
		return err
	}
	base := filepath.Join(dir, j.at.Format("2006-01-02 15-04-05")+" "+fileName(j.sender))
	ext := richtext.ImageExtension(j.data)
	for n := 1; ; n++ {
		path := base + ext
		if n > 1 {
			path = fmt.Sprintf("%s (%d)%s", base, n, ext)
		}
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) //nolint:gosec // as above
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		_, werr := f.Write(j.data)
		if err := errors.Join(werr, f.Close()); err != nil {
			_ = os.Remove(path)
			return err
		}
		return nil
	}
}

// hasImage reports whether a file in dir holds data.
func hasImage(dir string, data []byte) (bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(data)) {
			continue
		}
		old, err := os.ReadFile(filepath.Join(dir, e.Name())) //nolint:gosec // in the folder the user chose
		if err == nil && bytes.Equal(old, data) {
			return true, nil
		}
	}
	return false, nil
}

// CheckImageFolder returns an error when images cannot be saved in path:
// it is not there (any more) or may not be written to. It may take long
// for a folder on the network.
func CheckImageFolder(path string) error {
	if path == "" {
		return fs.ErrNotExist
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return &fs.PathError{Op: "open", Path: path, Err: syscall.ENOTDIR}
	}
	const write, search = 2, 1
	if err := syscall.Access(path, write|search); err != nil {
		return &fs.PathError{Op: "access", Path: path, Err: err}
	}
	return nil
}

// fileName makes a name from the server (a channel, a person, the server
// itself) fit for a file or folder on every usual file system.
func fileName(name string) string {
	name = strings.Map(func(r rune) rune {
		switch {
		case strings.ContainsRune(`/\:*?"<>|`, r), unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r):
			return '_'
		}
		return r
	}, strings.ToValidUTF8(name, "_"))
	for len(name) > maxNameBytes {
		_, n := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-n]
	}
	// No hidden files, no "..", and no endings that other systems drop.
	name = strings.TrimFunc(name, func(r rune) bool { return r == '.' || unicode.IsSpace(r) })
	if name == "" {
		return "_"
	}
	return name
}

// serverPlace names the server for the folder: the saved connection's own
// name, or the address, with the port only where it is not the usual one.
func serverPlace(label, address string) string {
	if label != "" {
		return label
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return address
	}
	if port == strconv.Itoa(gumble.DefaultPort) {
		return host
	}
	return host + " " + port
}

// channelPlace names the folders for channel id: the channels from the
// first below the root down to it; the root channel itself by its name.
func channelPlace(st bus.State, id uint32) []string {
	var names []string
	for range len(st.Channels) {
		ch, ok := st.Channels[id]
		if !ok {
			break
		}
		if id == 0 && len(names) > 0 {
			break
		}
		names = append(names, ch.Name)
		if id == 0 {
			break
		}
		id = ch.ParentID
	}
	slices.Reverse(names)
	return names
}

// messagePlace names the folders for a message to a channel: the channel it
// was sent to, or the local user's.
func messagePlace(st bus.State, ev bus.TextMessage) []string {
	for _, id := range slices.Concat(ev.ChannelIDs, ev.TreeIDs) {
		if _, ok := st.Channels[id]; ok {
			return channelPlace(st, id)
		}
	}
	return channelPlace(st, st.Users[st.SelfSession].Channel)
}

// privatePlace names the folder of a private conversation.
func privatePlace(name string) []string {
	// TRANSLATORS: Folder for the images of a private conversation; %s is the person.
	return []string{fmt.Sprintf(i18n.Tr("Private – %s"), name)}
}

// saveImages keeps the images of a message as files, if the user wants
// that for received or sent ones.
func (v *View) saveImages(sent bool, place []string, sender string, at time.Time, blocks []richtext.Block) {
	if v.settings == nil || !wantsImages(v.settings, sent) {
		return
	}
	root := v.settings.ChatImagesFolder()
	save := func() { v.images.save(root, append([]string{v.server}, place...), sender, at, blocks) }
	if v.server == "" {
		v.early = append(v.early, save)
		return
	}
	save()
}

func wantsImages(st settings.Settings, sent bool) bool {
	switch st.ChatImagesSave() {
	case SaveImagesAll:
		return true
	case SaveImagesReceived:
		return !sent
	case SaveImagesSent:
		return sent
	}
	return false
}

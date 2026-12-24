package logerr

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// attributes are the names log attributes may have. None of them carries
// what a user wrote, pasted or picked: no message, description, file name,
// channel name or user name. Channels and users appear by their numbers,
// servers by their address. Look at the value before adding a name here.
var attributes = []string{
	"addr", "host", "port", "server", "session", "id", "self", "depth", "transport", "max_bandwidth",
	"password", "certificate", // whether there is one
	"err", "rename", "version", "state", "delay", "target", "message", "panic", "stack",
	"storage", "set-by", "keyring",
	"request", // the kind of a request to the server
	"device", "buffer", "input", "output", "bitrate", "wanted", "server_max_bandwidth",
	"noise_suppression", "echo_cancellation", "packet_ms",
	"wanted_ms", "actual_ms", "stock_ms", "need_ms", "output_period_ms",
	"udp_voice_sent", "udp_pings_sent", "udp_pings_received",
	"server_decrypted", "server_late", "server_lost",
}

// ownFiles are the packages that log the paths of Murmel's own data files.
var ownFiles = []string{"internal/settings", "internal/ui/secrets"}

// userFiles are the sources that read or write files the user picks, or
// open links: their errors would name them, so they log only the cause.
var userFiles = []string{
	"internal/audio/effects/player.go", "internal/ui/admin/descedit.go", "internal/ui/avatarpick/avatarpick.go",
	"internal/ui/chat/attach.go", "internal/ui/chat/saveimages.go", "internal/ui/identities/create.go", "internal/ui/identities/files.go",
	"internal/ui/prefs/sounds.go", "internal/ui/richtext/links.go", "internal/ui/richtext/openwith.go", // the names there carry the sender's
}

// ownErrors are messages in userFiles whose error is about something else:
// Murmel's own certificates, or a sound device.
var ownErrors = []string{"identity not created", "sound: output unavailable"}

// Log lines carry nothing a user wrote, pasted or picked.
func TestLogLinesCarryNoUserContent(t *testing.T) {
	root := filepath.Join("..", "..")
	checked := 0
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			src, err := os.ReadFile(path) //nolint:gosec // the module's own source
			if err != nil {
				return err
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, path, src, 0)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			ast.Inspect(f, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || !isLogCall(call) {
					return true
				}
				checked++
				for _, problem := range check(call, filepath.ToSlash(rel)) {
					t.Errorf("%s: %s", fset.Position(call.Pos()), problem)
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if checked < 50 {
		t.Errorf("found only %d log calls: the check looks in the wrong place", checked)
	}
}

func isLogCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "slog" && slices.Contains([]string{"Debug", "Info", "Warn", "Error"}, sel.Sel.Name)
}

// check returns what is wrong with the attributes of a log call in file.
func check(call *ast.CallExpr, file string) (problems []string) {
	if len(call.Args) == 0 {
		return nil
	}
	message, ok := literal(call.Args[0])
	if !ok {
		problems = append(problems, "the message is not a fixed text")
	}
	if call.Ellipsis != token.NoPos {
		return problems // attributes put together elsewhere
	}
	for i := 1; i+1 < len(call.Args); i += 2 {
		name, ok := literal(call.Args[i])
		switch {
		case !ok:
			problems = append(problems, "an attribute's name is not a fixed text")
		case (name == "file" || name == "moved-to") && slices.Contains(ownFiles, filepath.ToSlash(filepath.Dir(file))):
		case !slices.Contains(attributes, name):
			problems = append(problems, "attribute "+strconv.Quote(name)+" is not known to be free of what users write")
		case name == "err" && slices.Contains(userFiles, file) && !slices.Contains(ownErrors, message) && !isCause(call.Args[i+1]):
			problems = append(problems, "the error may name a file the user picked: log logerr.Cause(err)")
		}
	}
	return problems
}

func literal(e ast.Expr) (string, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	return s, err == nil
}

func isCause(e ast.Expr) bool {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "Cause"
}

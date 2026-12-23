package ui

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/resources"
)

// The icons Murmel ships, and those built into libadwaita.
const (
	ownIcons     = "/io/github/one337/murmel/icons"
	adwaitaIcons = "/org/gnome/Adwaita/icons"
)

// usedIcons returns the names of the symbolic icons in Murmel's code, with a
// place for each.
func usedIcons(t *testing.T) map[string]string {
	t.Helper()
	whole := regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*-symbolic$`)
	names := map[string]string{}
	for _, dir := range []string{"../../internal", "../../cmd"} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			files := token.NewFileSet()
			f, err := parser.ParseFile(files, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			ast.Inspect(f, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				s, err := strconv.Unquote(lit.Value)
				switch where := files.Position(lit.Pos()).String(); {
				case err != nil || !strings.HasSuffix(s, "-symbolic"):
				case !whole.MatchString(s):
					t.Errorf("%s: %q is put together; write the whole name, so that it can be checked", where, s)
				default:
					names[s] = where
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(names) < 50 {
		t.Fatalf("only %d icon names found in the code", len(names))
	}
	return names
}

// iconTheme is a theme named name in dir, and nothing else but what is built
// into GTK, libadwaita and Murmel.
func iconTheme(dir, name string) *gtk.IconTheme {
	resources.Register()
	th := gtk.NewIconTheme()
	th.SetSearchPath([]string{dir})
	th.SetThemeName(name)
	th.AddResourcePath(adwaitaIcons)
	th.AddResourcePath(ownIcons)
	return th
}

// Every icon Murmel uses is there whatever the desktop's icon theme has: GTK
// looks only into that theme, those it builds on, and what is built in. One
// that is missing here goes to data/icons/adwaita.
func TestGTKIconsNeedNoTheme(t *testing.T) {
	needGTK(t)
	names := usedIcons(t)
	onMain(func() {
		th := iconTheme(t.TempDir(), "none")
		if th.HasIcon("no-such-icon-symbolic") {
			t.Fatal("every name counts as there")
		}
		for _, n := range slices.Sorted(maps.Keys(names)) {
			if !th.HasIcon(n) {
				t.Errorf("%s: %s is neither Murmel's own nor built into GTK or libadwaita", names[n], n)
			}
		}
	})
}

// Where the desktop's icon theme has an icon Murmel ships, that one is used.
func TestGTKIconThemeComesFirst(t *testing.T) {
	needGTK(t)
	const name = "list-drag-handle-symbolic"
	dir := t.TempDir()
	icons := filepath.Join(dir, "own", "scalable", "actions")
	if err := os.MkdirAll(icons, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, text := range map[string]string{
		filepath.Join(icons, name+".svg"):        `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"><path d="M2 2h12v12H2z"/></svg>`,
		filepath.Join(dir, "own", "index.theme"): "[Icon Theme]\nName=own\nDirectories=scalable/actions\n\n[scalable/actions]\nSize=16\nMinSize=8\nMaxSize=512\nType=Scalable\n",
	} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	onMain(func() {
		for theme, want := range map[string]string{"own": "file://" + icons, "none": "resource://" + ownIcons} {
			got := iconTheme(dir, theme).LookupIcon(name, nil, 16, 1, gtk.TextDirLTR, 0).File()
			if got == nil || !strings.HasPrefix(got.URI(), want) {
				t.Errorf("theme %q: the icon comes from %v, want %s", theme, got, want)
			}
		}
	})
}
